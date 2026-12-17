import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/state/connection.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/chat_view.dart';
import 'package:meowstro/ui/common/widgets.dart';

class _Msgs extends MessagesNotifier {
  _Msgs(super.agentId, this.sent);
  final List<String> sent;
  @override
  Future<MessagesState> build() async => const MessagesState([]);
  @override
  Future<void> send(String text, {List<String> attachments = const []}) async => sent.add('$agentId:$text');
}

Widget _scope(List<Agent> agents, List<String> sent, Widget child, {List<Project> projects = const []}) => ProviderScope(
  overrides: [
    apiProvider.overrideWithValue(ApiClient('http://127.0.0.1:1', 'x')),
    agentsProvider.overrideWith((_) => agents),
    feedProvider.overrideWith((_) => const <FeedItem>[]),
    tasksProvider.overrideWith((ref, id) => const <TaskInfo>[]),
    commandsProvider.overrideWith((ref, id) => const <Command>[]),
    toysProvider.overrideWith((_) => const ToyCatalog([], {})),
    accountsProvider.overrideWith((_) => const <Account>[]),
    projectsProvider.overrideWith((_) => projects),
    nodesProvider.overrideWith((_) => const <MNode>[]),
    for (final a in agents) messagesProvider(a.id).overrideWith(() => _Msgs(a.id, sent)),
  ],
  child: MaterialApp(home: Scaffold(body: child)),
);

class _Host extends StatefulWidget {
  const _Host();
  @override
  State<_Host> createState() => _HostState();
}

class _HostState extends State<_Host> {
  String view = 'a'; // 'a', 'b' or 'project'
  @override
  Widget build(BuildContext context) => Column(
    children: [
      Row(
        children: [
          for (final v in ['a', 'b', 'project']) TextButton(onPressed: () => setState(() => view = v), child: Text('go $v')),
        ],
      ),
      Expanded(child: view == 'project' ? const Center(child: Text('project view')) : ChatView(view)),
    ],
  );
}

void main() {
  void bigView(WidgetTester t) {
    t.view.physicalSize = const Size(1400, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
  }

  String field(WidgetTester t) => t.widget<TextField>(find.byType(TextField)).controller!.text;

  testWidgets('an unsent message stays in its chat across chat and project switches; sending clears it', (t) async {
    bigView(t);
    final sent = <String>[];
    await t.pumpWidget(_scope(const [Agent(id: 'a', name: 'Anna'), Agent(id: 'b', name: 'Bob')], sent, const _Host()));
    await t.pumpAndSettle();
    await t.enterText(find.byType(TextField), 'draft for Anna');
    await t.tap(find.text('go b'));
    await t.pumpAndSettle();
    expect(field(t), '');
    await t.enterText(find.byType(TextField), '/he');
    await t.pump();
    expect(find.byKey(const ValueKey('composer-popup')), findsOneWidget);
    await t.tap(find.text('go project'));
    await t.pumpAndSettle();
    await t.tap(find.text('go a'));
    await t.pumpAndSettle();
    expect(field(t), 'draft for Anna');
    // restored with the cursor at the end
    expect(t.widget<TextField>(find.byType(TextField)).controller!.selection, const TextSelection.collapsed(offset: 14));
    await t.tap(find.text('go b'));
    await t.pumpAndSettle();
    expect(field(t), '/he');
    await t.tap(find.text('go a'));
    await t.pumpAndSettle();
    await t.tap(find.byTooltip('Send'));
    await t.pumpAndSettle();
    expect(sent, ['a:draft for Anna']);
    expect(field(t), '');
    await t.tap(find.text('go b'));
    await t.pumpAndSettle();
    await t.tap(find.text('go a'));
    await t.pumpAndSettle();
    expect(field(t), '');
    await t.tap(find.text('go b'));
    await t.pumpAndSettle();
    expect(field(t), '/he'); // B's draft is untouched
  });

  Future<ProviderContainer> openChat(WidgetTester t, List<Agent> agents, String id) async {
    bigView(t);
    await t.pumpWidget(
      _scope(
        agents,
        [],
        ChatView(id),
        projects: const [Project(id: 'p1', name: 'Alpha')],
      ),
    );
    await t.pumpAndSettle();
    return ProviderScope.containerOf(t.element(find.byType(ChatView)));
  }

  testWidgets('chat header shows project and parent; clicking the parent opens it', (t) async {
    final c = await openChat(t, const [Agent(id: 'pv', name: 'Boss', kind: 'purrvisor'), Agent(id: 'k', name: 'Kit', projectId: 'p1', parentId: 'pv', branch: 'feat/x', worktreePath: '/w/x')], 'k');
    expect(find.text('Alpha'), findsOneWidget);
    expect(find.text('↳ Boss'), findsOneWidget); // fallback: looked up by parent_id
    await t.tap(find.byKey(const ValueKey('parent-link')));
    await t.pumpAndSettle();
    final sel = c.read(selectionProvider);
    expect((sel.view, sel.id), (AppView.agent, 'pv'));
    expect(find.text('feat/x'), findsOneWidget); // branch stays visible, worktree is its tooltip
  });

  testWidgets('parent_name wins and works when the parent is not in the list', (t) async {
    await openChat(t, const [Agent(id: 'k', name: 'Kit', parentId: 'gone', parentName: 'Retired Boss')], 'k');
    expect(find.text('↳ Retired Boss'), findsOneWidget);
  });

  testWidgets('no parent: nothing shown', (t) async {
    await openChat(t, const [Agent(id: 'k', name: 'Kit')], 'k');
    expect(find.byKey(const ValueKey('parent-link')), findsNothing);
    expect(find.textContaining('↳'), findsNothing);
  });

  test('parentLabel and sidebar subtitle', () {
    const boss = Agent(id: 'pv', name: 'Boss', kind: 'purrvisor');
    const projects = {'p1': Project(id: 'p1', name: 'Alpha')};
    expect(parentLabel(const Agent(id: 'k', name: 'K', parentId: 'pv'), [boss]), 'Boss');
    expect(parentLabel(const Agent(id: 'k', name: 'K', parentId: 'pv', parentName: 'Old'), [boss]), 'Old');
    expect(parentLabel(const Agent(id: 'k', name: 'K', parentId: 'zz'), [boss]), '');
    expect(parentLabel(const Agent(id: 'k', name: 'K'), [boss]), '');
    expect(agentSub(const Agent(id: 'k', name: 'K', projectId: 'p1', parentId: 'pv', branch: 'b'), projects, [boss]), 'Alpha · ↳ Boss');
    expect(agentSub(const Agent(id: 'k', name: 'K', projectId: 'p1', branch: 'b'), projects), 'Alpha');
  });

  test('Agent.fromJson tolerates a missing parent_name', () {
    expect(Agent.fromJson({'id': 'k', 'name': 'K', 'parent_id': 'pv'}).parentName, '');
    expect(Agent.fromJson({'id': 'k', 'name': 'K', 'parent_name': 'Boss'}).parentName, 'Boss');
  });
}
