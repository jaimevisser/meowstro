import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

/// The context window the status ring is measured against when the cat does not report its own.
const kContextWindowTokens = 200000;

/// The window a cat's ring uses: its reported `context_window`, or the default when unknown (0).
int effectiveContextWindow(int reported) => reported > 0 ? reported : kContextWindowTokens;

/// Above half the window the ring turns accent.
int contextWarnTokens(int window) => effectiveContextWindow(window) ~/ 2;

/// Share of the context window in use, 0..1.
double contextFraction(int tokens, [int window = 0]) => (tokens / effectiveContextWindow(window)).clamp(0.0, 1.0).toDouble();

/// Draws the context ring: a faint track with the used share as an arc from the top.
class ContextRingPainter extends CustomPainter {
  final double fraction;
  final Color color;
  const ContextRingPainter(this.fraction, this.color);
  static const stroke = 2.0;
  @override
  void paint(Canvas canvas, Size size) {
    final center = size.center(Offset.zero);
    final radius = (size.shortestSide - stroke) / 2;
    canvas.drawCircle(
        center,
        radius,
        Paint()
          ..style = PaintingStyle.stroke
          ..strokeWidth = stroke
          ..color = C.dim.withValues(alpha: .25));
    canvas.drawArc(
        Rect.fromCircle(center: center, radius: radius),
        -math.pi / 2,
        2 * math.pi * fraction,
        false,
        Paint()
          ..style = PaintingStyle.stroke
          ..strokeWidth = stroke
          ..strokeCap = StrokeCap.round
          ..color = color);
  }

  @override
  bool shouldRepaint(ContextRingPainter old) => old.fraction != fraction || old.color != color;
}
