import 'package:file_selector/file_selector.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/composer_seams.dart';
import 'package:meowstro/ui/center/chat/reply_field.dart';

import 'images_test.dart' show png;

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
  final answers = <String>[];
  @override
  Future<String> uploadAttachment(Uint8List bytes, String contentType) async => 'att1';
  @override
  Future<void> answerFeed(String id, String answer, {List<String> attachments = const []}) async => answers.add('$id|$answer|${attachments.join(',')}');
}

void main() {
  Future<_Api> pump(WidgetTester t, {bool supports = true}) async {
    t.view.physicalSize = const Size(1000, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api();
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        agentsProvider.overrideWith((_) => [Agent(id: 'k', name: 'Kit', supportsImages: supports)]),
        pickImagesProvider.overrideWithValue(() async => [XFile.fromData(png, name: 'a.png')]),
      ],
      child: const MaterialApp(home: Scaffold(body: ReplyField(FeedItem(id: 'f1', agentId: 'k', kind: 'question')))),
    ));
    await t.pumpAndSettle();
    return api;
  }

  testWidgets('attach shows a thumbnail and the answer carries the uploaded id', (t) async {
    final api = await pump(t);
    await t.tap(find.byKey(const ValueKey('reply-attach-image')));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('image-thumb-0')), findsOneWidget);
    await t.tap(find.byIcon(Icons.send));
    await t.pumpAndSettle();
    expect(api.answers, ['f1||att1']);
    expect(find.byKey(const ValueKey('image-thumb-0')), findsNothing);
  });

  testWidgets('no attach button when the cat cannot take images', (t) async {
    await pump(t, supports: false);
    expect(find.byKey(const ValueKey('reply-attach-image')), findsNothing);
  });
}
