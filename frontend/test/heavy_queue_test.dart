import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'dart:async';

import 'package:flutter_riverpod/misc.dart' show Override;
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/task_logic.dart';
import 'package:meowstro/ui/center/tasks/tasks_tab.dart';
import 'package:meowstro/state/assignment_logic.dart';
import 'package:meowstro/ui/home.dart';
import 'package:meowstro/ui/left/heavy_tasks_chip.dart';

const _queued2 = TaskInfo(id: 'q2', agentId: 'k1', name: 'lint', command: 'golangci-lint run', state: 'queued', queuePosition: 2, heavy: true, agentName: 'Kit');
const _queued1 = TaskInfo(id: 'q1', agentId: 'k2', name: 'tests', command: 'go test ./...', state: 'queued', queuePosition: 1, heavy: true, agentName: 'Mochi');
const _running = TaskInfo(id: 'r1', agentId: 'k3', name: 'build', command: 'make', state: 'running', heavy: true, agentName: 'Taco');
const _running2 = TaskInfo(id: 'q1', agentId: 'k1', name: 'tests', command: 'go test ./...', state: 'running', heavy: true, agentName: 'Kit');
const _light = TaskInfo(id: 'l1', agentId: 'k1', name: 'server', command: 'npm start', state: 'running', agentName: 'Kit');

/// Records the calls the queue UI makes; the limit is kept in memory like the node keeps it.
class QueueApi extends ApiClient {
  QueueApi() : super('http://127.0.0.1:1', 'x');
  final stops = <String>[];
  final puts = <int>[];
  int? putError; // when set, the next PUT answers this way (the node's 400 is shown as its sentence)

  @override
  Future<void> taskStop(String id) async => stops.add(id);

  @override
  Future<TaskLimits> setTaskLimits(TaskLimits l) async {
    if (putError != null) throw ApiException('Heavy slots must be between 1 and 64.', status: putError);
    puts.add(l.heavySlots);
    return l;
  }
}

Future<void> _pump(WidgetTester t, Widget child, {required QueueApi api, List<Override> extra = const []}) async {
  t.view.physicalSize = const Size(1440, 900);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(ProviderScope(
    overrides: [apiProvider.overrideWithValue(api), ...extra],
    child: MaterialApp(home: Scaffold(body: child)),
  ));
  await t.pumpAndSettle();
}

/// A node whose task state the test changes by hand; every read is counted per kind.
class LiveApi extends ApiClient {
  LiveApi() : super('http://127.0.0.1:1', 'x');
  List<TaskInfo> catTasks = [];
  List<TaskInfo> nodeList = [];
  TaskSlots slots = const TaskSlots(heavySlots: 1);
  TaskLimits limits = const TaskLimits(heavySlots: 1);
  final calls = <String, int>{};
  void _count(String k) => calls[k] = (calls[k] ?? 0) + 1;
  int n(String k) => calls[k] ?? 0;

  @override
  Future<List<TaskInfo>> tasks(String agentId) async {
    _count('tasks');
    return catTasks;
  }

  @override
  Future<List<TaskInfo>> nodeTasks({String states = 'queued,running'}) async {
    _count('nodeTasks');
    return nodeList;
  }

  @override
  Future<TaskSlots> taskSlots() async {
    _count('slots');
    return slots;
  }

  @override
  Future<TaskLimits> taskLimits() async {
    _count('limits');
    return limits;
  }

  @override
  Future<List<Agent>> agents({String? kind, String? projectId}) async {
    _count('agents');
    return const [];
  }
}

/// LiveSync over a fake event stream, showing what the providers return so a test can see each refetch.
Future<void> _live(WidgetTester t, LiveApi api, StreamController<ApiEvent> events, StreamController<bool> status) async {
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      eventStreamProvider.overrideWithValue(events.stream),
      wsStatusProvider.overrideWithValue(status.stream),
    ],
    child: MaterialApp(
      home: LiveSync(
        child: Consumer(builder: (c, ref, _) {
          ref.watch(agentsProvider);
          final cat = ref.watch(tasksProvider('k1')).value;
          final node = ref.watch(nodeTasksProvider).value;
          final slots = ref.watch(taskSlotsProvider).value;
          ref.watch(taskLimitsProvider);
          return Column(children: [
            Text(cat == null || cat.isEmpty ? 'cat none' : 'cat ${taskStateText(cat.first)}', key: const ValueKey('cat-state')),
            Text('node ${node?.length ?? '-'}', key: const ValueKey('node-count')),
            Text(slots == null ? 'slots -' : taskSlotsText(slots), key: const ValueKey('slots-text')),
          ]);
        }),
      ),
    ),
  ));
  await t.pumpAndSettle();
}

