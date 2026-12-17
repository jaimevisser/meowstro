import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/agent_shell.dart';
import 'package:meowstro/ui/center/chat/cat_phrases.dart';
import 'package:meowstro/ui/center/chat/cat_bubble.dart';

const boss = CatRef(id: 'pv', name: 'Boss', kind: 'purrvisor');
const kit = CatRef(id: 'k', name: 'Kit');
const other = CatRef(id: 'k2', name: 'Pip');

int _t(int day, int h) => DateTime.now().subtract(Duration(days: day)).copyWith(hour: h, minute: 5).millisecondsSinceEpoch;

class _Api extends ApiClient {
  _Api(this.data) : super('http://127.0.0.1:1', 'x');
  final List<CatMessage> data; // newest first
  final calls = <String>[];
  @override
  Future<CatMessagePage> catMessages(String id, {String with_ = '', String kind = '', String before = '', int limit = 50}) async {
    calls.add('with=$with_ kind=$kind before=$before');
    var l = data.where((m) => (m.from.id == id || m.to.id == id || m.cc.any((c) => c.id == id)) && (with_.isEmpty || m.from.id == with_ || m.to.id == with_) && (kind.isEmpty || m.kind == kind)).toList();
    if (before.isNotEmpty) l = l.skipWhile((m) => m.id != before).skip(1).toList();
    return CatMessagePage(l.take(limit).toList(), l.length > limit);
  }
}

CatMessage msg(String id, CatRef from, CatRef to, String kind, String text, int at, {String chat = '', List<CatRef> cc = const []}) => CatMessage(id: id, from: from, to: to, kind: kind, text: text, createdAt: at, chatMessageId: chat, cc: cc);

class _Msgs extends MessagesNotifier {
  _Msgs(super.agentId, this.list);
  final List<Message> list;
  @override
  Future<MessagesState> build() async => MessagesState(list);
}

final showShell = ValueNotifier(true);

Future<(_Api, StreamController<ApiEvent>)> open(WidgetTester t, List<CatMessage> data, {List<Message> chat = const [], String status = ''}) async {
  t.view.physicalSize = const Size(1400, 1000);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  showShell.value = true;
  final api = _Api(data);
  final ev = StreamController<ApiEvent>.broadcast();
  addTearDown(ev.close);
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      eventStreamProvider.overrideWithValue(ev.stream),
      agentsProvider.overrideWith((_) => [Agent(id: 'k', name: 'Kit', status: status), const Agent(id: 'pv', name: 'Boss', kind: 'purrvisor')]),
      feedProvider.overrideWith((_) => const <FeedItem>[]),
      tasksProvider.overrideWith((ref, id) => const <TaskInfo>[]),
      commandsProvider.overrideWith((ref, id) => const <Command>[]),
      toysProvider.overrideWith((_) => const ToyCatalog([], {})),
      accountsProvider.overrideWith((_) => const <Account>[]),
      projectsProvider.overrideWith((_) => const <Project>[]),
      nodesProvider.overrideWith((_) => const <MNode>[]),
      messagesProvider('k').overrideWith(() => _Msgs('k', chat)),
    ],
    child: MaterialApp(home: Scaffold(body: ValueListenableBuilder<bool>(valueListenable: showShell, builder: (_, on, _) => on ? const AgentShell('k') : const Text('elsewhere')))),
  ));
  // a working cat's pulse never settles
  if (status == 'working') {
    await t.pump(const Duration(seconds: 1));
  } else {
    await t.pumpAndSettle();
  }
  return (api, ev);
}

Future<void> pick(WidgetTester t, String key, String label) async {
  await t.tap(find.byKey(ValueKey(key)));
  await t.pumpAndSettle();
  await t.tap(find.text(label).last);
  await t.pumpAndSettle();
}

