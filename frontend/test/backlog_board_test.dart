import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:flutter/services.dart';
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

J item(String id, String text, {String intent = 'do', String status = 'open', String assignee = '', int rank = 0, int priority = 0, int createdAt = 1, String claimedBy = '', bool blocked = false, int doneAt = 0}) => {
      'id': id,
      'project_id': 'p1',
      'text': text,
      'intent': intent,
      'assignee_agent_id': assignee,
      'priority': priority,
      'rank': rank,
      'labels': <String>[],
      'status': status,
      'claimed_by': claimedBy,
      'created_by': 'user',
      'created_at': createdAt,
      'done_at': doneAt,
      'depends_on': <String>[],
      'blocked': blocked,
      'blocked_by': blocked ? ['x'] : <String>[],
    };

class Node implements HttpClientAdapter {
  final requests = <({String method, String path, Object? body})>[];
  List<J> items = [];
  List<({String method, String path, Object? body})> get mutations => [for (final r in requests) if (r.method != 'GET') r];
  @override
  void close({bool force = false}) {}
  ResponseBody _json(Object d, [int s = 200]) => ResponseBody.fromString(jsonEncode(d), s, headers: {'content-type': ['application/json']});
  @override
  Future<ResponseBody> fetch(RequestOptions o, Stream<Uint8List>? body, Future<void>? cancel) async {
    requests.add((method: o.method, path: o.path, body: o.data));
    if (o.method == 'GET' && o.path == '/projects/p1/backlog') return _json({'project_id': 'p1', 'items': items});
    if (o.method == 'POST' && o.path.endsWith('/claim')) return _json({'item': item('x', 'x', status: 'claimed'), 'work_item': {'id': 'w1'}});
    if (o.method == 'POST' && o.path.endsWith('/move')) return _json(item('x', 'x'));
    if (o.method == 'PATCH') return _json(item('x', 'x'));
    return _json(<String, dynamic>{});
  }
}

const _pvs = [Agent(id: 'pv', name: 'Taco', kind: 'purrvisor', projectIds: ['p1']), Agent(id: 'pv2', name: 'Mochi', kind: 'purrvisor', projectIds: ['p1'])];

Future<void> pumpBoard(WidgetTester t, Node node, {Size size = const Size(1700, 1200)}) async {
  t.view.physicalSize = size;
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(ProviderScope(
    overrides: [apiProvider.overrideWithValue(ApiClient('http://x', 't', dio: Dio()..httpClientAdapter = node)), agentsProvider.overrideWith((_) => _pvs)],
    child: const MaterialApp(home: Scaffold(body: BacklogTab('p1'))),
  ));
  await t.pumpAndSettle();
}

/// Drags the handle of [id] to [to] (the pointer ends there) and drops.
Future<void> dragTo(WidgetTester t, String id, Offset to) async {
  final g = await t.startGesture(t.getCenter(find.byKey(ValueKey('drag-$id'))));
  await g.moveBy(const Offset(0, 24));
  await t.pump();
  await g.moveTo(to);
  await t.pump();
  await g.up();
  await t.pumpAndSettle();
}

Offset upperOf(WidgetTester t, String id) => t.getTopLeft(find.byKey(ValueKey('backlog-$id'))) + const Offset(40, 6);
Offset lowerOf(WidgetTester t, String id) => t.getBottomLeft(find.byKey(ValueKey('backlog-$id'))) + const Offset(40, -6);
Offset columnOf_(WidgetTester t, String name) => t.getBottomLeft(find.byKey(ValueKey('column-$name'))) + const Offset(40, -12);

