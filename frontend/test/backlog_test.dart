import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/backlog_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/backlog/backlog_tab.dart';

typedef J = Map<String, dynamic>;

J item(String id, String text, {int priority = 0, String status = 'open', bool blocked = false, List<String> blockedBy = const [], String claimedBy = '', String assignee = '', List<String> labels = const [], int createdAt = 1}) => {
      'id': id,
      'project_id': 'p1',
      'text': text,
      'intent': 'do',
      'assignee_agent_id': assignee,
      'priority': priority,
      'labels': labels,
      'status': status,
      'claimed_by': claimedBy,
      'created_by': 'user',
      'created_at': createdAt,
      'depends_on': blockedBy,
      'blocked': blocked,
      'blocked_by': blockedBy,
    };

/// A fake node behind the real [ApiClient]; records every request.
class FakeNode implements HttpClientAdapter {
  final requests = <({String method, String path, Object? body})>[];
  List<J> items = [];
  ({int status, String message})? claimError;
  /// when set, a claim waits for it (the row can be disposed meanwhile)
  Completer<void>? claimGate;
  List<String> get mutations => [for (final r in requests) if (r.method != 'GET') '${r.method} ${r.path}'];

  @override
  void close({bool force = false}) {}

  ResponseBody _json(Object d, [int status = 200]) => ResponseBody.fromString(jsonEncode(d), status, headers: {'content-type': ['application/json']});

  @override
  Future<ResponseBody> fetch(RequestOptions o, Stream<Uint8List>? body, Future<void>? cancel) async {
    requests.add((method: o.method, path: o.path, body: o.data));
    if (o.method == 'GET' && o.path == '/projects/p1/backlog') return _json({'project_id': 'p1', 'items': items});
    if (o.method == 'POST' && o.path == '/projects/p1/backlog') {
      final b = o.data as Map;
      final n = item('new${items.length}', b['text'] as String, priority: (b['priority'] as int?) ?? 0, createdAt: 100 + items.length);
      items = [...items, n];
      return _json(n, 201);
    }
    if (o.method == 'POST' && o.path.endsWith('/claim')) {
      await claimGate?.future;
      final e = claimError;
      if (e != null) return _json({'error': {'code': 'x', 'message': e.message}}, e.status);
      return _json({'item': item('a', 'x', status: 'claimed', claimedBy: 'pv'), 'work_item': {'id': 'w1'}});
    }
    if (o.method == 'GET' && o.path == '/agents/pv/backlog/next') return _json({'item': null, 'reason': 'queue is paused'});
    return _json(<String, dynamic>{});
  }
}

const _pvs = [Agent(id: 'pv', name: 'Taco', kind: 'purrvisor', projectIds: ['p1']), Agent(id: 'pv2', name: 'Mochi', kind: 'purrvisor', projectIds: ['p1'])];

Future<ProviderContainer> pumpTab(WidgetTester t, FakeNode node, {Size size = const Size(1000, 900)}) async {
  t.view.physicalSize = size;
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  late ProviderContainer pc;
  await t.pumpWidget(ProviderScope(
    overrides: [apiProvider.overrideWithValue(ApiClient('http://x', 't', dio: Dio()..httpClientAdapter = node)), agentsProvider.overrideWith((_) => _pvs)],
    child: MaterialApp(home: Scaffold(body: Consumer(builder: (c, ref, _) {
      pc = ProviderScope.containerOf(c);
      return const BacklogTab('p1');
    }))),
  ));
  await t.pumpAndSettle();
  return pc;
}

