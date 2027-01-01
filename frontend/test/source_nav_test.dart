import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/source_focus.dart';
import 'package:meowstro/state/source_logic.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:meowstro/ui/center/chat/feed_card.dart';
import 'package:meowstro/ui/center/chat/message_bubble.dart';
import 'package:meowstro/ui/center/feed/feed_page.dart';
import 'package:meowstro/ui/home.dart';
import 'package:shared_preferences/shared_preferences.dart';

typedef J = Map<String, dynamic>;

/// A fake backend behind a real [ApiClient]: records every request (method, path, body) so a test can prove that
/// opening a source only reads, and serves a transcript with the backend's paging rules.
class FakeNode implements HttpClientAdapter {
  final requests = <({String method, String path, Object? body})>[];
  final queues = <String, J>{'pv': {'agent_id': 'pv', 'paused': false, 'items': <J>[], 'finished': <J>[]}, 'pv2': {'agent_id': 'pv2', 'paused': false, 'items': <J>[], 'finished': <J>[]}};
  J get queue => queues['pv']!;
  set queue(J q) => queues['pv'] = q;
  List<J> agents = [
    {'id': 'pv', 'name': 'Taco', 'kind': 'purrvisor'},
    {'id': 'pv2', 'name': 'Mochi', 'kind': 'purrvisor'},
    {'id': 'kk', 'name': 'Kit', 'kind': 'agent'},
  ];
  /// transcript length per cat: messages m1..mN, with the ids prefixed by the cat for anyone but pv
  final totals = <String, int>{'pv': 450, 'kk': 0, 'pv2': 0};
  int get total => totals['pv']!;
  set total(int v) => totals['pv'] = v;
  List<String> getsOf(String agent, {int since = 0}) => [for (final r in requests.skip(since)) if (r.method == 'GET' && r.path == '/agents/$agent/messages') r.path];
  List<J> purrs = [], hairballs = [];
  /// older pages (`before_seq`) answer 500, like a flaky node
  bool failOlderPages = false;
  /// seqs whose message was sent by another cat (hidden in the chat by the "hide cat messages" setting)
  final fromOther = <int>{};
  String Function(int seq) textOf = (i) => 'row $i';
  List<String> get mutations => [for (final r in requests) if (r.method != 'GET') '${r.method} ${r.path}'];
  List<J> get posted => [for (final r in requests) if (r.method == 'POST' && r.body is Map) Map<String, dynamic>.from(r.body as Map)];

  J _msg(String a, int i) => {'id': a == 'pv' ? 'm$i' : '$a-m$i', 'agent_id': a, 'seq': i, 'role': i.isEven ? 'assistant' : 'user', 'content': [{'type': 'text', 'text': textOf(i)}], if (fromOther.contains(i)) 'from': {'id': 'other', 'name': 'Other', 'kind': 'agent'}};

  @override
  void close({bool force = false}) {}

  @override
  Future<ResponseBody> fetch(RequestOptions o, Stream<Uint8List>? body, Future<void>? cancel) async {
    requests.add((method: o.method, path: o.path, body: o.data));
    Object data = <String, dynamic>{};
    final headers = <String, List<String>>{'content-type': ['application/json']};
    final q = o.queryParameters;
    if (o.method == 'GET') {
      if (o.path == '/agents') {
        data = agents;
      } else if (RegExp(r'^/agents/[^/]+/work$').hasMatch(o.path)) {
        data = queues[o.path.split('/')[2]] ?? <String, dynamic>{};
      } else if (RegExp(r'^/agents/[^/]+/messages$').hasMatch(o.path)) {
        final a = o.path.split('/')[2];
        final total = totals[a] ?? 0;
        final limit = int.tryParse('${q['limit'] ?? 200}') ?? 200;
        final before = q['before_seq'] == null ? null : int.parse('${q['before_seq']}');
        if (failOlderPages && q['before_seq'] != null) {
          return ResponseBody.fromString('{"error":"boom"}', 500, headers: headers);
        }
        final all = [for (var i = 1; i <= total; i++) if (before == null || i < before) i];
        final page = all.length <= limit ? all : all.sublist(all.length - limit);
        headers['x-has-more-before'] = ['${all.length > page.length}'];
        data = [for (final i in page) _msg(a, i)];
      } else if (o.path == '/feed') {
        data = q['kind'] == 'purr' ? purrs : hairballs;
      } else {
        data = <J>[];
      }
    } else if (o.path.endsWith('/work')) {
      data = {'id': 'new', 'agent_id': 'pv', 'text': 'x', 'state': 'queued'};
    }
    return ResponseBody.fromString(jsonEncode(data), 200, headers: headers);
  }
}

