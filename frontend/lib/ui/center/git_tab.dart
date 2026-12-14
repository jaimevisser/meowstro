import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../api/api_client.dart';
import '../../models/models.dart';
import '../../state/connection.dart';
import '../theme.dart';

const _laneW = 14.0, _rowH = 30.0;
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

class _GraphPainter extends CustomPainter {
  final GraphRow row;
  final bool head;
  _GraphPainter(this.row, this.head);

  double _x(int lane) => 8 + lane * _laneW;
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
  bool shouldRepaint(_GraphPainter old) => old.row != row || old.head != head;
}

class GitTab extends ConsumerStatefulWidget {
  final String projectId;
  const GitTab(this.projectId, {super.key});
  @override
  ConsumerState<GitTab> createState() => _GitTabState();
}

class _GitTabState extends ConsumerState<GitTab> {
  int _limit = 200;

  @override
  Widget build(BuildContext context) {
    final g = ref.watch(_graphProvider((widget.projectId, _limit)));
    return g.when(
      loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
      error: (e, _) => Center(
        child: Padding(
          padding: const EdgeInsets.all(20),
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Text(apiErrorText(e), textAlign: TextAlign.center, style: const TextStyle(color: C.dim)),
            TextButton(onPressed: () => ref.invalidate(_graphProvider((widget.projectId, _limit))), child: const Text('Retry')),
          ]),
        ),
      ),
      data: (graph) {
        if (graph.commits.isEmpty) return const Center(child: Text('No commits yet.', style: TextStyle(color: C.dim)));
        final rows = layoutGraph(graph.commits);
        final w = graphWidth(rows) * _laneW + 12;
        return ListView.builder(
          itemCount: rows.length + (graph.commits.length >= _limit && _limit < 1000 ? 1 : 0),
          itemBuilder: (context, i) {
            if (i == rows.length) {
              return Padding(padding: const EdgeInsets.all(8), child: Center(child: TextButton(onPressed: () => setState(() => _limit = (_limit * 2).clamp(200, 1000)), child: const Text('Load more'))));
            }
            final r = rows[i];
            final c = r.commit;
            return SizedBox(
              height: _rowH,
              child: Row(children: [
                SizedBox(width: w + 8, height: _rowH, child: CustomPaint(painter: _GraphPainter(r, c.refs.any((x) => x.name == graph.head)))),
                for (final ref in c.refs) _RefChip(ref, emphasised: ref.name == graph.defaultBranch),
                Expanded(child: Text(c.subject, overflow: TextOverflow.ellipsis, style: const TextStyle(fontSize: 13))),
                Text(c.author, style: const TextStyle(color: C.dim, fontSize: 11)),
                const SizedBox(width: 10),
                Text(_date(c.time), style: const TextStyle(color: C.dim, fontSize: 11)),
                const SizedBox(width: 10),
                Text(c.short, style: mono.copyWith(fontSize: 11, color: C.dim)),
                const SizedBox(width: 12),
              ]),
            );
          },
        );
      },
    );
  }
}

final _graphProvider = FutureProvider.autoDispose.family<GitGraph, (String, int)>((ref, k) => ref.watch(apiProvider).gitGraph(k.$1, limit: k.$2));

String _date(int ms) {
  final d = DateTime.fromMillisecondsSinceEpoch(ms);
  String two(int n) => n.toString().padLeft(2, '0');
  return '${d.year}-${two(d.month)}-${two(d.day)}';
}

class _RefChip extends StatelessWidget {
  final GitRef ref;
  final bool emphasised;
  const _RefChip(this.ref, {required this.emphasised});
  @override
  Widget build(BuildContext context) {
    final tag = ref.type == 'tag';
    final color = tag ? C.warn : (emphasised ? C.accent : C.dim);
    return Container(
      margin: const EdgeInsets.only(right: 6),
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
      decoration: BoxDecoration(
        color: emphasised && !tag ? color.withValues(alpha: 0.18) : null,
        border: Border.all(color: color.withValues(alpha: 0.7)),
        borderRadius: BorderRadius.circular(tag ? 3 : 9),
      ),
      child: Row(mainAxisSize: MainAxisSize.min, children: [
        Icon(tag ? Icons.sell_outlined : Icons.call_split, size: 10, color: color),
        const SizedBox(width: 3),
        Text(ref.name, style: TextStyle(fontSize: 10.5, color: color, fontWeight: emphasised ? FontWeight.w600 : FontWeight.w400)),
      ]),
    );
  }
}
