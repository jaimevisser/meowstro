import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/composer_logic.dart';

void main() {
  test('slash filtering: prefix first, scope aware, ignores args', () {
    final all = fallbackCommands;
    expect(filterCommands(all, '/').length, greaterThan(10));
    final st = filterCommands(all, '/st').map((c) => c.bare).toList();
    expect(st.first, 'status');
    expect(st, contains('stop'));
    expect(filterCommands(all, '/sp', kind: 'purrvisor').map((c) => c.bare), contains('spawn'));
    expect(filterCommands(all, '/sp', kind: 'agent').map((c) => c.bare), isNot(contains('spawn')));
    expect(filterCommands(all, '/diff', kind: 'purrvisor'), isEmpty);
    expect(filterCommands(all, '/status now'), isEmpty);
    expect(filterCommands(all, 'hello'), isEmpty);
    // substring matches rank after prefix matches
    final m = filterCommands(all, '/co').map((c) => c.bare).toList();
    expect(m.indexOf('compact'), lessThan(m.indexOf('account')));
  });

  test('commands from API may include the slash', () {
    final cs = [const Command(name: '/help'), const Command(name: 'stop')];
    expect(filterCommands(cs, '/h').single.bare, 'help');
    expect(filterCommands(cs, '/s').single.bare, 'stop');
  });

  test('mentions', () {
    final ms = mentionSuggestions('look at @ag', agents: const [Agent(id: '1', name: 'Biscuit')]);
    expect(ms.single.insert, '@agent Biscuit ');
    expect(applyMention('look at @ag', ms.single), 'look at @agent Biscuit ');
    expect(mentionSuggestions('no mention here'), isEmpty);
    expect(mentionSuggestions('@f').first.label, '@file <path>');
  });
}