void main() {
  final data = [
    msg('c4', kit, boss, 'report', 'Done with **the thing**', _t(0, 12)),
    msg('c3', boss, kit, 'answer', 'Use port 8080', _t(0, 11), chat: 'm9'),
    msg('c2', kit, other, 'note', 'FYI for Pip', _t(1, 15)),
    msg('c1', boss, kit, 'prompt', 'Build the widget', _t(1, 9)),
  ];

  testWidgets('tabs switch and are remembered; Chat is the default', (t) async {
    await open(t, data, chat: [const Message(id: 'm1', role: 'assistant', content: [ContentPart(type: 'text', text: 'hello from chat')])]);
    expect(find.textContaining('hello from chat', findRichText: true), findsOneWidget);
    expect(find.byKey(const ValueKey('filter-kind')), findsNothing);
    await t.tap(find.text('Messages'));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('filter-kind')), findsOneWidget);
    // leave the screen and come back: still on Messages
    final c = ProviderScope.containerOf(t.element(find.byType(AgentShell)));
    expect(c.read(agentTabProvider)['k'], AgentTab.messages);
    showShell.value = false;
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('filter-kind')), findsNothing);
    showShell.value = true;
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('filter-kind')), findsOneWidget);
  });

  testWidgets('rows show direction, kind chip, counterpart, day groups; open in chat switches tabs', (t) async {
    await open(t, data);
    await t.tap(find.text('Messages'));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('day-Today')), findsOneWidget);
    expect(find.byKey(const ValueKey('day-Yesterday')), findsOneWidget);
    expect(t.widget<Text>(find.byKey(const ValueKey('dir-c4'))).data, 'to'); // kit -> boss: outgoing
    expect(t.widget<Text>(find.byKey(const ValueKey('dir-c3'))).data, 'from');
    expect(t.widget<Text>(find.descendant(of: find.byKey(const ValueKey('counterpart-c4')), matching: find.byType(Text))).data, 'Boss');
    expect(t.widget<Text>(find.descendant(of: find.byKey(const ValueKey('counterpart-c2')), matching: find.byType(Text))).data, 'Pip');
    for (final k in ['report', 'answer', 'note', 'prompt']) {
      expect(find.text(k), findsOneWidget);
    }
    expect(find.textContaining('Use port 8080', findRichText: true), findsOneWidget);
    // chronological: oldest above newest
    expect(t.getTopLeft(find.byKey(const ValueKey('cat-msg-c1'))).dy, lessThan(t.getTopLeft(find.byKey(const ValueKey('cat-msg-c4'))).dy));
    // only messages that were delivered into the transcript can be opened
    expect(find.byKey(const ValueKey('open-chat-c4')), findsNothing);
    await t.tap(find.byKey(const ValueKey('open-chat-c3')));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('filter-kind')), findsNothing);
    expect(ProviderScope.containerOf(t.element(find.byType(AgentShell))).read(agentTabProvider)['k'], AgentTab.chat);
  });

  testWidgets('counterpart is clickable and opens that cat', (t) async {
    await open(t, data);
    await t.tap(find.text('Messages'));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('counterpart-c4')));
    await t.pump();
    final sel = ProviderScope.containerOf(t.element(find.byType(AgentShell))).read(selectionProvider);
    expect((sel.view, sel.id), (AppView.agent, 'pv'));
  });

  testWidgets('filters by kind and by counterpart (server side)', (t) async {
    final (api, _) = await open(t, data);
    await t.tap(find.text('Messages'));
    await t.pumpAndSettle();
    await pick(t, 'filter-kind', 'answer');
    expect(find.byKey(const ValueKey('cat-msg-c3')), findsOneWidget);
    expect(find.byKey(const ValueKey('cat-msg-c4')), findsNothing);
    expect(api.calls.last, 'with= kind=answer before=');
    await pick(t, 'filter-kind', 'All kinds');
    await pick(t, 'filter-cat', 'Pip');
    expect(find.byKey(const ValueKey('cat-msg-c2')), findsOneWidget);
    expect(find.byKey(const ValueKey('cat-msg-c4')), findsNothing);
    expect(api.calls.last, 'with=k2 kind= before=');
    await pick(t, 'filter-kind', 'review');
    expect(find.textContaining('No messages match'), findsOneWidget);
  });

  testWidgets('empty state', (t) async {
    await open(t, const []);
    await t.tap(find.text('Messages'));
    await t.pumpAndSettle();
    expect(find.textContaining('No messages between Kit and other cats yet'), findsOneWidget);
  });

  testWidgets('loads older pages with before=<oldest id> while has_more', (t) async {
    final many = [for (var i = 120; i >= 1; i--) msg('c${i.toString().padLeft(3, '0')}', boss, kit, 'prompt', 'message $i', _t(0, 10))];
    final (api, _) = await open(t, many);
    await t.tap(find.text('Messages'));
    await t.pumpAndSettle();
    await t.scrollUntilVisible(find.byKey(const ValueKey('load-older')), -500, scrollable: find.descendant(of: find.byType(ListView).first, matching: find.byType(Scrollable)).first); // 50 of 120 loaded
    await t.tap(find.byKey(const ValueKey('load-older')));
    await t.pumpAndSettle();
    expect(api.calls.last, 'with= kind= before=c071'); // oldest of the first page
    final c = ProviderScope.containerOf(t.element(find.byType(AgentShell)));
    expect(c.read(catMessagesProvider(const CatMsgQuery('k'))).value!.items.length, 100);
  });

  testWidgets('a live cat_message.created shows up; items of other cats are ignored', (t) async {
    final (_, ev) = await open(t, data);
    await t.tap(find.text('Messages'));
    await t.pumpAndSettle();
    ev.add(const ApiEvent(id: 'e1', type: 'cat_message.created', payload: {'id': 'c5', 'from': {'id': 'pv', 'name': 'Boss', 'kind': 'purrvisor'}, 'to': {'id': 'k', 'name': 'Kit'}, 'kind': 'prompt', 'text': 'brand new', 'created_at': 1}));
    ev.add(const ApiEvent(id: 'e2', type: 'cat_message.created', payload: {'id': 'c6', 'from': {'id': 'x', 'name': 'X'}, 'to': {'id': 'y', 'name': 'Y'}, 'kind': 'prompt', 'text': 'not mine', 'created_at': 1}));
    await t.pumpAndSettle();
    expect(find.textContaining('brand new', findRichText: true), findsOneWidget);
    expect(find.textContaining('not mine', findRichText: true), findsNothing);
  });

  testWidgets('Chat: attribution only for messages with from', (t) async {
    await open(t, const [], chat: [
      const Message(id: 'm1', role: 'user', content: [ContentPart(type: 'text', text: 'typed by the user')]),
      const Message(id: 'm2', role: 'user', from: boss, content: [ContentPart(type: 'text', text: 'task from the boss')]),
      const Message(id: 'm3', role: 'system', from: other, content: [ContentPart(type: 'text', text: 'report from pip')]),
    ]);
    expect(find.byKey(const ValueKey('cat-bubble')), findsNWidgets(2));
    expect(find.text('Boss'), findsOneWidget);
    expect(find.text('Pip'), findsOneWidget);
    expect(find.ancestor(of: find.textContaining('task from the boss', findRichText: true), matching: find.byKey(const ValueKey('cat-bubble'))), findsOneWidget);
    expect(find.textContaining('typed by the user', findRichText: true), findsOneWidget);
    expect(find.byType(CatBubble), findsNWidgets(2));
  });

  test('models tolerate absent fields', () {
    final m = Message.fromJson({'id': 'a', 'role': 'user'});
    expect(m.from, isNull);
    expect(Message.fromJson({'id': 'a', 'role': 'user', 'from': {'id': 'pv', 'name': 'Boss', 'avatar_seed': 's', 'kind': 'purrvisor'}}).from!.isPurrvisor, isTrue);
    final c = CatMessage.fromJson({'id': 'c', 'from': {'id': 'a'}, 'to': {'id': 'b'}});
    expect((c.kind, c.text, c.replyTo, c.chatMessageId, c.from.avatarSeed), ('prompt', '', '', '', 'a'));
    expect(CatMessage.fromJson({}).from.id, '');
  });

  group('supervisor copies', () {
    const pip = CatRef(id: 'k2', name: 'Pip');
    const zed = CatRef(id: 'k3', name: 'Zed');
    final copies = [
      msg('c9', pip, zed, 'note', 'sibling **chatter**', _t(0, 13), chat: 'm5', cc: const [boss]),
      msg('c8', boss, kit, 'prompt', 'direct to me', _t(0, 10)),
    ];

    testWidgets('copy rows: A -> B (copy), both clickable, no direction, no open-in-chat', (t) async {
      t.view.physicalSize = const Size(1400, 1000);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      final api = _Api(copies);
      await t.pumpWidget(ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(api),
          eventStreamProvider.overrideWithValue(const Stream<ApiEvent>.empty()),
          agentsProvider.overrideWith((_) => [const Agent(id: 'pv', name: 'Boss', kind: 'purrvisor')]),
          feedProvider.overrideWith((_) => const <FeedItem>[]),
          tasksProvider.overrideWith((ref, id) => const <TaskInfo>[]),
          commandsProvider.overrideWith((ref, id) => const <Command>[]),
          toysProvider.overrideWith((_) => const ToyCatalog([], {})),
          accountsProvider.overrideWith((_) => const <Account>[]),
          projectsProvider.overrideWith((_) => const <Project>[]),
          nodesProvider.overrideWith((_) => const <MNode>[]),
          messagesProvider('pv').overrideWith(() => _Msgs('pv', const [])),
        ],
        child: const MaterialApp(home: Scaffold(body: AgentShell('pv'))),
      ));
      await t.pumpAndSettle();
      await t.tap(find.text('Messages'));
      await t.pumpAndSettle();
      expect(find.byKey(const ValueKey('copy-chip-c9')), findsOneWidget);
      expect(find.byKey(const ValueKey('copy-chip-c8')), findsNothing); // direct rows are not copies
      expect(find.byKey(const ValueKey('dir-c9')), findsNothing);
      expect(find.byKey(const ValueKey('open-chat-c9')), findsNothing); // even with a chat_message_id
      final row = find.byKey(const ValueKey('cat-msg-c9'));
      expect(find.descendant(of: row, matching: find.text('Pip')), findsOneWidget);
      expect(find.descendant(of: row, matching: find.text('Zed')), findsOneWidget);
      expect(find.descendant(of: row, matching: find.text('note')), findsOneWidget);
      expect(find.textContaining('sibling', findRichText: true), findsOneWidget);
      expect(t.widget<Text>(find.byKey(const ValueKey('dir-c8'))).data, 'to');
      await t.tap(find.byKey(const ValueKey('copy-to-c9')));
      await t.pump();
      final sel = ProviderScope.containerOf(t.element(find.byType(AgentShell))).read(selectionProvider);
      expect((sel.view, sel.id), (AppView.agent, 'k3'));
      // the cat filter offers both ends of copies, not the cat itself
      await t.tap(find.byKey(const ValueKey('filter-cat')));
      await t.pumpAndSettle();
      expect(find.text('Pip'), findsWidgets);
      expect(find.text('Zed'), findsWidgets);
      await t.tap(find.text('Zed').last);
      await t.pumpAndSettle();
      expect(find.byKey(const ValueKey('cat-msg-c9')), findsOneWidget);
      expect(find.byKey(const ValueKey('cat-msg-c8')), findsNothing);
      expect(api.calls.last, 'with=k3 kind= before=');
    });

    testWidgets('a live cc-only message appears', (t) async {
      final (_, ev) = await open(t, const []);
      await t.tap(find.text('Messages'));
      await t.pumpAndSettle();
      ev.add(const ApiEvent(id: 'e1', type: 'cat_message.created', payload: {'id': 'c7', 'from': {'id': 'a', 'name': 'Ann'}, 'to': {'id': 'b', 'name': 'Bo'}, 'cc': [{'id': 'k', 'name': 'Kit'}], 'kind': 'note', 'text': 'overheard', 'created_at': 1}));
      await t.pumpAndSettle();
      expect(find.textContaining('overheard', findRichText: true), findsOneWidget);
      expect(find.byKey(const ValueKey('copy-chip-c7')), findsOneWidget);
    });

    test('model: cc tolerates absence; isCopyFor', () {
      expect(CatMessage.fromJson({'id': 'x', 'from': {'id': 'a'}, 'to': {'id': 'b'}}).cc, isEmpty);
      final c = CatMessage.fromJson({'id': 'x', 'from': {'id': 'a'}, 'to': {'id': 'b'}, 'cc': [{'id': 'pv', 'name': 'Boss'}]});
      expect(c.isCopyFor('pv'), isTrue);
      expect(c.isCopyFor('a'), isFalse);
      expect(c.isCopyFor('zz'), isFalse);
      expect(c.others('pv').map((r) => r.id), ['a', 'b']);
      expect(const CatMsgQuery('pv').matches(c), isTrue);
      expect(const CatMsgQuery('pv', counterpart: 'b').matches(c), isTrue);
      expect(const CatMsgQuery('pv', counterpart: 'q').matches(c), isFalse);
    });
  });

  test('stripMessageId removes only a trailing id line', () {
    expect(stripMessageId('Hello **there**\n\n[message id: 01M9T30X7TKAVNEBYE71NM5H4C]'), 'Hello **there**');
    expect(stripMessageId('Hello\n\n[message id: 01ABC]\n'), 'Hello');
    expect(stripMessageId('see [message id: 01ABC] in the middle'), 'see [message id: 01ABC] in the middle');
    expect(stripMessageId('plain'), 'plain');
  });

  testWidgets('cat bubble hides the id line, user text keeps it', (t) async {
    await open(t, const [], chat: [
      const Message(id: 'm1', role: 'user', from: boss, content: [ContentPart(type: 'text', text: 'task from boss\n\n[message id: 01ABC]')]),
      const Message(id: 'm2', role: 'user', content: [ContentPart(type: 'text', text: 'mine\n\n[message id: 01XYZ]')]),
    ]);
    expect(find.textContaining('01ABC', findRichText: true), findsNothing);
    expect(find.textContaining('task from boss', findRichText: true), findsOneWidget);
    expect(find.textContaining('01XYZ', findRichText: true), findsOneWidget);
  });

  testWidgets('the working indicator shows only while the cat is working', (t) async {
    await open(t, data, status: 'working');
    expect(find.byIcon(Icons.pets), findsOneWidget);
    expect(catPhrases, contains(t.widget<Text>(find.descendant(of: find.byType(AnimatedSwitcher), matching: find.byType(Text))).data));
  });

  testWidgets('no working indicator for an idle cat', (t) async {
    await open(t, data, status: 'idle');
    expect(find.byIcon(Icons.pets), findsNothing);
  });
}
