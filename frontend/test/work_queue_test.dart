import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/attachments.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/boops/boops_page.dart';
import 'package:meowstro/ui/home.dart';
import 'package:meowstro/ui/center/chat/composer.dart';
import 'package:meowstro/ui/center/work/queue_this_dialog.dart';
import 'package:meowstro/ui/center/work/work_tab.dart';

Json _item(String id, String state, {String text = '', String intent = 'do', Json? extra}) => {'id': id, 'agent_id': 'pv', 'text': text.isEmpty ? 'item $id' : text, 'intent': intent, 'state': state, ...?extra};

Json _queue({bool paused = false, List<Json> items = const [], List<Json> finished = const []}) => {'agent_id': 'pv', 'paused': paused, 'items': items, 'finished': finished};

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
  Json queue = _queue();
  final calls = <String>[];
  final enqueued = <Json>[];
  final created = <Json>[];
  final sent = <String>[];
  Completer<Json>? gate; // when set, workQueue waits for it
  int reads = 0;
  Json redeliverItem = {'id': 'a', 'agent_id': 'pv', 'text': 'a', 'state': 'active', 'dispatch_pending': true};
  bool redeliverQueued = true;
  @override
  Future<String> uploadAttachment(Uint8List bytes, String mime) async => 'att1';
  @override
  Future<void> sendMessage(String id, String text, {List<String> attachments = const []}) async => sent.add('$id:$text:${attachments.length}');
  @override
  Future<WorkQueue> workQueue(String agentId) async {
    reads++;
    final g = gate;
    return WorkQueue.fromJson(g == null ? queue : await g.future);
  }
  @override
  Future<WorkItem> enqueueWork(String agentId, String text, {String intent = 'do', String mode = 'queue', Json? sourceRef}) async {
    enqueued.add({'agent': agentId, 'text': text, 'intent': intent, 'mode': mode, 'source_ref': sourceRef});
    return const WorkItem(id: 'n');
  }

  @override
  Future<WorkQueue> reorderWork(String agentId, List<String> ids) async {
    calls.add('reorder ${ids.join(',')}');
    return WorkQueue.fromJson(queue);
  }

  @override
  @override
  Future<({WorkItem item, bool queued})> redeliverWork(String id) async {
    calls.add('redeliver $id');
    return (item: WorkItem.fromJson(redeliverItem), queued: redeliverQueued);
  }
  @override
  Future<void> pauseWork(String agentId) async => calls.add('pause');
  @override
  Future<void> resumeWork(String agentId) async => calls.add('resume');
  @override
  Future<void> deleteWork(String id) async => calls.add('delete $id');
  @override
  Future<void> transferWork(String id, String toAgentId) async => calls.add('transfer $id $toAgentId');
  @override
  Future<void> patchWork(String id, Json body) async => calls.add('patch $id ${body['state'] ?? ''}');
  @override
  Future<Boop> createBoop(Json body) async {
    created.add(body);
    return const Boop(id: 'b');
  }
}

const _pv = Agent(id: 'pv', name: 'Taco', kind: 'purrvisor');
const _pv2 = Agent(id: 'pv2', name: 'Mochi', kind: 'purrvisor');

Widget _app(_Api api, Widget child) => ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        agentsProvider.overrideWith((_) => const [_pv, _pv2, Agent(id: 'k', name: 'Kit')]),
        projectsProvider.overrideWith((_) => const [Project(id: 'p1', name: 'Paws')]),
        boopsProvider.overrideWith((_) async => const <Boop>[]),
        nodesProvider.overrideWith((_) => const <MNode>[]),
        accountsProvider.overrideWith((_) => const <Account>[]),
        commandsProvider.overrideWith((ref, id) => const <Command>[]),
      ],
      child: MaterialApp(home: Scaffold(body: child)),
    );