void main() {
  group('event rules', () {
    test('task state and position events refresh the queue; streamed output does not', () {
      expect(affectsTaskQueue(const ApiEvent(id: '1', type: 'task.updated', agentId: 'k1')), isTrue);
      expect(affectsTaskQueue(const ApiEvent(id: '2', type: 'task.output', agentId: 'k1')), isFalse);
      expect(affectsAssignments(const ApiEvent(id: '3', type: 'task.output', agentId: 'k1')), isFalse);
      expect(affectsAssignments(const ApiEvent(id: '4', type: 'task.updated', agentId: 'k1')), isTrue);
    });
  });

  group('live queue (LiveSync)', () {
    testWidgets('queued → running → gone, each task.updated refetches the cat list, the node list and the slots once', (t) async {
      final api = LiveApi()
        ..catTasks = [_queued1]
        ..nodeList = [_queued1]
        ..slots = const TaskSlots(heavySlots: 1, queued: 1);
      final events = StreamController<ApiEvent>.broadcast();
      final status = StreamController<bool>.broadcast();
      addTearDown(events.close);
      addTearDown(status.close);
      await _live(t, api, events, status);
      expect(find.text('cat queued (position 1)'), findsOneWidget);
      expect(find.text('node 1'), findsOneWidget);
      expect(find.text('0/1 heavy running · 1 queued'), findsOneWidget);
      expect(api.n('tasks'), 1);
      expect(api.n('nodeTasks'), 1);
      expect(api.n('slots'), 1);

      api
        ..catTasks = [_running2]
        ..nodeList = [_running2]
        ..slots = const TaskSlots(heavySlots: 1, running: 1);
      events.add(const ApiEvent(id: 'e1', type: 'task.updated', agentId: 'k1', payload: {'task_id': 'q1', 'state': 'running'}));
      await t.pumpAndSettle();
      expect(find.text('cat running'), findsOneWidget);
      expect(find.text('1/1 heavy running'), findsOneWidget);
      expect(api.n('tasks'), 2);
      expect(api.n('nodeTasks'), 2);
      expect(api.n('slots'), 2);

      // the final event arrives after the slot is released (no new event): the list empties
      api
        ..catTasks = []
        ..nodeList = []
        ..slots = const TaskSlots(heavySlots: 1);
      events.add(const ApiEvent(id: 'e2', type: 'task.updated', agentId: 'k1', payload: {'task_id': 'q1', 'state': 'exited'}));
      await t.pumpAndSettle();
      expect(find.text('cat none'), findsOneWidget);
      expect(find.text('node 0'), findsOneWidget);
      expect(find.text('0/1 heavy running'), findsOneWidget);
      expect(api.n('tasks'), 3);
      expect(api.n('nodeTasks'), 3);
      expect(api.n('slots'), 3);
    });

    testWidgets('task.output refetches no list (the output view polls itself)', (t) async {
      final api = LiveApi()..catTasks = [_running2];
      final events = StreamController<ApiEvent>.broadcast();
      final status = StreamController<bool>.broadcast();
      addTearDown(events.close);
      addTearDown(status.close);
      await _live(t, api, events, status);
      final before = {for (final k in ['tasks', 'nodeTasks', 'slots', 'agents']) k: api.n(k)};
      for (var i = 0; i < 20; i++) {
        events.add(ApiEvent(id: 'o$i', type: 'task.output', agentId: 'k1', payload: const {'task_id': 'q1', 'text': 'line\n'}));
      }
      await t.pumpAndSettle();
      expect({for (final k in before.keys) k: api.n(k)}, before);
    });

    testWidgets('a reconnect refetches the cat tasks, the node queue, the slots and the limit', (t) async {
      final api = LiveApi()..catTasks = [_queued1];
      final events = StreamController<ApiEvent>.broadcast();
      final status = StreamController<bool>.broadcast();
      addTearDown(events.close);
      addTearDown(status.close);
      await _live(t, api, events, status);
      expect(find.text('cat queued (position 1)'), findsOneWidget);
      // the socket was down: the state changed without an event reaching this client
      api
        ..catTasks = [_running2]
        ..nodeList = [_running2]
        ..slots = const TaskSlots(heavySlots: 2, running: 1)
        ..limits = const TaskLimits(heavySlots: 2);
      status.add(true);
      await t.pumpAndSettle();
      expect(find.text('cat running'), findsOneWidget);
      expect(find.text('node 1'), findsOneWidget);
      expect(find.text('1/2 heavy running'), findsOneWidget);
      expect(api.n('tasks'), 2);
      expect(api.n('nodeTasks'), 2);
      expect(api.n('slots'), 2);
      expect(api.n('limits'), 2);
    });
  });

  group('narrow layout', () {
    testWidgets('the chip and the queue dialog fit a phone-width screen, Cancel and the slot field stay reachable', (t) async {
      t.view.physicalSize = const Size(360, 740);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      await t.pumpWidget(ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(QueueApi()),
          nodeTasksProvider.overrideWith((ref) => [_running, _queued2]),
          taskSlotsProvider.overrideWith((ref) => const TaskSlots(heavySlots: 1, running: 1, queued: 1)),
          taskLimitsProvider.overrideWith((ref) => const TaskLimits(heavySlots: 1)),
        ],
        child: const MaterialApp(home: Scaffold(body: Align(alignment: Alignment.topLeft, child: SizedBox(width: 240, child: HeavyTasksChip())))),
      ));
      await t.pumpAndSettle();
      expect(find.text('1/1 heavy running · 1 queued'), findsOneWidget);
      await t.tap(find.byKey(const ValueKey('heavy-tasks-chip')));
      await t.pumpAndSettle();
      final width = t.view.physicalSize.width / t.view.devicePixelRatio;
      for (final key in ['heavy-cancel-q2', 'heavy-slots-field', 'heavy-slots-save']) {
        final r = t.getRect(find.byKey(ValueKey(key)));
        expect(r.left >= 0 && r.right <= width, isTrue, reason: '$key is on screen at $width px: $r');
      }
      // the slot form still works at this width
      await t.enterText(find.byKey(const ValueKey('heavy-slots-field')), '0');
      await t.tap(find.byKey(const ValueKey('heavy-slots-save')));
      await t.pumpAndSettle();
      expect(find.text('Heavy slots must be between 1 and 64.'), findsOneWidget);
    });
  });

  group('task rules', () {
    test('a queued task says its position, a running one says running, an exit keeps its code', () {
      expect(taskStateText(_queued2), 'queued (position 2)');
      expect(taskStateText(const TaskInfo(id: 'x', state: 'queued')), 'queued');
      expect(taskStateText(_running), 'running');
      expect(taskStateText(const TaskInfo(id: 'x', state: 'exited', exitCode: 1)), 'exited 1');
      expect(taskStateText(const TaskInfo(id: 'x', state: 'killed')), 'killed');
    });

    test('queued tasks are cancelled, running ones killed', () {
      expect(taskStopLabel(_queued2), 'Cancel');
      expect(taskStopLabel(_running), 'Kill');
    });

    test('the slot summary leaves the queue out when none waits', () {
      expect(taskSlotsText(const TaskSlots(heavySlots: 2, running: 1, queued: 3)), '1/2 heavy running · 3 queued');
      expect(taskSlotsText(const TaskSlots(heavySlots: 4, running: 0, queued: 0)), '0/4 heavy running');
    });

    test('the heavy queue keeps only heavy active tasks, running first, then by position', () {
      final list = heavyQueue([_queued2, _light, _queued1, _running, const TaskInfo(id: 'd', heavy: true, state: 'exited', exitCode: 0)]);
      expect([for (final t in list) t.id], ['r1', 'q1', 'q2']);
    });

    test('the slot limit must be a whole number from 1 to 64', () {
      expect(taskLimitError('1'), isNull);
      expect(taskLimitError(' 64 '), isNull);
      expect(taskLimitError('0'), isNotNull);
      expect(taskLimitError('65'), isNotNull);
      expect(taskLimitError('two'), isNotNull);
      expect(taskLimitError(''), isNotNull);
    });

    test('the model reads queue fields, and an older node without them is a running task', () {
      final q = TaskInfo.fromJson({'id': 'q', 'state': 'queued', 'queue_position': 3, 'heavy': true, 'agent_name': 'Kit'});
      expect(q.queued, isTrue);
      expect(q.active, isTrue);
      expect(q.queuePosition, 3);
      expect(q.heavy, isTrue);
      expect(q.agentName, 'Kit');
      final old = TaskInfo.fromJson({'id': 'o', 'state': 'running'});
      expect(old.heavy, isFalse);
      expect(old.queuePosition, isNull);
    });
  });

  group('cat Tasks tab', () {
    testWidgets('a queued task shows its position and Cancel, which stops it', (t) async {
      final api = QueueApi();
      await _pump(t, const TasksTab(Agent(id: 'k1', name: 'Kit')), api: api, extra: [
        tasksProvider.overrideWith((ref, id) => [_queued2, _light]),
      ]);
      expect(find.text('queued (position 2)'), findsOneWidget);
      expect(find.byKey(const ValueKey('task-state-q2')), findsOneWidget);
      expect(find.byKey(const ValueKey('task-stop-l1')), findsOneWidget);
      expect(find.text('Kill'), findsOneWidget);
      expect(find.text('Cancel'), findsOneWidget);

      await t.tap(find.byKey(const ValueKey('task-stop-q2')));
      await t.pumpAndSettle();
      expect(api.stops, ['q2']);
    });
  });

  group('litter box heavy chip and queue dialog', () {
    List<Override> nodeOverrides({List<TaskInfo> tasks = const [], TaskSlots slots = const TaskSlots(heavySlots: 2, running: 1, queued: 2)}) => [
          nodeTasksProvider.overrideWith((ref) => tasks),
          taskSlotsProvider.overrideWith((ref) => slots),
          taskLimitsProvider.overrideWith((ref) => const TaskLimits(heavySlots: 2)),
        ];

    testWidgets('the chip shows the slots; the dialog lists only the heavy tasks, running first', (t) async {
      final api = QueueApi();
      await _pump(t, const HeavyTasksChip(), api: api, extra: nodeOverrides(tasks: [_queued2, _light, _queued1, _running]));
      expect(find.text('1/2 heavy running · 2 queued'), findsOneWidget);

      await t.tap(find.byKey(const ValueKey('heavy-tasks-chip')));
      await t.pumpAndSettle();
      expect(find.byKey(const ValueKey('heavy-tasks-dialog')), findsOneWidget);
      expect(find.byKey(const ValueKey('heavy-row-l1')), findsNothing);
      final order = [for (final id in ['r1', 'q1', 'q2']) find.byKey(ValueKey('heavy-row-$id'))];
      for (final f in order) {
        expect(f, findsOneWidget);
      }
      final y = [for (final f in order) t.getTopLeft(f).dy];
      expect(y[0] < y[1] && y[1] < y[2], isTrue, reason: 'running first, then queued by position');

      await t.tap(find.byKey(const ValueKey('heavy-cancel-q1')));
      await t.pumpAndSettle();
      expect(api.stops, ['q1']);
      expect(find.byKey(const ValueKey('heavy-cancel-r1')), findsNothing, reason: 'running heavy tasks are not cancelled here');
    });

    testWidgets('an empty queue says so', (t) async {
      final api = QueueApi();
      await _pump(t, const HeavyTasksChip(), api: api, extra: nodeOverrides(slots: const TaskSlots(heavySlots: 2)));
      expect(find.text('0/2 heavy running'), findsOneWidget);
      await t.tap(find.byKey(const ValueKey('heavy-tasks-chip')));
      await t.pumpAndSettle();
      expect(find.byKey(const ValueKey('heavy-tasks-empty')), findsOneWidget);
    });

    testWidgets('the slot count is validated here; a valid value is saved and confirmed', (t) async {
      final api = QueueApi();
      await _pump(t, const HeavyTasksChip(), api: api, extra: nodeOverrides());
      await t.tap(find.byKey(const ValueKey('heavy-tasks-chip')));
      await t.pumpAndSettle();

      await t.enterText(find.byKey(const ValueKey('heavy-slots-field')), '0');
      await t.tap(find.byKey(const ValueKey('heavy-slots-save')));
      await t.pumpAndSettle();
      expect(find.text('Heavy slots must be between 1 and 64.'), findsOneWidget);
      expect(api.puts, isEmpty);

      await t.enterText(find.byKey(const ValueKey('heavy-slots-field')), '8');
      await t.tap(find.byKey(const ValueKey('heavy-slots-save')));
      await t.pumpAndSettle();
      expect(api.puts, [8]);
      expect(find.byKey(const ValueKey('heavy-slots-saved')), findsOneWidget);
      expect(find.byKey(const ValueKey('heavy-slots-error')), findsNothing);
    });

    testWidgets('a node refusal is shown as its sentence', (t) async {
      final api = QueueApi()..putError = 400;
      await _pump(t, const HeavyTasksChip(), api: api, extra: nodeOverrides());
      await t.tap(find.byKey(const ValueKey('heavy-tasks-chip')));
      await t.pumpAndSettle();
      await t.enterText(find.byKey(const ValueKey('heavy-slots-field')), '8');
      await t.tap(find.byKey(const ValueKey('heavy-slots-save')));
      await t.pumpAndSettle();
      expect(find.byKey(const ValueKey('heavy-slots-error')), findsOneWidget);
      expect(api.puts, isEmpty);
    });
  });
}
