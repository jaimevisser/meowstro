import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/theme.dart';

const canvasOff = 50000.0; // world origin offset inside the large hit-test box

class DotsPainter extends CustomPainter {
  final Offset pan;
  final double scale;
  DotsPainter(this.pan, this.scale);
  @override
  void paint(Canvas canvas, Size size) {
    canvas.drawRect(Offset.zero & size, Paint()..color = C.bg);
    final step = 24 * scale;
    if (step < 6) return;
    final p = Paint()..color = const Color(0xFF2A2F38);
    for (var x = pan.dx % step; x < size.width; x += step) {
      for (var y = pan.dy % step; y < size.height; y += step) {
        canvas.drawCircle(Offset(x, y), 1, p);
      }
    }
  }

  @override
  bool shouldRepaint(DotsPainter o) => o.pan != pan || o.scale != scale;
}

Offset _edgePoint(Rect r, Offset toward) {
  final c = r.center;
  final d = toward - c;
  if (d == Offset.zero) return c;
  final sx = d.dx == 0 ? double.infinity : (r.width / 2) / d.dx.abs();
  final sy = d.dy == 0 ? double.infinity : (r.height / 2) / d.dy.abs();
  return c + d * math.min(sx, sy);
}

class EdgePainter extends CustomPainter {
  final CanvasData data;
  final String? selected;
  EdgePainter(this.data, this.selected);
  @override
  void paint(Canvas canvas, Size size) {
    final byId = {for (final i in data.items) i.id: i};
    for (final e in data.edges) {
      final a = byId[e.from], b = byId[e.to];
      if (a == null || b == null) continue;
      final ra = Rect.fromLTWH(a.x + canvasOff, a.y + canvasOff, a.w, a.h), rb = Rect.fromLTWH(b.x + canvasOff, b.y + canvasOff, b.w, b.h);
      final p1 = _edgePoint(ra, rb.center), p2 = _edgePoint(rb, ra.center);
      final hot = e.from == selected || e.to == selected;
      final paint = Paint()
        ..color = hot ? C.accent : const Color(0xFF5A6272)
        ..strokeWidth = 2
        ..style = PaintingStyle.stroke;
      canvas.drawLine(p1, p2, paint);
      final ang = math.atan2(p2.dy - p1.dy, p2.dx - p1.dx);
      final arrow = Path()
        ..moveTo(p2.dx, p2.dy)
        ..lineTo(p2.dx - 10 * math.cos(ang - .4), p2.dy - 10 * math.sin(ang - .4))
        ..lineTo(p2.dx - 10 * math.cos(ang + .4), p2.dy - 10 * math.sin(ang + .4))
        ..close();
      canvas.drawPath(arrow, paint..style = PaintingStyle.fill);
      if (e.label.isNotEmpty) {
        final tp = TextPainter(text: TextSpan(text: e.label, style: const TextStyle(color: C.dim, fontSize: 11)), textDirection: TextDirection.ltr)..layout();
        tp.paint(canvas, (p1 + p2) / 2 - Offset(tp.width / 2, tp.height / 2));
      }
    }
  }

  @override
  bool shouldRepaint(EdgePainter o) => true;
}

class CanvasMinimap extends StatelessWidget {
  final List<CanvasItem> items;
  final Offset pan;
  final double scale;
  final Size viewport;
  final void Function(Offset) onPan;
  const CanvasMinimap(this.items, this.pan, this.scale, this.viewport, this.onPan, {super.key});
  @override
  Widget build(BuildContext context) {
    if (items.isEmpty) return const SizedBox.shrink();
    return Container(
      width: 160,
      height: 100,
      decoration: BoxDecoration(color: C.panel.withValues(alpha: .9), border: Border.all(color: C.line), borderRadius: BorderRadius.circular(8)),
      child: CustomPaint(painter: _MiniPainter(items, pan, scale, viewport)),
    );
  }
}

class _MiniPainter extends CustomPainter {
  final List<CanvasItem> items;
  final Offset pan;
  final double scale;
  final Size vp;
  _MiniPainter(this.items, this.pan, this.scale, this.vp);
  @override
  void paint(Canvas canvas, Size size) {
    var l = items.map((i) => i.x).reduce(math.min), t = items.map((i) => i.y).reduce(math.min);
    var r = items.map((i) => i.x + i.w).reduce(math.max), b = items.map((i) => i.y + i.h).reduce(math.max);
    final vl = -pan.dx / scale, vt = -pan.dy / scale;
    l = math.min(l, vl);
    t = math.min(t, vt);
    r = math.max(r, vl + vp.width / scale);
    b = math.max(b, vt + vp.height / scale);
    final s = math.min((size.width - 8) / (r - l), (size.height - 8) / (b - t));
    Offset m(double x, double y) => Offset(4 + (x - l) * s, 4 + (y - t) * s);
    final p = Paint()..color = const Color(0xFF3A4150);
    for (final i in items) {
      canvas.drawRect(Rect.fromPoints(m(i.x, i.y), m(i.x + i.w, i.y + i.h)), p);
    }
    canvas.drawRect(Rect.fromPoints(m(vl, vt), m(vl + vp.width / scale, vt + vp.height / scale)),
        Paint()
          ..color = C.accent
          ..style = PaintingStyle.stroke);
  }

  @override
  bool shouldRepaint(_MiniPainter o) => true;
}
