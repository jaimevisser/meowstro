import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:shared_preferences/shared_preferences.dart';

const _acct = Account(id: 'ac1', provider: 'claude', label: 'HTI');
final _project = Project(id: 'p1', name: 'meow');
final _pv = Agent(id: 'pv1', name: 'Whiskers', kind: 'purrvisor');
final _kitten = Agent(id: 'k1', name: 'Biscuit');

ProviderContainer _container({List<Account> accounts = const [_acct], List<Project>? projects, List<Agent>? agents}) {
  final c = ProviderContainer(overrides: [
    accountsProvider.overrideWith((_) => accounts),
    projectsProvider.overrideWith((_) => projects ?? [_project]),
    agentsProvider.overrideWith((_) => agents ?? [_pv, _kitten]),
  ]);
  addTearDown(c.dispose);
  return c;
}

Future<void> _settle() => Future<void>.delayed(const Duration(milliseconds: 50));

void main() {
  test('reopens the agent the user left on', () async {
    SharedPreferences.setMockInitialValues({'last_view': 'agent', 'last_id': 'k1'});
    final c = _container();
    expect(c.read(selectionProvider).view, AppView.empty);
    await _settle();
    expect(c.read(selectionProvider).view, AppView.agent);
    expect(c.read(selectionProvider).id, 'k1');
  });

  test('remembers navigation, but not one-off forms', () async {
    SharedPreferences.setMockInitialValues({});
    final c = _container();
    c.read(selectionProvider.notifier).go(AppView.project, id: 'p1');
    await _settle();
    c.read(selectionProvider.notifier).go(AppView.addProject);
    await _settle();
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getString('last_view'), 'project');
    expect(prefs.getString('last_id'), 'p1');
  });

  test('first-run steps unfinished: the welcome steps stay', () async {
    SharedPreferences.setMockInitialValues({'last_view': 'settings', 'last_id': ''});
    final c = _container(agents: [_kitten]); // no Purrvisor yet
    c.read(selectionProvider);
    await _settle();
    expect(c.read(selectionProvider).view, AppView.empty);
  });

  test('a remembered project or agent that is gone falls back to the empty state', () async {
    SharedPreferences.setMockInitialValues({'last_view': 'project', 'last_id': 'deleted'});
    final c = _container();
    c.read(selectionProvider);
    await _settle();
    expect(c.read(selectionProvider).view, AppView.empty);
  });

  test('does not override what the user already picked', () async {
    SharedPreferences.setMockInitialValues({'last_view': 'agent', 'last_id': 'k1'});
    final c = _container();
    c.read(selectionProvider.notifier).go(AppView.purrs);
    await _settle();
    expect(c.read(selectionProvider).view, AppView.purrs);
  });

  test('each project reopens on the tab last open in it', () async {
    SharedPreferences.setMockInitialValues({});
    final c = _container();
    final nav = c.read(selectionProvider.notifier);
    await nav.openProject('p1');
    expect(c.read(selectionProvider).view, AppView.project); // first time: Canvas
    nav.go(AppView.projectBacklog, id: 'p1');
    await nav.openProject('p2');
    expect(c.read(selectionProvider).view, AppView.project);
    nav.go(AppView.projectGit, id: 'p2');
    await nav.openProject('p1');
    expect(c.read(selectionProvider).view, AppView.projectBacklog);
    expect(c.read(selectionProvider).id, 'p1');
    await nav.openProject('p2');
    expect(c.read(selectionProvider).view, AppView.projectGit);
  });

  test('a saved tab is used after a restart; an unknown one falls back to Canvas', () async {
    SharedPreferences.setMockInitialValues({'project_tab_p1': 'projectLogs', 'project_tab_p2': 'gone'});
    final c = _container();
    final nav = c.read(selectionProvider.notifier);
    await nav.openProject('p1');
    expect(c.read(selectionProvider).view, AppView.projectLogs);
    await nav.openProject('p2');
    expect(c.read(selectionProvider).view, AppView.project);
    await _settle();
    expect((await SharedPreferences.getInstance()).getString('project_tab_p1'), 'projectLogs');
  });
}