void main() {
  test('BacklogItem and Backlog JSON round-trip', () {
    final j = item('a', 'Write docs', priority: 3, blocked: true, blockedBy: ['b'], labels: ['docs', 'ui'], assignee: 'pv');
    final i = BacklogItem.fromJson(j);
    expect(i.blockedBy, ['b']);
    expect(i.blocked, isTrue);
    expect(i.labels, ['docs', 'ui']);
    expect(i.anyone, isFalse);
    expect(BacklogItem.fromJson(i.toJson()).toJson(), i.toJson());
    final b = Backlog.fromJson({'project_id': 'p1', 'items': [j]});
    expect(Backlog.fromJson(b.toJson()).items.single.text, 'Write docs');
    final c = BacklogClaim.fromJson({'item': item('a', 'x', status: 'claimed'), 'work_item': {'id': 'w9'}});
    expect(c.workItemId, 'w9');
    expect(BacklogNext.fromJson({'item': null, 'reason': 'paused'}).item, isNull);
    expect(BacklogNext.fromJson({'item': j, 'reason': ''}).item!.id, 'a');
  });

  test('typed client: paths, bodies and answers', () async {
    final node = FakeNode()..items = [item('a', 'A')];
    final api = ApiClient('http://x', 't', dio: Dio()..httpClientAdapter = node);
    expect((await api.backlog('p1')).items.single.id, 'a');
    await api.createBacklogItem('p1', text: ' keep spaces ', intent: 'investigate', assigneeAgentId: 'pv', priority: 2, labels: ['x']);
    await api.patchBacklogItem('a', {'priority': 5});
    await api.addBacklogDep('a', 'b');
    await api.removeBacklogDep('a', 'b');
    expect((await api.claimBacklogItem('a', 'pv')).workItemId, 'w1');
    expect((await api.backlogNext('pv')).reason, 'queue is paused');
    await api.deleteBacklogItem('a');
    expect(node.mutations, ['POST /projects/p1/backlog', 'PATCH /backlog/a', 'POST /backlog/a/deps', 'DELETE /backlog/a/deps/b', 'POST /backlog/a/claim', 'DELETE /backlog/a']);
    expect(node.requests[1].body, {'text': ' keep spaces ', 'intent': 'investigate', 'assignee_agent_id': 'pv', 'priority': 2, 'labels': ['x']});
    expect(node.requests.firstWhere((r) => r.path == '/backlog/a/deps').body, {'depends_on': 'b'});
    expect(node.requests.firstWhere((r) => r.path == '/backlog/a/claim').body, {'agent_id': 'pv'});
  });

  test('claim errors in plain language', () {
    final it = BacklogItem.fromJson(item('a', 'A', assignee: 'pv2'));
    String t(int status, String m) => claimErrorText(ApiException(m, status: status), claimer: 'Taco', item: it, nameOf: (_) => 'Mochi');
    expect(t(409, 'claimed by Mochi'), contains('just claimed by Mochi'));
    expect(t(409, 'blocked by [b]'), contains('blocked by unfinished items'));
    expect(t(409, 'queue is paused'), contains("Taco's work queue is paused or held"));
    expect(t(409, 'Taco is not available for Anyone items'), contains('busy right now'));
    expect(t(403, 'item is addressed to another agent'), contains('addressed to Mochi'));
    expect(t(403, 'no access to project'), contains('no access'));
  });

  testWidgets('capture: Enter adds the text exactly as typed, the field clears', (t) async {
    final node = FakeNode();
    await pumpTab(t, node);
    expect(find.textContaining('The backlog is empty'), findsOneWidget);
    await t.enterText(find.byKey(const ValueKey('backlog-capture')), '  Fix the thing  ');
    await t.testTextInput.receiveAction(TextInputAction.done);
    await t.pumpAndSettle();
    expect(node.mutations, ['POST /projects/p1/backlog']);
    expect(node.requests.firstWhere((r) => r.method == 'POST').body, {'text': '  Fix the thing  ', 'intent': 'do', 'priority': 0});
    expect(t.widget<TextField>(find.byKey(const ValueKey('backlog-capture'))).controller!.text, isEmpty);
    expect(find.text('  Fix the thing  '), findsOneWidget);
    // a blank line sends nothing
    await t.enterText(find.byKey(const ValueKey('backlog-capture')), '   ');
    await t.testTextInput.receiveAction(TextInputAction.done);
    await t.pumpAndSettle();
    expect(node.mutations.length, 1);
  });

  testWidgets('list is ordered by priority and nothing claims by itself', (t) async {
    final node = FakeNode()..items = [item('lo', 'Low one', priority: 0, createdAt: 1), item('hi', 'High one', priority: 5, createdAt: 3), item('mid', 'Mid one', priority: 2, createdAt: 2, labels: ['ui'])];
    await pumpTab(t, node);
    final ys = [for (final s in ['High one', 'Mid one', 'Low one']) t.getTopLeft(find.text(s)).dy];
    expect(ys[0], lessThan(ys[1]));
    expect(ys[1], lessThan(ys[2]));
    expect(find.text('ui'), findsOneWidget);
    expect(find.text('Priority 5'), findsOneWidget);
    expect(find.textContaining('3 ready'), findsOneWidget);
    expect(node.mutations, isEmpty); // navigation and rendering never send
  });

  testWidgets('blocked badge names the blocking items', (t) async {
    final node = FakeNode()..items = [item('b', 'Build the base'), item('c', 'Then the roof', blocked: true, blockedBy: ['b'])];
    await pumpTab(t, node);
    expect(find.byKey(const ValueKey('blocked-badge')), findsOneWidget);
    expect(find.text('Blocked by “Build the base”'), findsOneWidget);
    expect(find.textContaining('1 ready'), findsOneWidget);
  });

  testWidgets('claim: explicit choice of a Purrvisor, and conflicts are shown in plain words', (t) async {
    final node = FakeNode()..items = [item('a', 'Take me')];
    await pumpTab(t, node);
    Future<void> claim(String who) async {
      await t.tap(find.byKey(const ValueKey('claim-menu')));
      await t.pumpAndSettle();
      await t.tap(find.text('Claim for $who'));
      await t.pumpAndSettle();
    }

    node.claimError = (status: 409, message: 'claimed by Mochi');
    await claim('Taco');
    expect(find.textContaining('Too late: this item was just claimed by Mochi'), findsOneWidget);
    node.claimError = (status: 409, message: 'queue is paused');
    await claim('Taco');
    expect(find.textContaining("Taco's work queue is paused or held"), findsOneWidget);
    node.claimError = (status: 409, message: 'Taco is not available for Anyone items');
    await claim('Taco');
    expect(find.textContaining('busy right now'), findsOneWidget);
    node.claimError = (status: 409, message: 'blocked by b');
    await claim('Mochi');
    expect(find.textContaining('blocked by unfinished items'), findsOneWidget);
    node.claimError = (status: 403, message: 'addressed to someone else');
    await claim('Mochi');
    expect(find.textContaining('may not claim this item'), findsOneWidget);
    expect(node.mutations.where((m) => m.endsWith('/claim')).length, 5);
    expect(node.requests.where((r) => r.path.endsWith('/claim')).map((r) => (r.body as Map)['agent_id']), ['pv', 'pv', 'pv', 'pv2', 'pv2']);
    // success
    node.claimError = null;
    await claim('Taco');
    expect(find.textContaining('Claimed by Taco'), findsOneWidget);
  });

  testWidgets('a claimed item links to its claimer\'s Work item', (t) async {
    final node = FakeNode()..items = [item('a', 'Taken', status: 'claimed', claimedBy: 'pv')];
    final pc = await pumpTab(t, node);
    expect(find.text('Claimed by Taco'), findsOneWidget);
    expect(find.byKey(const ValueKey('claim-menu')), findsNothing);
    await t.tap(find.byKey(const ValueKey('open-work')));
    await t.pump();
    expect(pc.read(selectionProvider).view, AppView.agent);
    expect(pc.read(selectionProvider).id, 'pv');
    expect(pc.read(agentTabProvider)['pv'], AgentTab.work);
  });

  testWidgets('a backlog.updated event refreshes the list', (t) async {
    final node = FakeNode()..items = [item('a', 'First')];
    final pc = await pumpTab(t, node);
    expect(find.text('First'), findsOneWidget);
    pc.read(backlogProvider('p1').notifier).applyEvent({'project_id': 'p1', 'items': [item('a', 'First', status: 'claimed', claimedBy: 'pv2'), item('n', 'Brand new', priority: 9)]});
    await t.pumpAndSettle();
    expect(find.text('Brand new'), findsOneWidget);
    expect(find.text('Claimed by Mochi'), findsOneWidget);
    expect(node.mutations, isEmpty);
  });

  testWidgets('narrow layout: no overflow with options open and long content', (t) async {
    final node = FakeNode()
      ..items = [
        item('b', 'A very long dependency title ' * 6),
        item('c', 'Another very long item text ' * 8, blocked: true, blockedBy: ['b'], labels: ['a-very-long-label-name', 'another-long-label'], assignee: 'pv', priority: 12),
        item('d', 'Claimed one', status: 'claimed', claimedBy: 'pv2'),
      ];
    await pumpTab(t, node, size: const Size(320, 700));
    await t.tap(find.byIcon(Icons.tune));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('backlog-labels')), findsOneWidget);
    expect(t.takeException(), isNull);
  });

  testWidgets('a claimed item takes no new dependency; an open one does', (t) async {
    final node = FakeNode()..items = [item('a', 'Taken', status: 'claimed', claimedBy: 'pv'), item('b', 'Open one')];
    await pumpTab(t, node);
    await t.tap(find.byTooltip('Edit').last); // Open comes first, Claimed last
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('dep-picker')), findsNothing);
    await t.tap(find.text('Cancel'));
    await t.pumpAndSettle();
    await t.tap(find.byTooltip('Edit').first);
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('dep-picker')), findsOneWidget);
  });

  testWidgets('a row disposed while its claim is in flight: no exception, the refusal is still told', (t) async {
    final node = FakeNode()
      ..items = [item('a', 'Take me')]
      ..claimGate = Completer<void>()
      ..claimError = (status: 409, message: 'claimed by Mochi');
    final pc = await pumpTab(t, node);
    await t.tap(find.byKey(const ValueKey('claim-menu')));
    await t.pumpAndSettle();
    await t.tap(find.text('Claim for Taco'));
    await t.pump();
    // the event that someone else took it removes the row before the node answers
    pc.read(backlogProvider('p1').notifier).applyEvent({'project_id': 'p1', 'items': [item('a', 'Take me', status: 'claimed', claimedBy: 'pv2')]});
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('claim-menu')), findsNothing);
    node.claimGate!.complete();
    await t.pumpAndSettle();
    expect(t.takeException(), isNull);
    expect(find.textContaining('Too late: this item was just claimed by Mochi'), findsOneWidget);
  });

  testWidgets('Claim is disabled on a blocked item and says why; a named item is claimed only by its addressee', (t) async {
    final node = FakeNode()
      ..items = [
        item('b', 'Base', createdAt: 1),
        item('c', 'Roof', blocked: true, blockedBy: ['b'], createdAt: 2),
        item('n', 'For Mochi', assignee: 'pv2', createdAt: 3),
      ];
    await pumpTab(t, node);
    final menus = find.byKey(const ValueKey('claim-menu'));
    expect(t.widget<PopupMenuButton<Agent>>(menus.at(1)).enabled, isFalse);
    expect(t.widget<PopupMenuButton<Agent>>(menus.at(1)).tooltip, 'Blocked by “Base”');
    await t.tap(menus.at(0)); // Anyone: both Purrvisors
    await t.pumpAndSettle();
    expect(find.text('Claim for Taco'), findsOneWidget);
    expect(find.text('Claim for Mochi'), findsOneWidget);
    await t.tapAt(const Offset(5, 5));
    await t.pumpAndSettle();
    await t.tap(menus.at(2)); // named for Mochi
    await t.pumpAndSettle();
    expect(find.text('Claim for Mochi'), findsOneWidget);
    expect(find.text('Claim for Taco'), findsNothing);
    expect(node.mutations, isEmpty);
  });
}
