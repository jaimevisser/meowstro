import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/kitten_activity.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

Agent _a(String id, {String parent = '', String status = 'idle', int tasks = 0}) =>
    Agent(id: id, name: 'n-$id', kind: parent.isEmpty ? 'purrvisor' : 'agent', parentId: parent, status: status, tasksRunning: tasks);

Future<Color> _color(WidgetTester t, StatusDot d) async {
  await t.pumpWidget(MaterialApp(home: Scaffold(body: Center(child: d))));
  final c = t.widget<Container>(find.descendant(of: find.byType(StatusDot), matching: find.byType(Container)).first);
  return (c.decoration! as BoxDecoration).color!;
}

void main() {
  group('activeKittens', () {
    test('lists non-idle children, ignores idle/done/retired/archived and other parents', () {
      final all = [
        _a('p'),
        _a('w', parent: 'p', status: 'working'),
        _a('q', parent: 'p', status: 'waiting'),
        _a('i', parent: 'p'),
        _a('d', parent: 'p', status: 'done'),
        _a('r', parent: 'p', status: 'retired'),
        _a('x', parent: 'p', status: 'archived'),
        _a('o', parent: 'other', status: 'working'),
      ];
      expect(activeKittens('p', all), ['n-w', 'n-q']);
    });
    test('works on the full list, so a kitten the tree filters out still counts', () {
      final all = [_a('p'), _a('hidden', parent: 'p', status: 'working')];
      expect(activeKittens('p', all), ['n-hidden']);
    });
    test('an idle kitten with a running task is active', () {
      expect(activeKittens('p', [_a('k', parent: 'p', tasks: 1)]), ['n-k']);
    });
  });

  group('showsKittenActive priority', () {
    const k = ['a'];
    test('plain idle with an active kitten is pink', () => expect(showsKittenActive(status: 'idle', activeKittens: k), isTrue));
    test('no active kitten is not pink', () => expect(showsKittenActive(status: 'idle'), isFalse));
    for (final s in ['working', 'waiting', 'failed', 'done']) {
      test('$s beats pink', () => expect(showsKittenActive(status: s, activeKittens: k), isFalse));
    }
    test('running tasks beat pink', () => expect(showsKittenActive(status: 'idle', tasksRunning: 1, activeKittens: k), isFalse));
    test('a high context does not hide pink (the ring is separate)', () => expect(showsKittenActive(status: 'idle', activeKittens: k), isTrue));
  });

  test('tooltip names one kitten or counts several', () {
    expect(statusDotTooltip(status: 'idle', activeKittens: ['Pixel']), 'Idle · kitten working: Pixel');
    expect(statusDotTooltip(status: 'idle', activeKittens: ['a', 'b']), 'Idle · 2 kittens active');
  });

  testWidgets('dot is pink for an idle Purrvisor with an active kitten', (t) async {
    expect(await _color(t, const StatusDot('idle', activeKittens: ['Pixel'])), C.pink);
  });
  testWidgets('dot stays grey without active kittens', (t) async {
    expect(await _color(t, const StatusDot('idle')), C.dim);
  });
  testWidgets('working keeps green and blue tasks keep blue over pink', (t) async {
    expect(await _color(t, const StatusDot('working', activeKittens: ['Pixel'])), C.ok);
    expect(await _color(t, const StatusDot('idle', tasksRunning: 1, activeKittens: ['Pixel'])), C.blue);
  });

  group('compacting ring', () {
    testWidgets('spins only while a working cat compacts', (t) async {
      Future<void> pump(bool compacting, String status) => t.pumpWidget(MaterialApp(home: Scaffold(body: Center(child: StatusDot(status, contextTokens: 50000, compacting: compacting)))));
      await pump(false, 'working');
      expect(find.byKey(const ValueKey('ring-spin')), findsNothing);
      await pump(true, 'working');
      expect(find.byKey(const ValueKey('ring-spin')), findsOneWidget);
      await pump(true, 'idle');
      expect(find.byKey(const ValueKey('ring-spin')), findsNothing);
    });
  });
}
