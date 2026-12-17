import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/center/agent/agent_toys.dart';

void main() {
  final cat = ToyCatalog(const [
    Toy(name: 'whoami', locked: true),
    Toy(name: 'git_commit'),
    Toy(name: 'builtin_shell', builtin: true),
    Toy(name: 'spawn_agent', purrvisorOnly: true),
  ], {'agent': {'git_commit'}});

  Agent agent(Map<String, dynamic> s) => Agent(id: 'a', name: 'a', settings: s);

  test('allow-list: everything unlisted is off, locked stays on, purrvisor-only toys are not offered', () {
    final a = agent({'enabled_toys': ['builtin_shell']});
    expect(disabledToysOf(a, cat), {'git_commit'});
    // saving a new choice keeps it an allow-list
    expect(toySettingsPatch(a, cat, {'builtin_shell'}), {'enabled_toys': ['git_commit']});
    expect(toySettingsPatch(a, cat, {}), {'enabled_toys': ['builtin_shell', 'git_commit']});
  });

  test('empty allow-list means essentials only', () {
    expect(disabledToysOf(agent({'enabled_toys': []}), cat), {'git_commit', 'builtin_shell'});
  });

  test('without an allow-list: own disabled_toys, else Toybox defaults, and saves disabled_toys', () {
    expect(disabledToysOf(agent({'disabled_toys': ['builtin_shell']}), cat), {'builtin_shell'});
    expect(disabledToysOf(agent({}), cat), {'git_commit'});
    expect(toySettingsPatch(agent({}), cat, {'builtin_shell', 'git_commit'}), {'disabled_toys': ['builtin_shell', 'git_commit']});
  });
}
