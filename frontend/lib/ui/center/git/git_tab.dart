import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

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
  String? _sel; // commit shown in the details panel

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
        final list = ListView.builder(
          itemCount: rows.length + (graph.commits.length >= _limit && _limit < 1000 ? 1 : 0),
          itemBuilder: (context, i) {
            if (i == rows.length) {
              return Padding(padding: const EdgeInsets.all(8), child: Center(child: TextButton(onPressed: () => setState(() => _limit = (_limit * 2).clamp(200, 1000)), child: const Text('Load more'))));
            }
            final r = rows[i];
            final c = r.commit;
            return InkWell(
              canRequestFocus: false,
              onTap: () => setState(() => _sel = c.id),
              child: Container(
              height: _rowH,
              color: _sel == c.id ? C.panel2 : null,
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
            ));
          },
        );
        return Row(children: [
          Expanded(child: list),
          if (_sel != null)
            SizedBox(
              width: 460,
              child: _CommitPanel(widget.projectId, _sel!, key: ValueKey('commit-$_sel'), onClose: () => setState(() => _sel = null)),
            ),
        ]);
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


/// Details of one commit: message, author, parents, files, and the diff of the clicked file.
class _CommitPanel extends ConsumerStatefulWidget {
  final String projectId, sha;
  final VoidCallback onClose;
  const _CommitPanel(this.projectId, this.sha, {super.key, required this.onClose});
  @override
  ConsumerState<_CommitPanel> createState() => _CommitPanelState();
}

class _CommitPanelState extends ConsumerState<_CommitPanel> {
  late final Future<CommitDetail> _detail = ref.read(apiProvider).commitDetail(widget.projectId, widget.sha);
  Future<CommitDiff>? _diff;
  String? _diffPath;

  void _showDiff(String path) => setState(() {
        _diffPath = path;
        _diff = ref.read(apiProvider).commitDiff(widget.projectId, widget.sha, path: path)..ignore();
      });

  @override
  Widget build(BuildContext context) => Container(
        decoration: const BoxDecoration(border: Border(left: BorderSide(color: C.line))),
        child: FutureBuilder<CommitDetail>(
          future: _detail,
          builder: (context, snap) {
            final err = snap.error;
            final d = snap.data;
            return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Container(
                height: 34,
                padding: const EdgeInsets.only(left: 12),
                decoration: const BoxDecoration(border: Border(bottom: BorderSide(color: C.line))),
                child: Row(children: [
                  Expanded(child: Text(d == null ? 'Commit' : 'Commit ${d.short}', style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13))),
                  TinyIcon(Icons.close, 'Close', widget.onClose),
                ]),
              ),
              if (err != null)
                Padding(padding: const EdgeInsets.all(16), child: Text(apiErrorText(err), style: const TextStyle(color: C.dim)))
              else if (d == null)
                const Expanded(child: Center(child: CircularProgressIndicator(strokeWidth: 2)))
              else
                Expanded(child: _body(d)),
            ]);
          },
        ),
      );

  Widget _body(CommitDetail d) => ListView(padding: const EdgeInsets.all(12), children: [
        SelectableText(d.subject, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 14)),
        if (d.body.trim().isNotEmpty) Padding(padding: const EdgeInsets.only(top: 6), child: SelectableText(d.body.trim(), style: const TextStyle(fontSize: 12.5, color: C.dim))),
        const SizedBox(height: 8),
        Text('${d.author} · ${_date(d.time)}', style: const TextStyle(color: C.dim, fontSize: 12)),
        const SizedBox(height: 4),
        Wrap(spacing: 8, children: [
          const Text('Parents:', style: TextStyle(color: C.dim, fontSize: 12)),
          if (d.parents.isEmpty) const Text('none (root commit)', style: TextStyle(color: C.dim, fontSize: 12)),
          for (final p in d.parents) Text(p.length > 7 ? p.substring(0, 7) : p, style: mono.copyWith(fontSize: 12, color: C.dim)),
        ]),
        if (d.parents.length > 1)
          const Padding(padding: EdgeInsets.only(top: 4), child: Text('Merge commit: changes are shown against the first parent.', style: TextStyle(color: C.warn, fontSize: 12))),
        const SizedBox(height: 8),
        Wrap(spacing: 6, runSpacing: 6, children: [
          OutlinedButton.icon(
            icon: const Icon(Icons.folder_open_outlined, size: 15),
            label: const Text('Browse files at this commit', style: TextStyle(fontSize: 12)),
            onPressed: () {
              ref.read(filesRefProvider(widget.projectId).notifier).set(d.id);
              ref.read(selectionProvider.notifier).go(AppView.projectFiles, id: widget.projectId);
            },
          ),
          OutlinedButton(onPressed: () => _showDiff(''), child: const Text('Whole diff', style: TextStyle(fontSize: 12))),
        ]),
        const Divider(height: 24),
        Text('${d.files.length} file${d.files.length == 1 ? '' : 's'} changed', style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 12)),
        const SizedBox(height: 4),
        for (final f in d.files)
          InkWell(
            canRequestFocus: false,
            onTap: () => _showDiff(f.path),
            child: Container(
              color: _diffPath == f.path ? C.panel2 : null,
              padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 4),
              child: Row(children: [
                _StatusIcon(f.status),
                const SizedBox(width: 6),
                Expanded(child: Text(f.path, style: mono.copyWith(fontSize: 12), overflow: TextOverflow.ellipsis)),
                if (f.binary)
                  const Text('binary', style: TextStyle(color: C.dim, fontSize: 11))
                else ...[
                  Text('+${f.added}', style: const TextStyle(color: C.ok, fontSize: 11)),
                  const SizedBox(width: 6),
                  Text('−${f.removed}', style: const TextStyle(color: C.bad, fontSize: 11)),
                ],
              ]),
            ),
          ),
        if (_diff != null) ...[const Divider(height: 24), _DiffView(_diff!, _diffPath ?? '')],
      ]);
}

