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

  testWidgets('the Tasks tab opens at the newest task and stays pinned while at the bottom', (t) async {
    List<TaskInfo> many(int n) => [for (var i = 0; i < n; i++) TaskInfo(id: 't$i', agentId: 'k1', name: 'task $i', command: 'cmd $i', state: 'exited', exitCode: 0)];
    await _pumpCat(t, tasks: many(30));
    await t.tap(find.text('Tasks'));
    await t.pump(const Duration(milliseconds: 300));
    final list = find.descendant(of: find.byKey(const ValueKey('tasks-k1')), matching: find.byType(ListView));
    ScrollPosition pos() => t.state<ScrollableState>(find.descendant(of: list, matching: find.byType(Scrollable))).position;
    expect(pos().maxScrollExtent, greaterThan(0));
    expect(pos().pixels, pos().maxScrollExtent);

    ProviderScope.containerOf(t.element(list)).read(_taskSrc.notifier).state = many(31);
    await t.pump(const Duration(milliseconds: 300));
    expect(pos().pixels, pos().maxScrollExtent, reason: 'a new task keeps the list at the bottom');

    pos().jumpTo(0);
    await t.pump(const Duration(milliseconds: 300));
    ProviderScope.containerOf(t.element(list)).read(_taskSrc.notifier).state = many(32);
    await t.pump(const Duration(milliseconds: 300));
    expect(pos().pixels, 0, reason: 'a user scrolled up is not pulled down');
  });

  testWidgets('the settings tab of a Purrvisor has no Parent row', (t) async {
    await _pumpCat(t, kind: 'purrvisor');
    await t.tap(find.text('Settings'));
    await t.pump(const Duration(milliseconds: 300));
    expect(find.text('Parent'), findsNothing);
    expect(find.text('Project'), findsOneWidget);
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