J _item(String id, String state, {J? source, String text = ''}) => {'id': id, 'agent_id': 'pv', 'text': text.isEmpty ? 'item $id' : text, 'intent': 'do', 'state': state, 'source_ref': ?source};

J _feed(String id, {String kind = 'message', String title = 'Title', String body = 'Body text'}) => {'id': id, 'agent_id': 'pv', 'agent_name': 'Taco', 'kind': kind, 'title': title, 'body': body, 'state': 'open'};

Future<ProviderContainer> _pumpApp(WidgetTester t, FakeNode node, {Size size = const Size(1000, 800), Widget? home}) async {
  SharedPreferences.setMockInitialValues({});
  t.view.physicalSize = size;
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final c = ProviderContainer(overrides: [
    apiProvider.overrideWithValue(ApiClient('http://node', 'x', dio: Dio()..httpClientAdapter = node)),
    eventStreamProvider.overrideWithValue(const Stream<ApiEvent>.empty()),
    tasksProvider.overrideWith((ref, id) => const <TaskInfo>[]),
    commandsProvider.overrideWith((ref, id) => const <Command>[]),
    toysProvider.overrideWith((_) => const ToyCatalog([], {})),
    accountsProvider.overrideWith((_) => const <Account>[]),
    projectsProvider.overrideWith((_) => const <Project>[]),
    nodesProvider.overrideWith((_) => const <MNode>[]),
    boopsProvider.overrideWith((_) async => const <Boop>[]),
  ]);
  addTearDown(c.dispose);
  if (home == null) {
    c.read(selectionProvider.notifier).go(AppView.agent, id: 'pv');
    c.read(agentTabProvider.notifier).set('pv', AgentTab.work);
  }
  await t.pumpWidget(UncontrolledProviderScope(container: c, child: MaterialApp(home: Scaffold(body: home ?? const CenterPane()))));
  await t.pumpAndSettle();
  return c;
}

Finder _src(String id) => find.byKey(ValueKey('source-$id'));

void _selectAll(WidgetTester t, Finder within) => t.state<SelectableRegionState>(find.descendant(of: within, matching: find.byType(SelectableRegion)).first).selectAll(SelectionChangedCause.keyboard);