void main() {
  test('queue parses, sections split, badge ignores saved items', () {
    final q = WorkQueue.fromJson(_queue(paused: true, items: [
      _item('a', 'active'),
      _item('b', 'queued'),
      _item('c', 'queued', extra: {'source_ref': {'kind': 'purr', 'id': 'P1'}}),
      _item('d', 'waiting', extra: {'blocked_reason': 'needs a key'}),
      _item('e', 'saved', intent: 'note'),
    ], finished: [
      _item('f', 'done', extra: {'receipt': {'outcome': 'shipped', 'commits': ['abc123'], 'decisions': ['x']}}),
    ]));
    expect(q.paused, isTrue);
    final s = workSections(q);
    expect([s.inProgress.length, s.upNext.length, s.waiting.length, s.saved.length, s.completed.length], [1, 2, 1, 1, 1]);
    expect(pendingWorkCount(q), 4);
    expect(pendingWorkCount(null), 0);
    expect(q.items[2].sourceKind, 'purr');
    expect(q.items[2].sourceId, 'P1');
    expect(q.finished.single.receipt!.commits, ['abc123']);
  });

  test('reorder and capture rules', () {
    expect(reorderedIds(['a', 'b', 'c'], 0, 2), ['b', 'c', 'a']);
    expect(reorderedIds(['a', 'b', 'c'], 2, 0), ['c', 'a', 'b']);
    expect(effectiveMode(CaptureMode.now, 'note'), CaptureMode.later);
    expect(effectiveMode(CaptureMode.now, 'do'), CaptureMode.now);
    expect([for (final m in CaptureMode.values) m.wire], ['now', 'next', 'queue', 'later']);
    expect(sourceRef('', 'x'), isNull);
    expect(sourceRef('purr', 'P'), {'kind': 'purr', 'id': 'P'});
  });

  test('work.updated replaces the cached queue without a refetch', () async {
    final api = _Api();
    final c = ProviderContainer(overrides: [apiProvider.overrideWithValue(api)]);
    addTearDown(c.dispose);
    await c.read(workQueueProvider('pv').future);
    expect(c.read(workQueueProvider('pv')).value!.items, isEmpty);
    c.read(workQueueProvider('pv').notifier).applyEvent(_queue(items: [_item('x', 'queued')]));
    expect(c.read(workQueueProvider('pv')).value!.items.single.id, 'x');
  });

  testWidgets('the Work tab shows the sections and pauses after the current item', (t) async {
    t.view.physicalSize = const Size(1000, 1200);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api()
      ..queue = _queue(items: [
        _item('a', 'active'),
        _item('b', 'queued'),
        _item('d', 'waiting', extra: {'blocked_reason': 'needs a key'}),
        _item('e', 'saved'),
      ], finished: [
        _item('f', 'done', extra: {'receipt': {'outcome': 'shipped it', 'conversation': 'chat link'}}),
      ]);
    await t.pumpWidget(_app(api, WorkTab(_pv)));
    await t.pumpAndSettle();
    for (final h in ['In progress · 1', 'Up next · 1', 'Waiting for you · 1', 'Saved for later · 1', 'Completed · 1']) {
      expect(find.text(h), findsOneWidget, reason: h);
    }
    expect(find.byKey(const ValueKey('blocked-reason')), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('work-pause-toggle')));
    await t.pumpAndSettle();
    expect(api.calls, ['pause']);
    // the receipt view
    await t.tap(find.byTooltip('Receipt'));
    await t.pumpAndSettle();
    expect(find.text('shipped it'), findsOneWidget);
    expect(find.byKey(const ValueKey('receipt-conversation')), findsOneWidget);
    await t.tap(find.text('Close'));
    await t.pumpAndSettle();
    // remove and save for later
    await t.tap(find.descendant(of: find.byKey(const ValueKey('work-b')), matching: find.byTooltip('Remove')));
    await t.pumpAndSettle();
    expect(api.calls.last, 'delete b');
    await t.tap(find.descendant(of: find.byKey(const ValueKey('work-b')), matching: find.byTooltip('Save for later')));
    await t.pumpAndSettle();
    expect(api.calls.last, 'patch b saved');
  });

  testWidgets('dragging an Up next item calls reorder with the new order', (t) async {
    t.view.physicalSize = const Size(1000, 1200);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api()..queue = _queue(items: [_item('b', 'queued'), _item('c', 'queued'), _item('d', 'queued')]);
    await t.pumpWidget(_app(api, WorkTab(_pv)));
    await t.pumpAndSettle();
    final handle = find.descendant(of: find.byKey(const ValueKey('work-b')), matching: find.byIcon(Icons.drag_indicator));
    final g = await t.startGesture(t.getCenter(handle));
    await t.pump(const Duration(milliseconds: 100));
    await g.moveBy(const Offset(0, 140));
    await t.pump(const Duration(milliseconds: 100));
    await g.up();
    await t.pumpAndSettle();
    expect(api.calls.single, 'reorder c,d,b');
  });

  testWidgets('transfer asks for another Purrvisor', (t) async {
    t.view.physicalSize = const Size(1000, 1200);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api()..queue = _queue(items: [_item('b', 'queued')]);
    await t.pumpWidget(_app(api, WorkTab(_pv)));
    await t.pumpAndSettle();
    await t.tap(find.byTooltip('Move to another Purrvisor'));
    await t.pumpAndSettle();
    expect(find.text('Taco'), findsNothing);
    await t.tap(find.byKey(const ValueKey('transfer-pv2')));
    await t.pumpAndSettle();
    expect(api.calls.single, 'transfer b pv2');
  });

  testWidgets('the composer captures: Cmd+Enter queues, the menu saves for later, chat send is untouched', (t) async {
    t.view.physicalSize = const Size(1000, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api();
    await t.pumpWidget(_app(api, Composer(agent: _pv, onLocalNote: (_) {})));
    await t.pumpAndSettle();
    await t.enterText(find.byType(TextField), 'look into flaky test');
    await t.pump();
    await t.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await t.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await t.pumpAndSettle();
    expect(api.enqueued.single, {'agent': 'pv', 'text': 'look into flaky test', 'intent': 'do', 'mode': 'queue', 'source_ref': null});
    expect(t.widget<TextField>(find.byType(TextField)).controller!.text, isEmpty);

    await t.enterText(find.byType(TextField), 'maybe later');
    await t.pump();
    await t.tap(find.byKey(const ValueKey('capture-menu')));
    await t.pumpAndSettle();
    await t.tap(find.text('Investigate'));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('capture-intent')), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('capture-menu')));
    await t.pumpAndSettle();
    await t.tap(find.text('Save for later'));
    await t.pumpAndSettle();
    expect(api.enqueued.last['mode'], 'later');
    expect(api.enqueued.last['intent'], 'investigate');
    expect(find.byKey(const ValueKey('capture-intent')), findsNothing);
  });

  testWidgets('a kitten composer has no capture menu', (t) async {
    t.view.physicalSize = const Size(1000, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(_app(_Api(), Composer(agent: const Agent(id: 'k', name: 'Kit'), onLocalNote: (_) {})));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('capture-menu')), findsNothing);
  });

  testWidgets('Queue this keeps the source link and defaults to Queue', (t) async {
    t.view.physicalSize = const Size(1000, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api();
    await t.pumpWidget(_app(api, Consumer(builder: (c, ref, _) => FilledButton(onPressed: () => showQueueThisDialog(c, text: 'Purr body', sourceKind: 'purr', sourceId: 'P9', fromAgentId: 'pv2'), child: const Text('open')))));
    await t.tap(find.text('open'));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('queue-submit')));
    await t.pumpAndSettle();
    expect(api.enqueued.single, {'agent': 'pv2', 'text': 'Purr body', 'intent': 'do', 'mode': 'queue', 'source_ref': {'kind': 'purr', 'id': 'P9'}});
  });

  testWidgets('the boop editor offers project_idle and queue_drained', (t) async {
    t.view.physicalSize = const Size(1000, 1100);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api();
    await t.pumpWidget(_app(api, Consumer(builder: (c, ref, _) => FilledButton(onPressed: () => showBoopDialog(c, ref), child: const Text('open')))));
    await t.tap(find.text('open'));
    await t.pumpAndSettle();
    await t.tap(find.text('Schedule'));
    await t.pumpAndSettle();
    await t.tap(find.text('Work queue drained').last);
    await t.pumpAndSettle();
    // only Purrvisors are offered
    await t.tap(find.byType(DropdownButtonFormField<String>).last);
    await t.pumpAndSettle();
    expect(find.text('Kit'), findsNothing);
    await t.tap(find.text('Mochi').last);
    await t.pumpAndSettle();
    await t.enterText(find.byType(TextField).first, 'Drained');
    await t.tap(find.text('Create'));
    await t.pumpAndSettle();
    expect(api.created.single['source'], 'queue_drained');
    expect(api.created.single['config'], {'agent': 'pv2', 'once': true});
  });

  test('new boop sources parse and read well', () {
    final p = Boop.fromJson({'id': '1', 'source': 'project_idle', 'config': {'project': 'p1', 'once': false}});
    expect(p.isProjectIdle, isTrue);
    expect(p.once, isFalse);
    expect(p.whenProject('Paws'), 'When Paws is idle');
    final d = Boop.fromJson({'id': '2', 'source': 'queue_drained', 'config': {'agent': 'pv'}});
    expect(d.isQueueDrained, isTrue);
    expect(d.whenDrained('Taco'), "When Taco's queue is drained");
  });

  testWidgets('Queue this keeps the whole long text: a constraint at the end survives', (t) async {
    t.view.physicalSize = const Size(1000, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api();
    final long = '${'word ' * 400}ONLY if the tests pass';
    await t.pumpWidget(_app(api, Consumer(builder: (c, ref, _) => FilledButton(onPressed: () => showQueueThisDialog(c, text: long, sourceKind: 'message', sourceId: 'M1', fromAgentId: 'pv'), child: const Text('open')))));
    await t.tap(find.text('open'));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('queue-submit')));
    await t.pumpAndSettle();
    expect(api.enqueued.single['text'], long.trim());
    expect((api.enqueued.single['text'] as String).endsWith('ONLY if the tests pass'), isTrue);
  });

  testWidgets('Queue this > Send now is a chat message, not a work call', (t) async {
    t.view.physicalSize = const Size(1000, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api();
    await t.pumpWidget(_app(api, Consumer(builder: (c, ref, _) => FilledButton(onPressed: () => showQueueThisDialog(c, text: 'do it', fromAgentId: 'pv'), child: const Text('open')))));
    await t.tap(find.text('open'));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('mode-now')));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('queue-submit')));
    await t.pumpAndSettle();
    expect(api.enqueued, isEmpty);
    expect(api.sent, ['pv:do it:0']);
  });

  testWidgets('the composer refuses to queue a draft with images and keeps it whole; Send now is a normal chat send', (t) async {
    t.view.physicalSize = const Size(1000, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api();
    await t.pumpWidget(_app(api, Composer(agent: _pv, onLocalNote: (_) {})));
    await t.pumpAndSettle();
    final c = ProviderScope.containerOf(t.element(find.byType(Composer)));
    c.read(draftImagesProvider.notifier).add('pv', [PendingImage(Uint8List.fromList([0x89, 0x50, 0x4E, 0x47, 0]), 'image/png', 'a.png')]);
    await t.enterText(find.byType(TextField), 'see this screenshot');
    await t.pump();
    await t.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await t.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await t.pump();
    expect(api.enqueued, isEmpty);
    expect(find.textContaining('Images can only be sent in the chat'), findsOneWidget);
    expect(t.widget<TextField>(find.byType(TextField)).controller!.text, 'see this screenshot');
    expect(c.read(draftImagesProvider)['pv'], hasLength(1));
    await t.pumpAndSettle(const Duration(seconds: 5));

    await t.tap(find.byKey(const ValueKey('capture-menu')));
    await t.pumpAndSettle();
    await t.tap(find.text('Send now'));
    await t.pumpAndSettle();
    expect(api.enqueued, isEmpty);
    expect(api.sent.single.startsWith('pv:see this screenshot:'), isTrue);
  });

  test('a late initial GET does not overwrite a newer work.updated event', () async {
    final api = _Api()..gate = Completer<Json>();
    final c = ProviderContainer(overrides: [apiProvider.overrideWithValue(api)]);
    addTearDown(c.dispose);
    final sub = c.listen(workQueueProvider('pv'), (_, _) {});
    addTearDown(sub.close);
    await Future<void>.delayed(Duration.zero);
    // the event lands while the request is still in flight, then the (older) answer arrives
    c.read(workQueueProvider('pv').notifier).applyEvent(_queue(items: [_item('new', 'queued')]));
    api.gate!.complete(_queue(items: [_item('old', 'queued')]));
    final q = await c.read(workQueueProvider('pv').future);
    expect(q.items.single.id, 'new');
    expect(c.read(workQueueProvider('pv')).value!.items.single.id, 'new');
  });

  testWidgets('a reconnect refetches every cached work queue', (t) async {
    final api = _Api()..queue = _queue(items: [_item('a', 'queued')]);
    final events = StreamController<ApiEvent>.broadcast();
    final status = StreamController<bool>.broadcast();
    addTearDown(events.close);
    addTearDown(status.close);
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        eventStreamProvider.overrideWithValue(events.stream),
        wsStatusProvider.overrideWithValue(status.stream),
      ],
      child: MaterialApp(home: LiveSync(child: Consumer(builder: (c, ref, _) => Text('items ${ref.watch(workQueueProvider('pv')).value?.items.map((i) => i.id).join(',') ?? 'loading'}')))),
    ));
    await t.pumpAndSettle();
    expect(find.text('items a'), findsOneWidget);
    expect(api.reads, 1);
    api.queue = _queue(items: [_item('b', 'queued')]); // changed while the socket was down
    status.add(true);
    await t.pumpAndSettle();
    expect(api.reads, 2);
    expect(find.text('items b'), findsOneWidget);
    // and a work.updated event applies without a refetch
    events.add(ApiEvent(id: '1', type: 'work.updated', agentId: 'pv', payload: _queue(items: [_item('c', 'queued')])));
    await t.pumpAndSettle();
    expect(find.text('items c'), findsOneWidget);
    expect(api.reads, 2);
  });

  testWidgets('Queue it is hidden for saved notes; Start next only with a ready queued item and no pause', (t) async {
    t.view.physicalSize = const Size(1000, 1200);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api()..queue = _queue(items: [_item('n', 'saved', intent: 'note'), _item('s', 'saved'), _item('w', 'waiting')]);
    await t.pumpWidget(_app(api, WorkTab(_pv)));
    await t.pumpAndSettle();
    expect(find.descendant(of: find.byKey(const ValueKey('work-n')), matching: find.byTooltip('Queue it')), findsNothing);
    expect(find.descendant(of: find.byKey(const ValueKey('work-s')), matching: find.byTooltip('Queue it')), findsOneWidget);
    expect(find.descendant(of: find.byKey(const ValueKey('work-w')), matching: find.byTooltip('Queue it')), findsOneWidget);
    expect(find.byKey(const ValueKey('work-start-next')), findsNothing); // only a waiting item
  });

  test('canStartNext', () {
    WorkQueue q(List<Json> items, {bool paused = false}) => WorkQueue.fromJson(_queue(items: items, paused: paused));
    expect(canStartNext(q([_item('a', 'queued')])), isTrue);
    expect(canStartNext(q([_item('a', 'queued')], paused: true)), isFalse);
    expect(canStartNext(q([_item('a', 'waiting')])), isFalse);
    expect(canStartNext(q([_item('a', 'active'), _item('b', 'queued')])), isFalse);
    expect(canStartNext(q([])), isFalse);
  });

  testWidgets('narrow layout (360 px): Work tab rows and the composer capture menu do not overflow', (t) async {
    t.view.physicalSize = const Size(360, 780);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api()
      ..queue = _queue(paused: true, items: [
        _item('a', 'active', text: 'A fairly long active item text that has to wrap over several lines on a narrow phone screen without overflowing', extra: {'source_ref': {'kind': 'purr', 'id': 'P'}}),
        _item('b', 'queued', text: 'Queued item with a long explanation of what to do, again wrapping over a couple of lines'),
        _item('d', 'waiting', extra: {'blocked_reason': 'Blocked because the deploy key is missing and somebody has to provide it first'}),
        _item('e', 'saved', intent: 'investigate'),
      ], finished: [_item('f', 'done', extra: {'completed_at': 1})]);
    await t.pumpWidget(_app(api, Column(children: [Expanded(child: WorkTab(_pv)), Composer(agent: _pv, onLocalNote: (_) {})])));
    await t.pumpAndSettle();
    expect(t.takeException(), isNull);
    await t.enterText(find.byType(TextField), 'narrow capture');
    await t.pump();
    await t.tap(find.byKey(const ValueKey('capture-menu')));
    await t.pumpAndSettle();
    expect(find.text('Save for later'), findsWidgets);
    expect(t.takeException(), isNull);
  });

  testWidgets('a held queue reads like a pause with Resume; a pending dispatch shows a badge and Redeliver', (t) async {
    t.view.physicalSize = const Size(1000, 1200);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api()..queue = {..._queue(items: [_item('b', 'queued')]), 'hold': true};
    await t.pumpWidget(_app(api, WorkTab(_pv)));
    await t.pumpAndSettle();
    expect(find.textContaining('Held after cancel'), findsOneWidget);
    expect(find.text('Resume'), findsOneWidget);
    expect(find.byKey(const ValueKey('work-start-next')), findsOneWidget); // a queued item is ready
    await t.tap(find.byKey(const ValueKey('work-pause-toggle')));
    await t.pumpAndSettle();
    expect(api.calls, ['resume']);

    api.queue = _queue(items: [_item('a', 'active', extra: {'dispatch_pending': true}), _item('w', 'waiting')]);
    ProviderScope.containerOf(t.element(find.byType(WorkTab))).read(workQueueProvider('pv').notifier).applyEvent(api.queue);
    await t.pumpAndSettle();
    expect(find.text('not started yet'), findsOneWidget);
    await t.tap(find.byTooltip('Redeliver'));
    await t.pumpAndSettle();
    expect(api.calls.last, 'redeliver a');
    // Mark done only on the active item
    expect(find.byTooltip('Mark done'), findsOneWidget);
  });

  test('hold and dispatch_pending parse', () {
    final q = WorkQueue.fromJson({..._queue(items: [_item('a', 'active', extra: {'dispatch_pending': true})]), 'hold': true});
    expect(q.hold, isTrue);
    expect(isStopped(q), isTrue);
    expect(q.items.single.dispatchPending, isTrue);
  });

  for (final c in [
    (queued: true, pending: true, msg: 'Redelivered'),
    (queued: false, pending: true, msg: "Already waiting for the agent's turn"),
    (queued: false, pending: false, msg: 'Already started'),
  ]) {
    testWidgets('Redeliver says "${c.msg}" (queued ${c.queued}, pending ${c.pending}) and refreshes the item', (t) async {
      t.view.physicalSize = const Size(1000, 1200);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      final api = _Api()
        ..queue = _queue(items: [_item('a', 'active', extra: {'dispatch_pending': true})])
        ..redeliverQueued = c.queued
        ..redeliverItem = {'id': 'a', 'agent_id': 'pv', 'text': 'a', 'state': 'active', 'dispatch_pending': c.pending};
      await t.pumpWidget(_app(api, WorkTab(_pv)));
      await t.pumpAndSettle();
      await t.tap(find.byTooltip('Redeliver'));
      await t.pumpAndSettle();
      expect(find.text(c.msg), findsOneWidget);
      // the cached item follows the answer: the badge and action go away once it is no longer pending
      expect(find.text('not started yet'), c.pending ? findsOneWidget : findsNothing);
    });
  }

  test('the Send now hint no longer promises to park the active work', () {
    expect(CaptureMode.now.hint.toLowerCase(), contains('normal chat message'));
    expect(CaptureMode.now.hint.toLowerCase(), isNot(contains('behind')));
  });

  testWidgets('the transfer picker does not offer the current Purrvisor', (t) async {
    t.view.physicalSize = const Size(1000, 1200);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api()..queue = _queue(items: [_item('b', 'queued')]);
    await t.pumpWidget(_app(api, WorkTab(_pv)));
    await t.pumpAndSettle();
    await t.tap(find.byTooltip('Move to another Purrvisor'));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('transfer-pv')), findsNothing);
    expect(find.byKey(const ValueKey('transfer-pv2')), findsOneWidget);
  });
}
