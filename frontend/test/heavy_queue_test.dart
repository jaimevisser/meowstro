import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_riverpod/misc.dart' show Override;
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/task_logic.dart';
import 'package:meowstro/ui/center/tasks/tasks_tab.dart';
import 'package:meowstro/ui/left/heavy_tasks_chip.dart';

const _queued2 = TaskInfo(id: 'q2', agentId: 'k1', name: 'lint', command: 'golangci-lint run', state: 'queued', queuePosition: 2, heavy: true, agentName: 'Kit');
const _queued1 = TaskInfo(id: 'q1', agentId: 'k2', name: 'tests', command: 'go test ./...', state: 'queued', queuePosition: 1, heavy: true, agentName: 'Mochi');
const _running = TaskInfo(id: 'r1', agentId: 'k3', name: 'build', command: 'make', state: 'running', heavy: true, agentName: 'Taco');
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

void main() {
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
