import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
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
  testWidgets('an idle cat with running tasks shows a pulsing blue dot', (t) async {
    final (color, pulses) = await _dot(t, 'idle', 2);
    expect(color, C.blue);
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

  testWidgets('no running tasks: no blue, waiting keeps its accent and does not pulse', (t) async {
    final (color, pulses) = await _dot(t, 'waiting', 0);
    expect(color, C.accent);
    expect(pulses, isFalse);
    final (idle, _) = await _dot(t, 'idle', 0);
    expect(idle, C.dim);
  });

  testWidgets('context ring: none at 0 tokens, dim up to 100k, accent above', (t) async {
    Future<Color?> ring(int tokens) async {
      await t.pumpWidget(MaterialApp(home: Scaffold(body: Center(child: StatusDot('idle', contextTokens: tokens)))));
      final finder = find.byKey(const ValueKey('context-ring'));
      if (finder.evaluate().isEmpty) return null;
      return (t.widget<CustomPaint>(finder).painter! as ContextRingPainter).color;
    }

    expect(await ring(0), isNull);
    expect(await ring(45000), C.dim);
    expect(await ring(100000), C.dim);
    expect(await ring(112000), C.accent);
  });

  testWidgets('the ring fraction follows the context size and is clamped', (t) async {
    await t.pumpWidget(MaterialApp(home: Scaffold(body: Center(child: StatusDot('idle', contextTokens: 500000)))));
    final painter = t.widget<CustomPaint>(find.byKey(const ValueKey('context-ring'))).painter! as ContextRingPainter;
    expect(painter.fraction, 1.0);
  });

  testWidgets('the tooltip names the status, context and running tasks', (t) async {
    await t.pumpWidget(MaterialApp(home: Scaffold(body: Center(child: StatusDot('working', contextTokens: 112000, tasksRunning: 1)))));
    expect(t.widget<Tooltip>(find.byType(Tooltip)).message, 'Working · 112k context · tasks running');
  });

  testWidgets('a cat with a 872k window: the ring fills against it, warns only past half of it, and the tooltip shows it', (t) async {
    await t.pumpWidget(MaterialApp(home: Scaffold(body: Center(child: StatusDot('idle', contextTokens: 300000, contextWindow: 872000)))));
    final painter = t.widget<CustomPaint>(find.byKey(const ValueKey('context-ring'))).painter! as ContextRingPainter;
    expect(painter.color, C.dim);
    expect(painter.fraction, closeTo(300000 / 872000, 1e-9));
    expect(t.widget<Tooltip>(find.byType(Tooltip)).message, 'Idle · 300k / 872k context');

    await t.pumpWidget(MaterialApp(home: Scaffold(body: Center(child: StatusDot('idle', contextTokens: 450000, contextWindow: 872000)))));
    final warm = t.widget<CustomPaint>(find.byKey(const ValueKey('context-ring'))).painter! as ContextRingPainter;
    expect(warm.color, C.accent);
  });

  test('contextFraction is the share of the 200k window, clamped to 0..1', () {
    expect(contextFraction(0), 0);
    expect(contextFraction(50000), 0.25);
    expect(contextFraction(400000), 1);
  });

  test('formatTokens: 512, 112k, 1.2M, 1M', () {
    expect(formatTokens(512), '512');
    expect(formatTokens(112000), '112k');
    expect(formatTokens(1200000), '1.2M');
    expect(formatTokens(1000000), '1M');
  });

  test('statusDotTooltip leaves out unknown context and an empty status', () {
    expect(statusDotTooltip(status: 'idle'), 'Idle');
    expect(statusDotTooltip(status: 'done', contextTokens: 45000), 'Done · 45k context');
    expect(statusDotTooltip(status: '', tasksRunning: 2), 'tasks running');
  });

  test('Agent.fromJson reads context_tokens and defaults to 0 when missing', () {
    expect(Agent.fromJson({'id': 'a', 'name': 'x', 'context_tokens': 112000}).contextTokens, 112000);
    expect(Agent.fromJson({'id': 'a', 'name': 'x'}).contextTokens, 0);
  });

  test('a reported context window replaces the 200k default for the fraction, the warn line and the tooltip', () {
    expect(contextFraction(50000, 100000), 0.5);
    expect(contextFraction(50000), 0.25);
    expect(contextWarnTokens(0), 100000);
    expect(contextWarnTokens(872000), 436000);
    expect(statusDotTooltip(status: 'idle', contextTokens: 26000, contextWindow: 200000), 'Idle · 26k / 200k context');
    expect(statusDotTooltip(status: 'idle', contextTokens: 26000), 'Idle · 26k context');
  });

  test('Agent.fromJson reads context_window and defaults to 0 (unknown)', () {
    expect(Agent.fromJson({'id': 'a', 'name': 'x', 'context_window': 872000}).contextWindow, 872000);
    expect(Agent.fromJson({'id': 'a', 'name': 'x'}).contextWindow, 0);
  });
}
