import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_riverpod/legacy.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/agent_shell.dart';
import 'package:meowstro/ui/settings/purrvisor_form.dart';

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
}

class _Msgs extends MessagesNotifier {
  _Msgs(super.agentId);
  @override
  Future<MessagesState> build() async => const MessagesState([]);
}

final _taskSrc = StateProvider<List<TaskInfo>>((_) => const [
      TaskInfo(id: 't1', agentId: 'k1', name: 'tests', command: 'go test ./...', state: 'running'),
      TaskInfo(id: 't2', agentId: 'k1', name: 'lint', command: 'golangci-lint run', state: 'exited', exitCode: 0),
    ]);

Future<void> _pumpCat(WidgetTester t, {int tasksRunning = 0, String kind = 'agent', List<TaskInfo>? tasks}) async {
  t.view.physicalSize = const Size(1200, 800);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(_Api()),
      agentsProvider.overrideWith((_) => [Agent(id: 'k1', name: 'Biscuit', kind: kind, tasksRunning: tasksRunning)]),
      _taskSrc.overrideWith((_) => tasks ?? const [
            TaskInfo(id: 't1', agentId: 'k1', name: 'tests', command: 'go test ./...', state: 'running'),
            TaskInfo(id: 't2', agentId: 'k1', name: 'lint', command: 'golangci-lint run', state: 'exited', exitCode: 0),
          ]),
      tasksProvider.overrideWith((ref, id) => ref.watch(_taskSrc)),
      messagesProvider('k1').overrideWith(() => _Msgs('k1')),
      feedProvider.overrideWith((_) => const <FeedItem>[]),
      commandsProvider.overrideWith((ref, id) => const <Command>[]),
      toysProvider.overrideWith((_) => const ToyCatalog([], {})),
      mcpServersProvider.overrideWith((_) => const <McpServer>[]),
      accountsProvider.overrideWith((_) => const <Account>[]),
      projectsProvider.overrideWith((_) => const <Project>[]),
      nodesProvider.overrideWith((_) => const <MNode>[]),
      providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
    ],
    child: const MaterialApp(home: Scaffold(body: AgentShell('k1'))),
  ));
  // fixed pumps: a running task's dot pulses forever, so pumpAndSettle would never return
  await t.pump(const Duration(milliseconds: 300));
}

void main() {
  testWidgets('tasks live in a Tasks tab with a running count; the header has no task chips', (t) async {
    await _pumpCat(t, tasksRunning: 1);
    expect(find.text('tests'), findsNothing, reason: 'the header no longer lists tasks');
    expect(find.byKey(const ValueKey('tab-badge')), findsOneWidget);
    expect(find.descendant(of: find.byKey(const ValueKey('tab-badge')), matching: find.text('1')), findsOneWidget);

    await t.tap(find.text('Tasks'));
    await t.pump(const Duration(milliseconds: 300));
    expect(find.text('tests'), findsOneWidget);
    expect(find.text('lint'), findsOneWidget);
    expect(find.text('Kill'), findsOneWidget, reason: 'only the running task can be killed');
  });

  testWidgets('no badge when no task is running', (t) async {
    await _pumpCat(t);
    expect(find.byKey(const ValueKey('tab-badge')), findsNothing);
  });

  testWidgets('the Tasks tab lists the newest task on top', (t) async {
    await _pumpCat(t); // the API order is oldest first: tests (t1), then lint (t2)
    await t.tap(find.text('Tasks'));
    await t.pump(const Duration(milliseconds: 300));
    double top(String id) => t.getTopLeft(find.byKey(ValueKey('task-$id'))).dy;
    expect(top('t2'), lessThan(top('t1')), reason: 'the most recent task is first');

    ProviderScope.containerOf(t.element(find.byKey(const ValueKey('tasks-k1')))).read(_taskSrc.notifier).state = const [
      TaskInfo(id: 't1', agentId: 'k1', name: 'tests', command: 'go test ./...', state: 'running'),
      TaskInfo(id: 't2', agentId: 'k1', name: 'lint', command: 'golangci-lint run', state: 'exited', exitCode: 0),
      TaskInfo(id: 't3', agentId: 'k1', name: 'build', command: 'make', state: 'running'),
    ];
    await t.pump(const Duration(milliseconds: 300));
    expect(top('t3'), lessThan(top('t2')), reason: 'a new task shows up on top');
  });

  testWidgets('the settings tab of a Purrvisor has no Parent row', (t) async {
    await _pumpCat(t, kind: 'purrvisor');
    await t.tap(find.text('Settings'));
    await t.pump(const Duration(milliseconds: 300));
    expect(find.text('Parent'), findsNothing);
    expect(find.text('Project'), findsNothing, reason: 'a Purrvisor has no single project');
  });

  testWidgets('Settings is a tab on the cat page that shows the cat settings form', (t) async {
    await _pumpCat(t);
    expect(find.byType(PurrvisorFormScreen), findsNothing);
    await t.tap(find.text('Settings'));
    await t.pump(const Duration(milliseconds: 300));
    expect(find.byType(PurrvisorFormScreen), findsOneWidget);
    expect(find.textContaining('Kitten settings'), findsNothing, reason: 'the cat tab already names the cat: no page header');
    expect(find.text('Parent'), findsOneWidget, reason: 'a kitten has a parent row');
  });
}