class _StatusIcon extends StatelessWidget {
  final String status;
  const _StatusIcon(this.status);
  @override
  Widget build(BuildContext context) {
    final (icon, color) = switch (status) {
      'A' => (Icons.add_box_outlined, C.ok),
      'D' => (Icons.indeterminate_check_box_outlined, C.bad),
      'T' => (Icons.change_circle_outlined, C.warn),
      _ => (Icons.edit_note, C.accent),
    };
    return Tooltip(message: switch (status) { 'A' => 'Added', 'D' => 'Deleted', 'T' => 'Type changed', _ => 'Modified' }, child: Icon(icon, size: 15, color: color));
  }
}

class _DiffView extends StatelessWidget {
  final Future<CommitDiff> diff;
  final String path;
  const _DiffView(this.diff, this.path);
  @override
  Widget build(BuildContext context) => FutureBuilder<CommitDiff>(
        future: diff,
        builder: (context, snap) {
          if (snap.hasError) return Text(apiErrorText(snap.error!), style: const TextStyle(color: C.dim));
          final d = snap.data;
          if (d == null) return const Center(child: Padding(padding: EdgeInsets.all(12), child: CircularProgressIndicator(strokeWidth: 2)));
          final lines = d.unified.split('\n');
          return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Row(children: [
              Expanded(child: Text(path.isEmpty ? 'Whole commit' : path, style: mono.copyWith(fontSize: 11.5, color: C.dim), overflow: TextOverflow.ellipsis)),
              TinyIcon(Icons.copy, 'Copy diff', () => Clipboard.setData(ClipboardData(text: d.unified))),
            ]),
            if (d.truncated) const Text('The diff is cut at 1 MiB.', style: TextStyle(color: C.warn, fontSize: 12)),
            if (d.unified.trim().isEmpty) const Text('No textual changes.', style: TextStyle(color: C.dim, fontSize: 12)),
            Container(
              decoration: BoxDecoration(color: C.code, borderRadius: BorderRadius.circular(6)),
              child: SingleChildScrollView(
                scrollDirection: Axis.horizontal,
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  for (final l in lines)
                    Container(
                      color: diffLineBg(l),
                      padding: const EdgeInsets.symmetric(horizontal: 8),
                      child: Text(l.isEmpty ? ' ' : l, softWrap: false, style: mono.copyWith(fontSize: 12, color: diffLineColor(l))),
                    ),
                ]),
              ),
            ),
          ]);
        },
      );
}

/// Colours for a unified-diff line: added green, removed red, hunk headers accent, file headers dim.
Color diffLineColor(String l) {
  if (l.startsWith('+++') || l.startsWith('---') || l.startsWith('diff ') || l.startsWith('index ')) return C.dim;
  if (l.startsWith('@@')) return C.accent;
  if (l.startsWith('+')) return C.ok;
  if (l.startsWith('-')) return C.bad;
  return C.text;
}

Color? diffLineBg(String l) {
  if (l.startsWith('+++') || l.startsWith('---')) return null;
  if (l.startsWith('+')) return C.ok.withValues(alpha: 0.08);
  if (l.startsWith('-')) return C.bad.withValues(alpha: 0.08);
  return null;
}
