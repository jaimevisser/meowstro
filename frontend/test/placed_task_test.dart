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
import 'package:meowstro/ui/left/heavy_slots_form.dart';
import 'package:meowstro/ui/left/worker_settings_form.dart';
import 'package:meowstro/ui/settings/snapshot_exclude_section.dart';

const _unknown = TaskInfo(
  id: 'u1',
  agentId: 'k1',
  name: 'build',
  command: 'make',
  state: 'unknown',
  nodeId: 'n2',
  nodeName: 'lab-box',
  placement: 'pinned',
  snapshot: '1a2b3c4d5e6f7a8b',
  baseHead: 'aaaa',
  snapshotDirty: 2,
  reason: 'submit may have arrived; contact lost',
  agentName: 'Kit',
);
const _failedPlaced = TaskInfo(id: 'f1', agentId: 'k1', name: 'tests', command: 'go test', state: 'failed', nodeId: 'n2', nodeName: 'lab-box', placement: 'pinned', reason: 'worker refused the project');
const _unreachable = TaskInfo(id: 'r1', agentId: 'k1', name: 'lint', command: 'lint', state: 'running', nodeId: 'n2', nodeName: 'lab-box', placement: 'pinned', reason: 'worker "lab-box" unreachable since 12:00');
const _localFailed = TaskInfo(id: 'l1', agentId: 'k1', name: 'server', command: 'npm start', state: 'failed', exitCode: 1);

/// Records the placed-task and worker calls; each knob makes the next call answer the way a test needs.
class PlacedApi extends ApiClient {
  PlacedApi() : super('http://127.0.0.1:1', 'x');
  List<TaskInfo> tasks0 = [];
  final retries = <String>[];
  String? retryError; // the node's 409 sentence, when set
  Completer<void>? retryGate; // when set, retryTask waits for it (lets a test dispose the tab mid-retry)
  TaskInfo? retryAnswer; // the replacement the node answers; null = a running one
  final worker = <Json>[];
  WorkerSettings workerSaved = const WorkerSettings(enabled: false, projects: ['p1']);
  int limit = 1; // the node-wide heavy slot count, as /settings/task-limits keeps it
  final limitSaves = <int>[];
  final excludes = <List<String>>[];
  List<String> excludeSaved = ['generated/**'];

  @override
  Future<List<TaskInfo>> tasks(String agentId) async => tasks0;

  @override
  Future<TaskInfo> retryTask(String id) async {
    retries.add(id);
    if (retryGate != null) await retryGate!.future;
    if (retryError != null) throw ApiException(retryError!, status: 409);
    return retryAnswer ?? const TaskInfo(id: 'n9', agentId: 'k1', name: 'build', state: 'running', nodeId: 'n2', nodeName: 'lab-box', placement: 'pinned', retryOf: 'u1');
  }

  @override
  Future<TaskLimits> taskLimits() async => TaskLimits(heavySlots: limit);

  @override
  Future<TaskLimits> setTaskLimits(TaskLimits l) async {
    limitSaves.add(l.heavySlots);
    limit = l.heavySlots;
    return l;
  }

  @override
  Future<WorkerSettings> workerSettings() async => workerSaved;

  @override
  Future<WorkerSettings> setWorkerSettings(WorkerSettings w) async {
    worker.add(w.toJson());
    workerSaved = w;
    return w;
  }

  @override
  Future<List<String>> snapshotExclude(String projectId) async => excludeSaved;

  @override
  Future<List<String>> setSnapshotExclude(String projectId, List<String> exclude) async {
    excludes.add(exclude);
    excludeSaved = exclude;
    return exclude;
  }
}

Future<void> _pump(WidgetTester t, Widget child, {required ApiClient api, List<Override> extra = const []}) async {
  t.view.physicalSize = const Size(1440, 1000);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(ProviderScope(
    overrides: [apiProvider.overrideWithValue(api), ...extra],
    child: MaterialApp(home: Scaffold(body: SizedBox(width: 760, height: 1000, child: child))),
  ));
  await t.pumpAndSettle();
}

