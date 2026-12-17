import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/theme.dart';

const graphLaneWidth = 14.0, graphRowHeight = 30.0;
const _laneColors = [Color(0xFF7AA2F7), Color(0xFFE0AF68), Color(0xFF9ECE6A), Color(0xFFBB9AF7), Color(0xFF7DCFFF), Color(0xFFF7768E), Color(0xFFFF9E64), Color(0xFF73DACA)];

/// One commit row with the lane state above and below it, enough to draw its piece of the metro lines.
class GraphRow {
  final GitCommit commit;
  final int lane;
  final List<String?> top, bottom;
  const GraphRow(this.commit, this.lane, this.top, this.bottom);
}

/// Assigns lanes in one pass: commits come newest first and a parent always comes after its children.
/// A lane holds the id of the commit it is waiting for. The first parent continues the commit's lane, further parents
/// (merges) join an existing lane or open a new one.
List<GraphRow> layoutGraph(List<GitCommit> commits) {
  final lanes = <String?>[];
  final rows = <GraphRow>[];
  for (final c in commits) {
    final top = List<String?>.of(lanes);
    var li = lanes.indexOf(c.id);
    if (li < 0) {
      li = lanes.indexOf(null);
      if (li < 0) {
        lanes.add(null);
        li = lanes.length - 1;
      }
    }
    for (var k = 0; k < lanes.length; k++) {
      if (lanes[k] == c.id) lanes[k] = null;
    }
    for (var i = 0; i < c.parents.length; i++) {
      final p = c.parents[i];
      if (lanes.contains(p)) continue;
      var slot = i == 0 ? li : lanes.indexOf(null);
      if (slot < 0) {
        lanes.add(null);
        slot = lanes.length - 1;
      }
      lanes[slot] = p;
    }
    while (lanes.isNotEmpty && lanes.last == null) {
      lanes.removeLast();
    }
    rows.add(GraphRow(c, li, top, List<String?>.of(lanes)));
  }
  return rows;
}

int graphWidth(List<GraphRow> rows) {
  var w = 1;
  for (final r in rows) {
    for (final n in [r.top.length, r.bottom.length, r.lane + 1]) {
      if (n > w) w = n;
    }
  }
  return w;
}

class GraphPainter extends CustomPainter {
  final GraphRow row;
  final bool head;
  GraphPainter(this.row, this.head);

  double _x(int lane) => 8 + lane * graphLaneWidth;
  Color _c(int lane) => _laneColors[lane % _laneColors.length];

  @override
  void paint(Canvas canvas, Size size) {
    final mid = size.height / 2;
    Paint line(int lane) => Paint()
      ..color = _c(lane)
      ..strokeWidth = 2
      ..style = PaintingStyle.stroke
      ..strokeCap = StrokeCap.round;
    void seg(int fromLane, double fromY, int toLane, double toY, int colorLane) {
      canvas.drawLine(Offset(_x(fromLane), fromY), Offset(_x(toLane), toY), line(colorLane));
    }

    final r = row;
    for (var k = 0; k < r.top.length; k++) {
      final id = r.top[k];
      if (id == null) continue;
      if (id == r.commit.id) {
        seg(k, 0, r.lane, mid, k); // a child's line arrives here (several for a merge point)
      } else if (k < r.bottom.length && r.bottom[k] == id) {
        seg(k, 0, k, size.height, k); // passes by
      }
    }
    for (final p in r.commit.parents) {
      final k = r.bottom.indexOf(p);
      if (k >= 0) seg(r.lane, mid, k, size.height, k); // towards a parent
    }
    final dot = Offset(_x(r.lane), mid);
    canvas.drawCircle(dot, head ? 5.5 : 4.5, Paint()..color = C.bg);
    canvas.drawCircle(dot, head ? 4.5 : 3.5, Paint()..color = _c(r.lane));
  }

  @override
  bool shouldRepaint(GraphPainter old) => old.row != row || old.head != head;
}
