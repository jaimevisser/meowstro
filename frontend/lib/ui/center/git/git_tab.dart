import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/center/git/commit_panel.dart';
import 'package:meowstro/ui/center/git/graph_layout.dart';
import 'package:meowstro/ui/center/git/ref_chip.dart';
import 'package:meowstro/ui/theme.dart';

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
        final w = graphWidth(rows) * graphLaneWidth + 12;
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
              height: graphRowHeight,
              color: _sel == c.id ? C.panel2 : null,
              child: Row(children: [
                SizedBox(width: w + 8, height: graphRowHeight, child: CustomPaint(painter: GraphPainter(r, c.refs.any((x) => x.name == graph.head)))),
                for (final ref in c.refs) RefChip(ref, emphasised: ref.name == graph.defaultBranch),
                Expanded(child: Text(c.subject, overflow: TextOverflow.ellipsis, style: const TextStyle(fontSize: 13))),
                Text(c.author, style: const TextStyle(color: C.dim, fontSize: 11)),
                const SizedBox(width: 10),
                Text(commitDate(c.time), style: const TextStyle(color: C.dim, fontSize: 11)),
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
              child: CommitPanel(widget.projectId, _sel!, key: ValueKey('commit-$_sel'), onClose: () => setState(() => _sel = null)),
            ),
        ]);
      },
    );
  }
}

final _graphProvider = FutureProvider.autoDispose.family<GitGraph, (String, int)>((ref, k) => ref.watch(apiProvider).gitGraph(k.$1, limit: k.$2));

String commitDate(int ms) {
  final d = DateTime.fromMillisecondsSinceEpoch(ms);
  String two(int n) => n.toString().padLeft(2, '0');
  return '${d.year}-${two(d.month)}-${two(d.day)}';
}
