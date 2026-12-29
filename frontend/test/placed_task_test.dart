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
  final worker = <Json>[];
  WorkerSettings workerSaved = const WorkerSettings(enabled: false, projects: ['p1'], heavySlots: 2);
  final excludes = <List<String>>[];
  List<String> excludeSaved = ['generated/**'];

  @override
  Future<List<TaskInfo>> tasks(String agentId) async => tasks0;

  @override
  Future<TaskInfo> retryTask(String id) async {
    retries.add(id);
    if (retryError != null) throw ApiException(retryError!, status: 409);
    return const TaskInfo(id: 'n9', agentId: 'k1', name: 'build', state: 'running', nodeId: 'n2', nodeName: 'lab-box', placement: 'pinned', retryOf: 'u1');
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
      expect(find.text('Retry started as build'), findsOneWidget);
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
    testWidgets('loads the saved settings and saves enable, projects and heavy slots in one PUT', (t) async {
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
      expect(fieldText(t, 'worker-heavy-slots'), '2');
      expect(t.widget<CheckboxListTile>(find.byKey(const ValueKey('worker-project-p1'))).value, isTrue);
      expect(t.widget<CheckboxListTile>(find.byKey(const ValueKey('worker-project-p2'))).value, isFalse);

      await t.tap(find.byKey(const ValueKey('worker-enabled')));
      await t.tap(find.byKey(const ValueKey('worker-project-p2')));
      await t.enterText(find.byKey(const ValueKey('worker-heavy-slots')), '3');
      await t.tap(find.byKey(const ValueKey('worker-save')));
      await t.pumpAndSettle();
      expect(api.worker.single, {
        'enabled': true,
        'projects': ['p1', 'p2'],
        'heavy_slots': 3,
      });
      expect(find.byKey(const ValueKey('worker-saved')), findsOneWidget);
    });

    testWidgets('a heavy slot count out of range is refused here, nothing is saved', (t) async {
      final api = PlacedApi();
      await _pump(
        t,
        const WorkerSettingsForm(),
        api: api,
        extra: [projectsProvider.overrideWith((ref) async => const <Project>[])],
      );
      await t.enterText(find.byKey(const ValueKey('worker-heavy-slots')), '0');
      await t.tap(find.byKey(const ValueKey('worker-save')));
      await t.pumpAndSettle();
      expect(api.worker, isEmpty);
      expect(find.text('Heavy slots must be between 1 and 64.'), findsOneWidget);
      expect(find.byKey(const ValueKey('worker-no-projects')), findsOneWidget);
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
