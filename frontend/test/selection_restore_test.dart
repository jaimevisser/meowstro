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
}
