import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

Future<(Color, bool)> _dot(WidgetTester t, String status, int tasks) async {
  await t.pumpWidget(MaterialApp(home: Scaffold(body: Center(child: StatusDot(status, tasksRunning: tasks)))));
  final container = t.widget<Container>(find.descendant(of: find.byType(StatusDot), matching: find.byType(Container)).first);
  final color = (container.decoration! as BoxDecoration).color!;
  final pulses = find.descendant(of: find.byType(StatusDot), matching: find.byType(FadeTransition)).evaluate().isNotEmpty;
  return (color, pulses);
}

void main() {
  testWidgets('an idle cat with running tasks shows a pulsing teal dot', (t) async {
    final (color, pulses) = await _dot(t, 'idle', 2);
    expect(color, C.teal);
    expect(pulses, isTrue);
  });

  testWidgets('a working cat with tasks keeps its green pulse', (t) async {
    final (color, pulses) = await _dot(t, 'working', 2);
    expect(color, C.ok);
    expect(pulses, isTrue);
  });

  testWidgets('a failed cat with tasks stays red', (t) async {
    final (color, _) = await _dot(t, 'failed', 1);
    expect(color, C.bad);
  });

  testWidgets('no running tasks: no teal, waiting keeps its accent and does not pulse', (t) async {
    final (color, pulses) = await _dot(t, 'waiting', 0);
    expect(color, C.accent);
    expect(pulses, isFalse);
    final (idle, _) = await _dot(t, 'idle', 0);
    expect(idle, C.dim);
  });
}
