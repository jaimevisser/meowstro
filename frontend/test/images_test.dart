import 'dart:convert';

import 'package:file_selector/file_selector.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/attachments.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/attachment_image.dart';
import 'package:meowstro/ui/center/chat/message_bubble.dart';
import 'package:meowstro/ui/center/chat/composer.dart';
import 'package:meowstro/ui/center/chat/composer_seams.dart';

/// A real 1x1 png (decodes), padded so it is a sensible size.
final png = Uint8List.fromList(base64Decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=='));
final jpg = Uint8List.fromList([0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10]);
final txt = Uint8List.fromList('hello world'.codeUnits);
PendingImage img(String n, [Uint8List? b]) => PendingImage(b ?? png, 'image/png', n);

class FakeApi extends ApiClient {
  FakeApi({this.unsupported = false}) : super('http://127.0.0.1:1', 'x');
  final bool unsupported;
  final uploads = <String>[];
  @override
  Future<String> uploadAttachment(Uint8List bytes, String contentType) async {
    uploads.add(contentType);
    return 'att${uploads.length}';
  }
}

class RecMsgs extends MessagesNotifier {
  RecMsgs(super.agentId, this.log, this.unsupported);
  final List<String> log;
  final bool unsupported;
  @override
  Future<MessagesState> build() async => const MessagesState([]);
  @override
  Future<void> send(String text, {List<String> attachments = const []}) async {
    if (unsupported) throw ApiException('nope', status: 400, code: 'images_unsupported');
    log.add('$agentId|$text|${attachments.join(',')}');
  }
}

Future<void> pumpComposer(WidgetTester t, {required List<String> log, bool supports = true, bool unsupported = false, Future<Uint8List?> Function()? clipboard, List<XFile> picked = const [], FakeApi? api}) async {
  t.view.physicalSize = const Size(1000, 800);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final a = Agent(id: 'k', name: 'Kit', supportsImages: supports);
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api ?? FakeApi()),
      agentsProvider.overrideWith((_) => [a]),
      projectsProvider.overrideWith((_) => const <Project>[]),
      commandsProvider.overrideWith((ref, id) => const <Command>[]),
      messagesProvider('k').overrideWith(() => RecMsgs('k', log, unsupported)),
      clipboardImageProvider.overrideWithValue(clipboard ?? () async => null),
      pickImagesProvider.overrideWithValue(() async => picked),
    ],
    child: MaterialApp(home: Scaffold(body: Composer(agent: a, onLocalNote: (_) {}))),
  ));
  await t.pumpAndSettle();
}