void main() {
  group('source ref format', () {
    test('a selection is kept exactly; only the quoted excerpt is capped', () {
      const sel = '  keep   this\n\nexactly  ';
      expect(sourceRef('message', 'M1', agentId: 'pv', selection: sel), {'kind': 'message', 'id': 'M1', 'agent_id': 'pv', 'quote': sel});
      final long = '${'é' * 1500}END';
      final r = sourceRef('purr', 'P', selection: long)!;
      expect((r['quote'] as String).runes.length, maxQuoteChars);
      expect(r['quote_truncated'], true);
      expect(long.startsWith(r['quote'] as String), isTrue);
    });
    test('without a selection the ref is the old {kind, id}', () {
      expect(sourceRef('purr', 'P'), {'kind': 'purr', 'id': 'P'});
      expect(sourceRef('purr', 'P', selection: ' \n '), {'kind': 'purr', 'id': 'P'});
      expect(sourceRef('', 'P'), isNull);
      expect(sourceRef('purr', ''), isNull);
    });
    test('old, partial and foreign refs parse without throwing', () {
      WorkItem w(Object? ref) => WorkItem.fromJson({'id': 'w', 'source_ref': ref});
      expect(w(null).source.isEmpty, isTrue);
      expect(w({}).source.isEmpty, isTrue);
      expect(w('oops').source.isEmpty, isTrue);
      expect(w({'kind': 'message', 'id': 'M'}).source.canOpen, isTrue);
      expect(w({'kind': 'message', 'id': 'M'}).source.hasQuote, isFalse);
      expect(w({'kind': 'message'}).source.canOpen, isFalse);
      expect(w({'id': 'only-an-id'}).source.canOpen, isFalse);
      expect(w({'kind': 'email', 'id': 'x', 'weird': 1}).source.canOpen, isFalse);
      final s = w({'kind': 'message', 'id': 'M', 'agent_id': 'pv', 'quote': 'q', 'quote_truncated': true, 'start': 3}).source;
      expect([s.agentId, s.quote, s.quoteTruncated, s.label], ['pv', 'q', true, 'selection from message']);
      expect(w({'kind': 'purr', 'id': 'P'}).sourceKind, 'purr');
    });
    test('the excerpt is one calm line', () {
      expect(quoteExcerpt('a\n\n  b   c'), 'a b c');
      expect(quoteExcerpt('x' * 300, max: 10), '${'x' * 10}…');
    });
  });

  group('Queue this selection', () {
    testWidgets('the chip floats: the text does not move or resize and the selection is kept', (t) async {
      final node = FakeNode();
      await _pumpApp(t, node, home: Align(alignment: Alignment.topLeft, child: MessageBubble(Message(id: 'MF', role: 'user', content: [ContentPart(type: 'text', text: 'select me please')]), const Agent(id: 'pv', name: 'Taco', kind: 'purrvisor'))));
      final bubble = find.byType(MessageBubble);
      final region = find.descendant(of: bubble, matching: find.byType(SelectableRegion)).first;
      final sizeBefore = t.getSize(bubble);
      final posBefore = t.getTopLeft(region);
      final stateBefore = t.state<SelectableRegionState>(region);
      expect(find.byKey(const ValueKey('queue-selection')), findsNothing);
      _selectAll(t, bubble);
      await t.pumpAndSettle();
      expect(find.byKey(const ValueKey('queue-selection')), findsOneWidget);
      expect(t.getSize(bubble), sizeBefore, reason: 'the chip must not change the layout');
      expect(t.getTopLeft(region), posBefore);
      // same SelectionArea state (not rebuilt from scratch) and the chip, which follows the live selection, stays
      expect(t.state<SelectableRegionState>(find.descendant(of: bubble, matching: find.byType(SelectableRegion)).first), same(stateBefore));
      await t.pump(const Duration(seconds: 1));
      expect(find.byKey(const ValueKey('queue-selection')), findsOneWidget);
    });

    testWidgets('a long selection in a chat message is the editable brief, untouched, with a quote ref', (t) async {
      final node = FakeNode();
      final long = '  ${List.generate(400, (i) => 'line $i of a long selection').join('\n')}\nONLY if the tests pass  ';
      await _pumpApp(t, node, home: SingleChildScrollView(child: MessageBubble(Message(id: 'MX', role: 'user', content: [ContentPart(type: 'text', text: long)]), const Agent(id: 'pv', name: 'Taco', kind: 'purrvisor'))));
      expect(find.byKey(const ValueKey('queue-selection')), findsNothing);
      _selectAll(t, find.byType(MessageBubble));
      await t.pumpAndSettle();
      await t.ensureVisible(find.byKey(const ValueKey('queue-selection')));
      await t.tap(find.byKey(const ValueKey('queue-selection')));
      await t.pumpAndSettle();
      expect(find.descendant(of: find.byType(AlertDialog), matching: find.text('Queue this selection')), findsOneWidget);
      final field = t.widget<TextField>(find.byKey(const ValueKey('queue-text')));
      expect(field.controller!.text, long, reason: 'no trimming, no rewriting');
      // editable: append a line
      await t.enterText(find.byKey(const ValueKey('queue-text')), '$long\nAlso run the linter');
      await t.pump();
      await t.tap(find.byKey(const ValueKey('queue-submit')));
      await t.pumpAndSettle();
      final p = node.posted.single;
      expect(p['text'], '$long\nAlso run the linter');
      final ref = p['source_ref'] as Map;
      expect([ref['kind'], ref['id'], ref['agent_id']], ['message', 'MX', 'pv']);
      expect((ref['quote'] as String).runes.length, maxQuoteChars);
      expect(ref['quote_truncated'], true);
      expect(long.startsWith(ref['quote'] as String), isTrue);
    });

    testWidgets('an untouched selection is sent exactly as selected', (t) async {
      final node = FakeNode();
      const sel = '  precise words\nsecond line  ';
      await _pumpApp(t, node, home: MessageBubble(Message(id: 'M2', role: 'user', content: [ContentPart(type: 'text', text: sel)]), const Agent(id: 'pv', name: 'Taco', kind: 'purrvisor')));
      _selectAll(t, find.byType(MessageBubble));
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('queue-selection')));
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('queue-submit')));
      await t.pumpAndSettle();
      expect(node.posted.single['text'], sel);
      expect(node.posted.single['source_ref'], {'kind': 'message', 'id': 'M2', 'agent_id': 'pv', 'quote': sel});
    });

    testWidgets('the selection context menu offers Queue this selection too', (t) async {
      final node = FakeNode();
      const sel = 'menu path text';
      await _pumpApp(t, node, home: MessageBubble(Message(id: 'M4', role: 'user', content: [ContentPart(type: 'text', text: sel)]), const Agent(id: 'pv', name: 'Taco', kind: 'purrvisor')));
      t.state<SelectableRegionState>(find.byType(SelectableRegion).first).selectAll(SelectionChangedCause.toolbar);
      await t.pumpAndSettle();
      // the toolbar's own button, not the chip below the text
      await t.tap(find.descendant(of: find.byType(TextSelectionToolbar), matching: find.text('Queue this selection')));
      await t.pumpAndSettle();
      expect(t.widget<TextField>(find.byKey(const ValueKey('queue-text'))).controller!.text, sel);
      await t.tap(find.byKey(const ValueKey('queue-submit')));
      await t.pumpAndSettle();
      expect(node.posted.single['source_ref'], {'kind': 'message', 'id': 'M4', 'agent_id': 'pv', 'quote': sel});
    });

    testWidgets('the whole-message Queue this icon keeps the old ref plus the chat id, and offers no selection', (t) async {
      final node = FakeNode();
      await _pumpApp(t, node, home: MessageBubble(Message(id: 'M3', role: 'assistant', content: [ContentPart(type: 'text', text: 'Hello **there**')]), const Agent(id: 'pv', name: 'Taco', kind: 'purrvisor')));
      await t.tap(find.byTooltip('Queue this'));
      await t.pumpAndSettle();
      expect(find.byKey(const ValueKey('queue-selection')), findsNothing);
      expect(find.byType(AlertDialog), findsOneWidget);
      await t.tap(find.byKey(const ValueKey('queue-submit')));
      await t.pumpAndSettle();
      expect(node.posted.single['source_ref'], {'kind': 'message', 'id': 'M3', 'agent_id': 'pv'});
    });

    testWidgets('a selection in a Hairball is queued with its kind and id', (t) async {
      final node = FakeNode();
      await _pumpApp(t, node, home: SingleChildScrollView(child: FeedCard(FeedItem.fromJson(_feed('H1', kind: 'question', title: 'Which one?', body: 'Pick a or b')), showAgent: true)));
      _selectAll(t, find.byType(FeedCard));
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('queue-selection')));
      await t.pumpAndSettle();
      expect(t.widget<TextField>(find.byKey(const ValueKey('queue-text'))).controller!.text, contains('Pick a or b'));
      await t.tap(find.byKey(const ValueKey('queue-submit')));
      await t.pumpAndSettle();
      final h = node.posted.single['source_ref'] as Map;
      expect([h['kind'], h['id']], ['hairball', 'H1']);
      expect(h['quote'], contains('Pick a or b'));
    });

    testWidgets('a selection in a Purr is queued with its kind and id', (t) async {
      final node = FakeNode()..purrs = [_feed('P7', kind: 'purr', title: 'Shipped', body: 'Details of the purr')];
      await _pumpApp(t, node, home: const FeedPage(purrs: true));
      _selectAll(t, find.byType(FeedPage));
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('queue-selection')));
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('queue-submit')));
      await t.pumpAndSettle();
      final p = node.posted.single['source_ref'] as Map;
      expect([p['kind'], p['id']], ['purr', 'P7']);
      expect(p['quote'], contains('Details of the purr'));
    });
  });

  group('open the source', () {
    Future<void> openFrom(WidgetTester t, String itemId) async {
      await t.tap(_src(itemId));
      await t.pumpAndSettle();
    }

    testWidgets('a selection ref scrolls to and highlights an old message that needed older pages; nothing is sent', (t) async {
      final node = FakeNode()
        ..textOf = ((i) => i == 30 ? 'the sentence we queued from' : 'row $i')
        ..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'm30', 'agent_id': 'pv', 'quote': 'the sentence we queued'})], 'finished': <J>[]};
      final c = await _pumpApp(t, node);
      final before = node.requests.length;
      expect(find.text('Work · 1'), findsNothing);
      await openFrom(t, 'w1');
      expect(c.read(selectionProvider).view, AppView.agent);
      expect(c.read(agentTabProvider)['pv'], AgentTab.chat);
      expect(find.byKey(const ValueKey('source-focus')), findsOneWidget, reason: 'the highlighted message with its banner');
      expect(find.textContaining('the sentence we queued', findRichText: true), findsWidgets);
      expect(find.textContaining('row 449', findRichText: true), findsNothing, reason: 'scrolled away from the newest');
      // only reads: no PATCH, POST, PUT or DELETE of any kind, and the item is untouched
      expect(node.mutations, isEmpty);
      expect(node.requests.skip(before).every((r) => r.method == 'GET'), isTrue);
      expect(c.read(workQueueProvider('pv')).value!.items.single.state, 'queued');
      // dismissing the highlight
      await t.tap(find.byTooltip('Clear highlight'));
      await t.pumpAndSettle();
      expect(find.byKey(const ValueKey('source-focus')), findsNothing);
    });

    testWidgets('an old message ref without agent_id opens in the item\'s own Purrvisor', (t) async {
      final node = FakeNode()..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'm440'})], 'finished': <J>[]};
      final c = await _pumpApp(t, node);
      await openFrom(t, 'w1');
      expect(c.read(agentTabProvider)['pv'], AgentTab.chat);
      expect(find.byKey(const ValueKey('source-focus')), findsOneWidget);
      expect(find.text('Source of a work item'), findsOneWidget, reason: 'an old ref has no quote');
      expect(node.mutations, isEmpty);
    });

    testWidgets('cross-agent: a kitten\'s message queued into Taco, moved to Mochi, still opens the kitten\'s chat and reads only its pages', (t) async {
      final node = FakeNode()
        ..totals['kk'] = 5000
        ..totals['pv'] = 300
        ..totals['pv2'] = 300
        ..textOf = ((i) => 'row $i');
      // (1) queue from the kitten's message into a Purrvisor's queue
      await _pumpApp(t, node, home: MessageBubble(Message(id: 'kk-m4300', seq: 4300, role: 'assistant', content: [ContentPart(type: 'text', text: 'kitten says hi')]), const Agent(id: 'kk', name: 'Kit')));
      await t.tap(find.byTooltip('Queue this'));
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('queue-submit')));
      await t.pumpAndSettle();
      final post = node.requests.firstWhere((r) => r.method == 'POST');
      expect(post.path, '/agents/pv/work');
      final ref = (post.body as Map)['source_ref'] as Map<String, dynamic>;
      expect(ref, {'kind': 'message', 'id': 'kk-m4300', 'agent_id': 'kk', 'seq': 4300});

      // (2) the item sits in Taco's queue, then is transferred to Mochi (the node keeps source_ref); a fresh app opens Mochi's Work tab
      final node2 = FakeNode()
        ..totals.addAll({'kk': 5000, 'pv': 300, 'pv2': 300})
        ..queues['pv2'] = {'agent_id': 'pv2', 'paused': false, 'items': [{..._item('w1', 'queued', source: ref), 'agent_id': 'pv2'}], 'finished': <J>[]};
      final c = await _pumpApp(t, node2);
      c.read(selectionProvider.notifier).go(AppView.agent, id: 'pv2');
      c.read(agentTabProvider.notifier).set('pv2', AgentTab.work);
      await t.pumpAndSettle();
      final mark = node2.requests.length;
      await openFrom(t, 'w1');
      expect(c.read(selectionProvider).id, 'kk', reason: 'the original cat, not the queue owner');
      expect(c.read(agentTabProvider)['kk'], AgentTab.chat);
      expect(find.byKey(const ValueKey('source-focus')), findsOneWidget);
      expect(find.textContaining('row 4300', findRichText: true), findsWidgets);
      // (3) only the kitten's transcript was read, and only as far as needed: newest page + 3 older (4801, 4601, 4401, 4201..4400)
      expect(node2.getsOf('kk', since: mark).length, 4);
      expect(node2.getsOf('pv', since: mark), isEmpty);
      expect(node2.getsOf('pv2', since: mark), isEmpty);
      expect(node2.mutations, isEmpty);
    });

    testWidgets('a focus belongs to its cat: opening another cat\'s chat afterwards shows no toast and does not scroll', (t) async {
      final node = FakeNode()
        ..totals['kk'] = 500
        ..totals['pv'] = 450
        ..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'kk-m100', 'agent_id': 'kk'})], 'finished': <J>[]};
      final c = await _pumpApp(t, node);
      await openFrom(t, 'w1');
      expect(c.read(selectionProvider).id, 'kk');
      expect(c.read(sourceFocusProvider)?.agentId, 'kk');
      // now open the Purrvisor's own chat (a different cat): the kitten's focus is none of its business
      c.read(selectionProvider.notifier).go(AppView.agent, id: 'pv');
      c.read(agentTabProvider.notifier).set('pv', AgentTab.chat);
      await t.pumpAndSettle();
      expect(find.byKey(const ValueKey('source-reveal-note')), findsNothing);
      expect(find.textContaining('row 450', findRichText: true), findsWidgets, reason: 'still at the newest message, not scrolled');
      expect(t.takeException(), isNull);
      expect(node.mutations, isEmpty);
    });

    testWidgets('with a seq the read stops once past it: a deleted message costs two pages, not all of them', (t) async {
      final node = FakeNode()
        ..totals['kk'] = 5000
        ..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'kk-gone', 'agent_id': 'kk', 'seq': 4650})], 'finished': <J>[]};
      final c = await _pumpApp(t, node);
      await openFrom(t, 'w1');
      expect(find.text('That message is no longer in the conversation.'), findsOneWidget);
      expect(node.getsOf('kk').length, 2);
      expect(c.read(selectionProvider).id, 'pv');
      expect(node.mutations, isEmpty);
    });

    testWidgets('without a seq the read is capped at 16 pages and then says it was not found, never that it is gone', (t) async {
      final node = FakeNode()
        ..totals['kk'] = 20000
        ..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'kk-gone', 'agent_id': 'kk'})], 'finished': <J>[]};
      await _pumpApp(t, node);
      final mark = node.requests.length;
      await openFrom(t, 'w1');
      expect(find.text(sourceNotFoundHistoryText), findsOneWidget);
      expect(find.text('That message is no longer in the conversation.'), findsNothing);
      expect(node.getsOf('kk', since: mark).length, 1 + maxSourcePages);
      expect(node.getsOf('pv', since: mark), isEmpty);
    });

    testWidgets('a page that fails to load stops at once and never claims the message was deleted', (t) async {
      final node = FakeNode()
        ..totals['kk'] = 5000
        ..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'kk-m10', 'agent_id': 'kk'})], 'finished': <J>[]};
      final c = await _pumpApp(t, node);
      await openFrom(t, 'w1'); // loads the newest page fine ...
      node.failOlderPages = true;
      final mark = node.requests.length;
      await openFrom(t, 'w1'); // ... but the older ones fail
      expect(find.text(sourceLoadFailedText), findsOneWidget);
      expect(find.text('That message is no longer in the conversation.'), findsNothing);
      expect(node.getsOf('kk', since: mark).length, lessThanOrEqualTo(2), reason: 'no retry loop on a failing page');
      expect(c.read(selectionProvider).id, 'pv');
      expect(c.read(sourceFocusProvider), isNull);
      expect(node.mutations, isEmpty);
    });

    testWidgets('the start of the transcript proves a message absent', (t) async {
      final node = FakeNode()
        ..totals['kk'] = 30
        ..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'kk-nope', 'agent_id': 'kk'})], 'finished': <J>[]};
      await _pumpApp(t, node);
      await openFrom(t, 'w1');
      expect(find.text('That message is no longer in the conversation.'), findsOneWidget);
      expect(node.mutations, isEmpty);
    });

    testWidgets('a loaded message the chat hides says why instead of staying silent', (t) async {
      final node = FakeNode()
        ..total = 60
        ..fromOther.add(30)
        ..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'm30', 'agent_id': 'pv'})], 'finished': <J>[]};
      final c = await _pumpApp(t, node);
      await c.read(hideCatMessagesProvider.notifier).set(true);
      await t.pumpAndSettle();
      await openFrom(t, 'w1');
      expect(find.byKey(const ValueKey('source-reveal-note')), findsOneWidget);
      expect(find.text(sourceHiddenText), findsOneWidget);
      expect(t.takeException(), isNull);
      expect(node.mutations, isEmpty);
    });

    testWidgets('editing a queued selection saves the text exactly: indentation and the trailing newline stay', (t) async {
      const code = '    if (x) {\n        go();\n    }\n';
      final node = FakeNode()..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', text: code)], 'finished': <J>[]};
      await _pumpApp(t, node);
      await t.tap(find.byTooltip('Edit'));
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('edit-save')));
      await t.pumpAndSettle();
      final patch = node.requests.where((r) => r.method == 'PATCH').single;
      expect((patch.body as Map)['text'], code);
    });

    testWidgets('a missing message says so calmly, stays put and changes nothing', (t) async {
      final node = FakeNode()
        ..total = 20
        ..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'gone-forever', 'agent_id': 'pv'})], 'finished': <J>[]};
      final c = await _pumpApp(t, node);
      await openFrom(t, 'w1');
      expect(find.text('That message is no longer in the conversation.'), findsOneWidget);
      expect(c.read(agentTabProvider)['pv'], AgentTab.work);
      expect(c.read(sourceFocusProvider), isNull);
      expect(t.takeException(), isNull);
      expect(node.mutations, isEmpty);
    });

    testWidgets('a message of a deleted cat is a missing source, not an error', (t) async {
      final node = FakeNode()..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'm1', 'agent_id': 'deleted-cat'})], 'finished': <J>[]};
      // the item's own Purrvisor is the fallback and does not have it either (id of another cat's message)
      node.total = 0;
      await _pumpApp(t, node);
      await openFrom(t, 'w1');
      expect(find.text('That message is no longer in the conversation.'), findsOneWidget);
      expect(node.mutations, isEmpty);
    });

    testWidgets('a Purr opens the Purrs page, highlighted, and a gone Purr or Hairball is explained', (t) async {
      final node = FakeNode()
        ..purrs = [for (var i = 0; i < 30; i++) _feed('P$i', kind: 'purr', title: 'Purr title $i', body: 'Purr body $i')]
        ..hairballs = [_feed('H1', kind: 'question', title: 'Open hairball')]
        ..queue = {
          'agent_id': 'pv',
          'paused': false,
          'items': [
            _item('wp', 'queued', source: {'kind': 'purr', 'id': 'P25', 'quote': 'Purr body 25'}),
            _item('wpx', 'queued', source: {'kind': 'purr', 'id': 'P-gone'}),
            _item('whx', 'queued', source: {'kind': 'hairball', 'id': 'H-gone'}),
            _item('wh', 'queued', source: {'kind': 'hairball', 'id': 'H1'}),
          ],
          'finished': <J>[],
        };
      final c = await _pumpApp(t, node);
      await openFrom(t, 'wpx');
      expect(find.text('That Purr is no longer listed.'), findsOneWidget);
      expect(c.read(selectionProvider).view, AppView.agent);
      await openFrom(t, 'whx');
      expect(find.text('That Hairball was answered or dismissed, so it is no longer listed.'), findsOneWidget);
      expect(c.read(selectionProvider).view, AppView.agent);

      await openFrom(t, 'wp');
      expect(c.read(selectionProvider).view, AppView.purrs);
      expect(c.read(selectionProvider).feedId, 'P25');
      expect(find.text('Purr title 25'), findsOneWidget, reason: 'scrolled to the Purr');
      expect(find.textContaining('Source of a work item: “Purr body 25”'), findsOneWidget);
      expect(node.mutations, isEmpty);

      c.read(selectionProvider.notifier).go(AppView.agent, id: 'pv');
      await t.pumpAndSettle();
      await openFrom(t, 'wh');
      expect(c.read(selectionProvider).view, AppView.hairballs);
      expect(find.text('Open hairball'), findsOneWidget);
      expect(find.byKey(const ValueKey('source-focus')), findsOneWidget);
      expect(node.mutations, isEmpty);
    });

    testWidgets('an unreadable ref is a plain label and an unknown kind opens nothing', (t) async {
      final node = FakeNode()
        ..queue = {
          'agent_id': 'pv',
          'paused': false,
          'items': [
            _item('wa', 'queued', source: {'kind': 'email', 'id': 'x'}),
            _item('wb', 'queued', source: {'kind': 'message'}),
            _item('wc', 'queued', source: {'weird': true}),
          ],
          'finished': <J>[],
        };
      await _pumpApp(t, node);
      expect(_src('wa'), findsNothing);
      expect(_src('wb'), findsNothing);
      expect(find.text('from email'), findsOneWidget);
      expect(find.text('from message'), findsOneWidget);
      expect(t.takeException(), isNull);
    });

    testWidgets('a finished item opens its source from the receipt dialog, which closes first', (t) async {
      final node = FakeNode()
        ..purrs = [_feed('P1', kind: 'purr', title: 'Old purr')]
        ..queue = {'agent_id': 'pv', 'paused': false, 'items': <J>[], 'finished': [_item('wd', 'done', source: {'kind': 'purr', 'id': 'P1'})]};
      final c = await _pumpApp(t, node);
      await t.tap(find.byTooltip('Receipt'));
      await t.pumpAndSettle();
      expect(find.text('Source'), findsOneWidget);
      await t.tap(find.descendant(of: find.byType(AlertDialog), matching: _src('wd')));
      await t.pumpAndSettle();
      expect(find.byType(AlertDialog), findsNothing);
      expect(c.read(selectionProvider).view, AppView.purrs);
      expect(node.mutations, isEmpty);
    });

    testWidgets('narrow layout: the same navigation works at phone width', (t) async {
      final node = FakeNode()
        ..textOf = ((i) => i == 100 ? 'narrow target sentence' : 'row $i')
        ..queue = {'agent_id': 'pv', 'paused': false, 'items': [_item('w1', 'queued', source: {'kind': 'message', 'id': 'm100', 'agent_id': 'pv', 'quote': 'narrow target'})], 'finished': <J>[]};
      final c = await _pumpApp(t, node, size: const Size(380, 760));
      expect(_src('w1'), findsOneWidget);
      await openFrom(t, 'w1');
      expect(find.textContaining('narrow target sentence', findRichText: true), findsWidgets);
      expect(find.byKey(const ValueKey('source-focus')), findsOneWidget);
      expect(find.textContaining('row 449', findRichText: true), findsNothing);
      expect(c.read(agentTabProvider)['pv'], AgentTab.chat);
      expect(node.mutations, isEmpty);
    });
  });
}
