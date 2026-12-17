import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/git/diff_view.dart';
import 'package:meowstro/ui/center/git/git_tab.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Details of one commit: message, author, parents, files, and the diff of the clicked file.
class CommitPanel extends ConsumerStatefulWidget {
  final String projectId, sha;
  final VoidCallback onClose;
  const CommitPanel(this.projectId, this.sha, {super.key, required this.onClose});
  @override
  ConsumerState<CommitPanel> createState() => _CommitPanelState();
}

class _CommitPanelState extends ConsumerState<CommitPanel> {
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
        Text('${d.author} · ${commitDate(d.time)}', style: const TextStyle(color: C.dim, fontSize: 12)),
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
        if (_diff != null) ...[const Divider(height: 24), DiffView(_diff!, _diffPath ?? '')],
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