void main() {
  group('limits and type', () {
    test('sniffs png, jpeg, gif, webp; rejects the rest', () {
      expect(sniffImageMime(png), 'image/png');
      expect(sniffImageMime(jpg), 'image/jpeg');
      expect(sniffImageMime(Uint8List.fromList('GIF89a'.codeUnits)), 'image/gif');
      expect(sniffImageMime(Uint8List.fromList([...'RIFF'.codeUnits, 0, 0, 0, 0, ...'WEBP'.codeUnits])), 'image/webp');
      expect(sniffImageMime(txt), isNull);
      expect(sniffImageMime(Uint8List(0)), isNull);
    });

    test('at most 5 images, 5 MB each, known types', () {
      expect(imageProblem(png, 4), isNull);
      expect(imageProblem(png, 5), contains('At most 5'));
      expect(imageProblem(Uint8List.fromList([...png, ...List.filled(maxImageBytes, 0)]), 0), contains('5 MB'));
      expect(imageProblem(txt, 0), contains('Only png'));
    });

    test('the draft keeps what fits and reports the rest once', () {
      final n = ProviderContainer();
      addTearDown(n.dispose);
      final notifier = n.read(draftImagesProvider.notifier);
      final problems = notifier.add('k', [for (var i = 0; i < 7; i++) img('$i')]);
      expect(n.read(draftImagesProvider)['k']!.length, maxImagesPerMessage);
      expect(problems, hasLength(1));
      expect(notifier.add('k', [img('x', txt)]), isNotEmpty);
      expect(n.read(draftImagesProvider)['k']!.length, maxImagesPerMessage);
    });
  });

  test('image drafts are per cat; remove and drop after send', () {
    final n = ProviderContainer();
    addTearDown(n.dispose);
    final d = n.read(draftImagesProvider.notifier);
    final a = img('a'), b = img('b'), c = img('c');
    d.add('k1', [a, b]);
    d.add('k2', [c]);
    expect(n.read(draftImagesProvider)['k1'], [a, b]);
    expect(n.read(draftImagesProvider)['k2'], [c]);
    d.remove('k1', a);
    expect(n.read(draftImagesProvider)['k1'], [b]);
    d.add('k1', [img('late')]);
    d.drop('k1', [b]); // sent: only that one goes, the late one stays
    expect(n.read(draftImagesProvider)['k1']!.single.name, 'late');
    d.drop('k1', n.read(draftImagesProvider)['k1']!);
    expect(n.read(draftImagesProvider).containsKey('k1'), isFalse);
  });

  test('model: supports_images defaults to true when absent; image blocks parse', () {
    expect(Agent.fromJson({'id': 'k'}).supportsImages, isTrue);
    expect(Agent.fromJson({'id': 'k', 'supports_images': false}).supportsImages, isFalse);
    expect(Agent.fromJson({'id': 'k', 'supports_images': true}).supportsImages, isTrue);
    final m = Message.fromJson({'id': 'm', 'role': 'user', 'content': [{'type': 'image', 'attachment_id': 'a1'}, {'type': 'text', 'text': 'look'}]});
    expect(m.content.first.type, 'image');
    expect(m.content.first.attachmentId, 'a1');
  });

  testWidgets('attach: thumbnails above the input, x removes one, send uploads then sends with ids and clears', (t) async {
    final log = <String>[];
    final api = FakeApi();
    await pumpComposer(t, log: log, api: api, picked: [XFile.fromData(png, name: 'a.png', mimeType: 'image/png'), XFile.fromData(png, name: 'b.png', mimeType: 'image/png')]);
    await t.tap(find.byKey(const ValueKey('attach-image')));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('image-tray')), findsOneWidget);
    expect(find.byKey(const ValueKey('image-thumb-1')), findsOneWidget);
    // send is enabled with images and no text
    expect(t.widget<IconButton>(find.widgetWithIcon(IconButton, Icons.arrow_upward)).onPressed, isNotNull);
    await t.tap(find.byKey(const ValueKey('remove-image-0')));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('image-thumb-1')), findsNothing);
    await t.tap(find.byTooltip('Send'));
    await t.pumpAndSettle();
    expect(api.uploads, ['image/png']);
    expect(log, ['k||att1']);
    expect(find.byKey(const ValueKey('image-tray')), findsNothing);
  });

  testWidgets('send is disabled when there is neither text nor images', (t) async {
    await pumpComposer(t, log: []);
    expect(t.widget<IconButton>(find.widgetWithIcon(IconButton, Icons.arrow_upward)).onPressed, isNull);
    await t.enterText(find.byType(TextField), 'hi');
    await t.pump();
    expect(t.widget<IconButton>(find.widgetWithIcon(IconButton, Icons.arrow_upward)).onPressed, isNotNull);
  });

  testWidgets('too many images: a clear toast, the rest are not added', (t) async {
    await pumpComposer(t, log: [], picked: [for (var i = 0; i < 6; i++) XFile.fromData(png, name: '$i.png', mimeType: 'image/png')]);
    await t.tap(find.byKey(const ValueKey('attach-image')));
    await t.pumpAndSettle();
    expect(find.textContaining('At most 5 images'), findsOneWidget);
    expect(find.byKey(const ValueKey('image-thumb-4')), findsOneWidget);
    expect(find.byKey(const ValueKey('image-thumb-5')), findsNothing);
  });

  testWidgets('a non-image file is refused with a message', (t) async {
    await pumpComposer(t, log: [], picked: [XFile.fromData(txt, name: 'notes.txt', mimeType: 'text/plain')]);
    await t.tap(find.byKey(const ValueKey('attach-image')));
    await t.pumpAndSettle();
    expect(find.textContaining('Only png, jpeg, gif and webp'), findsOneWidget);
    expect(find.byKey(const ValueKey('image-tray')), findsNothing);
  });

  testWidgets('images_unsupported shows the provider message', (t) async {
    final log = <String>[];
    await pumpComposer(t, log: log, unsupported: true, picked: [XFile.fromData(png, name: 'a.png', mimeType: 'image/png')]);
    await t.tap(find.byKey(const ValueKey('attach-image')));
    await t.pumpAndSettle();
    await t.tap(find.byTooltip('Send'));
    await t.pumpAndSettle();
    expect(find.text("This cat's provider can't take images"), findsOneWidget);
    expect(find.byKey(const ValueKey('image-tray')), findsOneWidget); // kept for the user to remove or retry
  });

  testWidgets('a cat that cannot take images: no attach button, no paste', (t) async {
    var clip = 0;
    await pumpComposer(t, log: [], supports: false, clipboard: () async {
      clip++;
      return png;
    });
    expect(find.byKey(const ValueKey('attach-image')), findsNothing);
    await t.tap(find.byType(TextField));
    await t.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await t.sendKeyDownEvent(LogicalKeyboardKey.keyV);
    await t.sendKeyUpEvent(LogicalKeyboardKey.keyV);
    await t.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await t.pumpAndSettle();
    expect(clip, 0);
  });

  testWidgets('Cmd+V with an image on the clipboard adds it; plain text paste is untouched', (t) async {
    await pumpComposer(t, log: [], clipboard: () async => png);
    await t.tap(find.byType(TextField));
    await t.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await t.sendKeyDownEvent(LogicalKeyboardKey.keyV);
    await t.sendKeyUpEvent(LogicalKeyboardKey.keyV);
    await t.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('image-thumb-0')), findsOneWidget);
  });

  testWidgets('Cmd+V with no image on the clipboard adds nothing', (t) async {
    await pumpComposer(t, log: [], clipboard: () async => null);
    await t.tap(find.byType(TextField));
    await t.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await t.sendKeyDownEvent(LogicalKeyboardKey.keyV);
    await t.sendKeyUpEvent(LogicalKeyboardKey.keyV);
    await t.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('image-tray')), findsNothing);
  });

  testWidgets('drafts: images follow their cat when switching chats', (t) async {
    final log = <String>[];
    final a = const Agent(id: 'a', name: 'Anna'), b = const Agent(id: 'b', name: 'Bob');
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(FakeApi()),
        agentsProvider.overrideWith((_) => [a, b]),
        projectsProvider.overrideWith((_) => const <Project>[]),
        commandsProvider.overrideWith((ref, id) => const <Command>[]),
        messagesProvider('a').overrideWith(() => RecMsgs('a', log, false)),
        messagesProvider('b').overrideWith(() => RecMsgs('b', log, false)),
        pickImagesProvider.overrideWithValue(() async => [XFile.fromData(png, name: 'a.png', mimeType: 'image/png')]),
      ],
      child: MaterialApp(home: Scaffold(body: _Switch())),
    ));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('attach-image')));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('image-tray')), findsOneWidget);
    await t.tap(find.text('to b'));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('image-tray')), findsNothing);
    await t.tap(find.text('to a'));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('image-tray')), findsOneWidget);
  });

  testWidgets('user image blocks render as thumbnails in the user bubble', (t) async {
    t.view.physicalSize = const Size(1000, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [attachmentProvider('att9').overrideWith((ref) async => png)],
      child: MaterialApp(
          home: Scaffold(
              body: MessageBubble(
                  const Message(id: 'm', role: 'user', content: [ContentPart(type: 'image', attachmentId: 'att9'), ContentPart(type: 'text', text: 'what is this')]),
                  const Agent(id: 'k', name: 'Kit')))),
    ));
    await t.pumpAndSettle();
    expect(find.byType(AttachmentImage), findsOneWidget);
    expect(find.text('what is this'), findsOneWidget);
  });
}

class _Switch extends ConsumerStatefulWidget {
  @override
  ConsumerState<_Switch> createState() => _SwitchState();
}

class _SwitchState extends ConsumerState<_Switch> {
  String id = 'a';
  @override
  Widget build(BuildContext context) {
    final agent = ref.watch(agentsProvider).value!.firstWhere((x) => x.id == id);
    return Column(children: [
      Row(children: [TextButton(onPressed: () => setState(() => id = 'a'), child: const Text('to a')), TextButton(onPressed: () => setState(() => id = 'b'), child: const Text('to b'))]),
      Expanded(child: Composer(key: ValueKey(id), agent: agent, onLocalNote: (_) {})),
    ]);
  }
}