void main() {
  group('task model', () {
    test('placed fields parse; a local task has none', () {
      final t = TaskInfo.fromJson({
        'id': 'u1',
        'state': 'unknown',
        'node_id': 'n2',
        'node_name': 'lab-box',
        'placement': 'pinned',
        'snapshot': '1a2b3c4d5e6f',
        'base_head': 'aaaa',
        'snapshot_dirty': 2,
        'reason': 'lost',
        'retry_of': 'old',
      });
      expect(t.placed, isTrue);
      expect(t.unknown, isTrue);
      expect(t.nodeName, 'lab-box');
      expect(t.snapshotDirty, 2);
      expect(t.retryOf, 'old');
      expect(t.active, isFalse, reason: 'an unknown outcome is not a running task: no Kill');
      final local = TaskInfo.fromJson({'id': 'l', 'state': 'exited', 'exit_code': 0});
      expect(local.placed, isFalse);
      expect(local.placement, 'local');
      expect(local.canRetry, isFalse);
    });

    test('Retry applies to placed unknown or failed tasks only', () {
      expect(_unknown.canRetry, isTrue);
      expect(_failedPlaced.canRetry, isTrue);
      expect(_unreachable.canRetry, isFalse);
      expect(_localFailed.canRetry, isFalse);
    });

    test('a running placed task with a reason is unreachable', () {
      expect(_unreachable.workerUnreachable, isTrue);
      expect(_failedPlaced.workerUnreachable, isFalse);
    });

    test('node capabilities carry the worker advertisement', () {
      final n = MNode.fromJson({
        'id': 'n2',
        'name': 'lab-box',
        'capabilities': {
          'os': 'linux',
          'worker': {'enabled': true, 'projects': ['p1'], 'slots_free': 1, 'queued': 3},
        },
      });
      expect(n.caps.worker?.enabled, isTrue);
      expect(n.caps.worker?.slotsFree, 1);
      expect(n.caps.worker?.queued, 3);
      expect(workerSlotsText(n.caps.worker!), '1 slot free · 3 queued');
      final plain = MNode.fromJson({'id': 'n3', 'name': 'x', 'capabilities': {'os': 'darwin'}});
      expect(plain.caps.worker, isNull);
    });
  });

  group('rules', () {
    test('placement and snapshot lines', () {
      expect(taskPlacementText(_unknown), 'on lab-box');
      expect(taskSnapshotText(_unknown), 'snapshot 1a2b3c4d · 2 uncommitted files');
      expect(taskSnapshotText(const TaskInfo(id: 'x', nodeId: 'n', snapshot: 'abc', snapshotDirty: 1)), 'snapshot abc · 1 uncommitted file');
      expect(taskPlacementText(_localFailed), isNull);
      expect(taskSnapshotText(_localFailed), isNull);
    });

    test('an unknown task reads as its own state, not as a failure', () {
      expect(taskStateText(_unknown), taskUnknownChipText);
      expect(taskStateText(_localFailed), 'exited 1');
    });

    test('exclude editor text: trimmed, no blanks, no repeats, in order', () {
      expect(parseExcludeText('  generated/**\n\n*.local \ngenerated/**\n'), ['generated/**', '*.local']);
      expect(excludeListText(['a', 'b']), 'a\nb');
      expect(parseExcludeText(''), isEmpty);
    });
  });

  group('Tasks tab', () {
    testWidgets('an unknown placed task shows its chip, the placement, the reason and an explicit Retry', (t) async {
      final api = PlacedApi()..tasks0 = [_unknown];
      await _pump(t, const TasksTab(Agent(id: 'k1', name: 'Kit')), api: api);
      expect(find.text('on lab-box · snapshot 1a2b3c4d · 2 uncommitted files'), findsOneWidget);
      expect(find.byKey(const ValueKey('task-state-u1')), findsOneWidget);
      expect(find.text('outcome unknown'), findsOneWidget);
      expect(find.text('submit may have arrived; contact lost'), findsOneWidget);
      expect(find.text(taskUnknownNote), findsOneWidget);
      expect(find.byKey(const ValueKey('task-retry-u1')), findsOneWidget);
      expect(find.byKey(const ValueKey('task-stop-u1')), findsNothing, reason: 'nothing to kill: the outcome is unknown');
    });

    testWidgets('a failed placed task offers Retry; a failed local task does not', (t) async {
      final api = PlacedApi()..tasks0 = [_failedPlaced, _localFailed];
      await _pump(t, const TasksTab(Agent(id: 'k1', name: 'Kit')), api: api);
      expect(find.byKey(const ValueKey('task-retry-f1')), findsOneWidget);
      expect(find.byKey(const ValueKey('task-retry-l1')), findsNothing);
      expect(find.text('worker refused the project'), findsOneWidget);
    });

    testWidgets('a running placed task with a reason shows the worker unreachable hint, and Kill stays', (t) async {
      final api = PlacedApi()..tasks0 = [_unreachable];
      await _pump(t, const TasksTab(Agent(id: 'k1', name: 'Kit')), api: api);
      expect(find.byKey(const ValueKey('task-unreachable-r1')), findsOneWidget);
      expect(find.text(taskWorkerUnreachableText), findsOneWidget);
      expect(find.byKey(const ValueKey('task-stop-r1')), findsOneWidget);
      expect(find.byKey(const ValueKey('task-retry-r1')), findsNothing);
    });

    testWidgets('Retry calls the node and refreshes the list (the replacement is a new task)', (t) async {
      final api = PlacedApi()..tasks0 = [_unknown];
      await _pump(t, const TasksTab(Agent(id: 'k1', name: 'Kit')), api: api);
      await t.tap(find.byKey(const ValueKey('task-retry-u1')));
      await t.pumpAndSettle();
      expect(api.retries, ['u1']);
      expect(find.text('Replacement task n9 · running'), findsOneWidget);
    });

    testWidgets('a repeat retry returns the existing replacement, which may be finished: its id and state are shown', (t) async {
      final api = PlacedApi()
        ..tasks0 = [_failedPlaced]
        ..retryAnswer = const TaskInfo(id: 'n7', agentId: 'k1', name: 'tests', state: 'exited', exitCode: 0, nodeId: 'n2', nodeName: 'lab-box', placement: 'pinned', retryOf: 'f1');
      await _pump(t, const TasksTab(Agent(id: 'k1', name: 'Kit')), api: api);
      await t.tap(find.byKey(const ValueKey('task-retry-f1')));
      await t.pumpAndSettle();
      expect(find.text('Replacement task n7 · exited 0'), findsOneWidget);
      // the same answer again: no new task is claimed, the existing one is reported again
      await t.tap(find.byKey(const ValueKey('task-retry-f1')));
      await t.pumpAndSettle();
      expect(api.retries, ['f1', 'f1']);
      expect(find.text('Replacement task n7 · exited 0'), findsWidgets);
      expect(find.text('Retry started as tests'), findsNothing);
    });

    testWidgets('the tab disposed while Retry is in flight: the late answer touches nothing and throws nothing', (t) async {
      final gate = Completer<void>();
      final api = PlacedApi()
        ..tasks0 = [_unknown]
        ..retryGate = gate;
      await _pump(t, const TasksTab(Agent(id: 'k1', name: 'Kit')), api: api);
      await t.tap(find.byKey(const ValueKey('task-retry-u1')));
      await t.pump();
      expect(api.retries, ['u1']);
      // the cat's page goes away before the node answers
      await t.pumpWidget(const SizedBox());
      await t.pumpAndSettle();
      gate.complete();
      await t.pumpAndSettle();
      expect(t.takeException(), isNull);
    });

    testWidgets('a 409 from Retry shows the node sentence and starts nothing', (t) async {
      final api = PlacedApi()
        ..tasks0 = [_failedPlaced]
        ..retryError = 'worker unconfirmed: the old job may still be running';
      await _pump(t, const TasksTab(Agent(id: 'k1', name: 'Kit')), api: api);
      await t.tap(find.byKey(const ValueKey('task-retry-f1')));
      await t.pumpAndSettle();
      expect(api.retries, ['f1']);
      expect(find.text('worker unconfirmed: the old job may still be running'), findsOneWidget);
    });
  });

  group('Work for other nodes', () {
    testWidgets('loads the saved settings and saves enable and projects only: the PUT never carries heavy_slots', (t) async {
      final api = PlacedApi();
      await _pump(
        t,
        const WorkerSettingsForm(),
        api: api,
        extra: [
          projectsProvider.overrideWith((ref) async => [
                const Project(id: 'p1', name: 'meowstro'),
                const Project(id: 'p2', name: 'lab-site'),
              ]),
        ],
      );
      expect(t.widget<CheckboxListTile>(find.byKey(const ValueKey('worker-project-p1'))).value, isTrue);
      expect(t.widget<CheckboxListTile>(find.byKey(const ValueKey('worker-project-p2'))).value, isFalse);
      expect(find.byKey(const ValueKey('worker-heavy-slots')), findsNothing, reason: 'one authoritative limit editor: the heavy slots field');

      await t.tap(find.byKey(const ValueKey('worker-enabled')));
      await t.tap(find.byKey(const ValueKey('worker-project-p2')));
      await t.tap(find.byKey(const ValueKey('worker-save')));
      await t.pumpAndSettle();
      expect(api.worker.single, {'enabled': true, 'projects': ['p1', 'p2']});
      expect(find.byKey(const ValueKey('worker-saved')), findsOneWidget);
    });

    testWidgets('sequential saves: slots 1 to 3, then a worker save keeps 3 (no stale 1 written back)', (t) async {
      final api = PlacedApi();
      await _pump(
        t,
        const Column(children: [HeavySlotsForm(), WorkerSettingsForm()]),
        api: api,
        extra: [projectsProvider.overrideWith((ref) async => const [Project(id: 'p1', name: 'meowstro')])],
      );
      expect(api.limit, 1);
      await t.enterText(find.byKey(const ValueKey('heavy-slots-field')), '3');
      await t.tap(find.byKey(const ValueKey('heavy-slots-save')));
      await t.pumpAndSettle();
      expect(api.limitSaves, [3]);

      await t.tap(find.byKey(const ValueKey('worker-enabled')));
      await t.tap(find.byKey(const ValueKey('worker-save')));
      await t.pumpAndSettle();
      expect(api.worker.single.containsKey('heavy_slots'), isFalse);
      expect(api.limit, 3, reason: 'the worker save leaves the node limit at what the slots field saved');
      expect(api.limitSaves, [3], reason: 'the worker save writes no limit');
    });

    testWidgets('sequential saves, reverse: a worker save first, then slots 3, then a worker save keeps 3', (t) async {
      final api = PlacedApi();
      await _pump(
        t,
        const Column(children: [HeavySlotsForm(), WorkerSettingsForm()]),
        api: api,
        extra: [projectsProvider.overrideWith((ref) async => const [Project(id: 'p1', name: 'meowstro')])],
      );
      await t.tap(find.byKey(const ValueKey('worker-save')));
      await t.pumpAndSettle();
      expect(api.limit, 1);

      await t.enterText(find.byKey(const ValueKey('heavy-slots-field')), '3');
      await t.tap(find.byKey(const ValueKey('heavy-slots-save')));
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('worker-enabled')));
      await t.tap(find.byKey(const ValueKey('worker-save')));
      await t.pumpAndSettle();
      expect(api.limit, 3);
      expect(api.limitSaves, [3]);
      expect(api.worker.map((b) => b.containsKey('heavy_slots')), [false, false]);
    });
  });

  group('Snapshot excludes', () {
    testWidgets('loads the stored globs, one per line, and saves the parsed list', (t) async {
      final api = PlacedApi();
      await _pump(t, const SnapshotExcludeSection('p1'), api: api);
      expect(fieldText(t, 'snapshot-exclude-field'), 'generated/**');
      await t.enterText(find.byKey(const ValueKey('snapshot-exclude-field')), 'generated/**\n\n  *.local  \n');
      await t.tap(find.byKey(const ValueKey('snapshot-exclude-save')));
      await t.pumpAndSettle();
      expect(api.excludes.single, ['generated/**', '*.local']);
      expect(find.byKey(const ValueKey('snapshot-exclude-saved')), findsOneWidget);
    });
  });
}

/// The text of a TextField found by key.
String fieldText(WidgetTester t, String key) => t.widget<TextField>(find.byKey(ValueKey(key))).controller!.text;