void main() {
  test('columns come from intent and status; the order is priority, rank, age', () {
    final b = Backlog.fromJson({
      'project_id': 'p1',
      'items': [
        item('r', 'review', intent: 'review'),
        item('i', 'inv', intent: 'investigate'),
        item('d1', 'do b', rank: 2, createdAt: 1),
        item('d2', 'do a', rank: 1, createdAt: 2),
        item('c', 'claimed', status: 'claimed', claimedBy: 'pv'),
        item('x', 'done', status: 'done'),
        item('n', 'cancelled', status: 'cancelled'),
      ],
    });
    final m = boardColumns(b);
    List<String> ids(BoardColumn c) => [for (final i in m[c]!) i.id];
    expect(ids(BoardColumn.investigate), ['i']);
    expect(ids(BoardColumn.discuss), isEmpty);
    expect(ids(BoardColumn.doIt), ['r', 'd2', 'd1']); // rank first (the review item has rank 0), then age; review sits in Do
    expect(ids(BoardColumn.inProgress), ['c']);
    expect(ids(BoardColumn.done), ['x']);
    expect([for (final c in m.values) ...c].any((i) => i.id == 'n'), isFalse); // cancelled is on no column
    expect(BacklogItem.fromJson(b.items.first.toJson()).rank, b.items.first.rank);
  });

  test('typed client: move sends only what is given', () async {
    final n = Node();
    final api = ApiClient('http://x', 't', dio: Dio()..httpClientAdapter = n);
    await api.moveBacklogItem('a', before: 'b', intent: 'discuss');
    await api.moveBacklogItem('a', after: 'c');
    expect(n.mutations.map((r) => '${r.method} ${r.path}'), ['POST /backlog/a/move', 'POST /backlog/a/move']);
    expect(n.mutations[0].body, {'before': 'b', 'intent': 'discuss'});
    expect(n.mutations[1].body, {'after': 'c'});
  });

  testWidgets('the five columns hold the items; cancelled ones wait under Withdrawn', (t) async {
    final node = Node()
      ..items = [
        item('i', 'Look into it', intent: 'investigate'),
        item('s', 'Talk it over', intent: 'discuss'),
        item('d', 'Build it'),
        item('r', 'Check it', intent: 'review'),
        item('c', 'Running', status: 'claimed', claimedBy: 'pv'),
        item('x', 'Finished', status: 'done'),
        item('n', 'Dropped', status: 'cancelled'),
      ];
    await pumpBoard(t, node);
    for (final c in ['investigate', 'discuss', 'doIt', 'inProgress', 'done']) {
      expect(find.byKey(ValueKey('column-$c')), findsOneWidget);
    }
    bool within(String col, String text) => find.descendant(of: find.byKey(ValueKey('column-$col')), matching: find.text(text)).evaluate().isNotEmpty;
    expect(within('investigate', 'Look into it'), isTrue);
    expect(within('discuss', 'Talk it over'), isTrue);
    expect(within('doIt', 'Build it') && within('doIt', 'Check it'), isTrue);
    expect(within('inProgress', 'Running'), isTrue);
    expect(within('done', 'Finished'), isTrue);
    expect(find.text('Withdrawn · 1'), findsOneWidget);
    expect(find.byKey(const ValueKey('drag-c')), findsOneWidget); // a claimed card can be dragged back (released)
    expect(find.byKey(const ValueKey('drag-x')), findsNothing);
    expect(find.byKey(const ValueKey('drag-i')), findsOneWidget);
    expect(node.mutations, isEmpty);
  });

  testWidgets('drag to another column changes the intent in one request, after the last card there', (t) async {
    final node = Node()..items = [item('d', 'Build it'), item('i', 'Look into it', intent: 'investigate')];
    await pumpBoard(t, node);
    await dragTo(t, 'd', columnOf_(t, 'investigate'));
    expect(node.mutations.length, 1);
    expect(node.mutations.single.path, '/backlog/d/move');
    expect(node.mutations.single.body, {'after': 'i', 'intent': 'investigate'});
    // an empty column: intent only
    await dragTo(t, 'i', columnOf_(t, 'discuss'));
    expect(node.mutations.last.path, '/backlog/i/move');
    expect(node.mutations.last.body, {'intent': 'discuss'});
  });

  testWidgets('drag to reorder: upper half is before, lower half is after; the intent is untouched', (t) async {
    final node = Node()..items = [item('a', 'First', rank: 1), item('b', 'Second', rank: 2), item('c', 'Third', rank: 3)];
    await pumpBoard(t, node);
    await dragTo(t, 'c', upperOf(t, 'a'));
    expect(node.mutations.last.path, '/backlog/c/move');
    expect(node.mutations.last.body, {'before': 'a'});
    await dragTo(t, 'a', lowerOf(t, 'b'));
    expect(node.mutations.last.path, '/backlog/a/move');
    expect(node.mutations.last.body, {'after': 'b'});
  });

  testWidgets('a review item moved inside Do keeps its intent', (t) async {
    final node = Node()..items = [item('a', 'First', rank: 1), item('r', 'Review me', intent: 'review', rank: 2)];
    await pumpBoard(t, node);
    await dragTo(t, 'r', upperOf(t, 'a'));
    expect(node.mutations.single.body, {'before': 'a'});
  });

  testWidgets('drop on In progress claims for the assigned cat; unassigned or blocked is refused with a message', (t) async {
    final node = Node()..items = [item('n', 'Named', assignee: 'pv2'), item('u', 'Unassigned'), item('b', 'Blocked one', assignee: 'pv', blocked: true)];
    await pumpBoard(t, node);
    await dragTo(t, 'u', columnOf_(t, 'inProgress'));
    expect(find.textContaining('Assign a cat first'), findsOneWidget);
    expect(node.mutations, isEmpty);
    await t.pump(const Duration(seconds: 6));
    await dragTo(t, 'b', columnOf_(t, 'inProgress'));
    expect(find.textContaining('Blocked by'), findsWidgets);
    expect(node.mutations, isEmpty);
    await t.pump(const Duration(seconds: 6));
    await dragTo(t, 'n', columnOf_(t, 'inProgress'));
    expect(node.mutations.single.path, '/backlog/n/claim');
    expect(node.mutations.single.body, {'agent_id': 'pv2'});
  });

  testWidgets('Done accepts no drop: it shows the disabled state and nothing is sent', (t) async {
    final node = Node()..items = [item('d', 'Build it'), item('x', 'Finished', status: 'done')];
    await pumpBoard(t, node);
    final g = await t.startGesture(t.getCenter(find.byKey(const ValueKey('drag-d'))));
    await g.moveBy(const Offset(0, 24));
    await t.pump();
    await g.moveTo(columnOf_(t, 'done'));
    await t.pump();
    expect(find.byKey(const ValueKey('column-no-drop')), findsOneWidget);
    await g.up();
    await t.pumpAndSettle();
    expect(node.mutations, isEmpty);
    expect(find.byKey(const ValueKey('column-no-drop')), findsNothing);
  });

  testWidgets('the cat of an open card is a chip; it is changed in the detail form (Anyone clears it)', (t) async {
    final node = Node()..items = [item('a', 'Pick me'), item('n', 'Named', assignee: 'pv')];
    await pumpBoard(t, node);
    expect(find.byKey(const ValueKey('assignee-a')), findsNothing);
    expect(find.descendant(of: find.byKey(const ValueKey('cat-a')), matching: find.text('Anyone')), findsOneWidget);
    expect(find.descendant(of: find.byKey(const ValueKey('cat-n')), matching: find.text('Taco')), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('open-n')));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('detail-edit')));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('edit-assignee')));
    await t.pumpAndSettle();
    await t.tap(find.text('For: Anyone').last);
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('detail-save')));
    await t.pumpAndSettle();
    expect(node.mutations.single.method, 'PATCH');
    expect(node.mutations.single.path, '/backlog/n');
    expect((node.mutations.single.body as Map)['assignee_agent_id'], '');
  });

  testWidgets('dragging a claimed card into an open column releases it with one move request', (t) async {
    final node = Node()..items = [item('c', 'Running', status: 'claimed', claimedBy: 'pv'), item('d', 'Build it', rank: 1)];
    await pumpBoard(t, node);
    await dragTo(t, 'c', upperOf(t, 'd'));
    expect(node.mutations.length, 1);
    expect(node.mutations.single.path, '/backlog/c/move');
    expect(node.mutations.single.body, {'before': 'd', 'intent': 'do'});
    await dragTo(t, 'c', columnOf_(t, 'investigate'));
    expect(node.mutations.last.body, {'intent': 'investigate'});
    // but not onto Done
    final before = node.mutations.length;
    await dragTo(t, 'c', columnOf_(t, 'done'));
    expect(node.mutations.length, before);
  });

  testWidgets('a drop marker line and a column highlight show while dragging', (t) async {
    final node = Node()..items = [item('a', 'First', rank: 1), item('b', 'Second', rank: 2)];
    await pumpBoard(t, node);
    final g = await t.startGesture(t.getCenter(find.byKey(const ValueKey('drag-b'))));
    await g.moveBy(const Offset(0, 24));
    await t.pump();
    await g.moveTo(upperOf(t, 'a'));
    await t.pump();
    expect(find.byKey(const ValueKey('drop-marker-before-a')), findsOneWidget);
    expect(t.widget<Container>(find.byKey(const ValueKey('column-box-doIt'))).decoration.toString(), contains('width: 2.0'));
    await g.moveTo(lowerOf(t, 'a'));
    await t.pump();
    expect(find.byKey(const ValueKey('drop-marker-after-a')), findsOneWidget);
    await g.moveTo(columnOf_(t, 'discuss'));
    await t.pump();
    expect(find.byKey(const ValueKey('drop-marker')), findsOneWidget);
    await g.up();
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('drop-marker')), findsNothing);
  });

  testWidgets('Done lists the newest first and shows the cat and a work link', (t) async {
    final node = Node()..items = [item('x1', 'Older', status: 'done', claimedBy: 'pv', doneAt: 10), item('x2', 'Newer', status: 'done', claimedBy: 'pv2', doneAt: 20)];
    await pumpBoard(t, node);
    expect(t.getTopLeft(find.text('Newer')).dy, lessThan(t.getTopLeft(find.text('Older')).dy));
    expect(find.byKey(const ValueKey('open-work')), findsNWidgets(2));
    expect(find.descendant(of: find.byKey(const ValueKey('cat-x2')), matching: find.text('Mochi')), findsOneWidget);
  });

  testWidgets('claimed and done cards show their cat read-only (no dropdown)', (t) async {
    final node = Node()..items = [item('c', 'Running', status: 'claimed', claimedBy: 'pv', assignee: 'pv'), item('x', 'Finished', status: 'done')];
    await pumpBoard(t, node);
    expect(find.byKey(const ValueKey('assignee-c')), findsNothing);
    expect(find.descendant(of: find.byKey(const ValueKey('cat-c')), matching: find.text('Taco')), findsOneWidget);
    expect(find.byKey(const ValueKey('open-work')), findsOneWidget);
  });

  testWidgets('narrow layout: no overflow, the board scrolls sideways and reaches Done', (t) async {
    final node = Node()..items = [item('d', 'A rather long item text that has to wrap inside a narrow card without overflowing anything'), item('x', 'Finished', status: 'done')];
    await pumpBoard(t, node, size: const Size(320, 900));
    expect(t.takeException(), isNull);
    expect(t.getTopLeft(find.byKey(const ValueKey('column-done'))).dx, greaterThan(320));
    await t.drag(find.byKey(const ValueKey('board-scroll')), const Offset(-2000, 0));
    await t.pumpAndSettle();
    expect(t.getTopLeft(find.byKey(const ValueKey('column-done'))).dx, lessThan(320));
    expect(t.takeException(), isNull);
  });
}
