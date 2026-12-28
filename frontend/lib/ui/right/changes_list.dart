import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/changes_logic.dart';
import 'package:meowstro/ui/theme.dart';

/// The right pane's file list: "All" (the net diff), then the two groups, Uncommitted and Committed, not merged.
/// An older backend sends no groups: then one list, as before (all of it is the net layer).
class ChangesList extends StatelessWidget {
  final ChangeSet changes;
  final String selectedPath, selectedLayer;
  final void Function(String path, String layer) onPick;
  const ChangesList({super.key, required this.changes, required this.selectedPath, required this.selectedLayer, required this.onPick});

  @override
  Widget build(BuildContext context) {
    final cs = changes;
    final all = cs.files.length;
    return Container(
      constraints: const BoxConstraints(maxHeight: 220),
      decoration: const BoxDecoration(border: Border(bottom: BorderSide(color: C.line))),
      child: ListView(shrinkWrap: true, children: [
        _Row(
          key: const ValueKey('changes-all'),
          label: cs.hasGroups ? 'All changes (${fileCount(all)})' : 'All files ($all)',
          selected: selectedPath.isEmpty,
          onTap: () => onPick('', 'all'),
        ),
        if (!cs.hasGroups)
          for (final f in cs.files) _file(f, 'all'),
        if (cs.hasGroups) ...[
          if (cs.uncommittedFiles.isNotEmpty) ...[
            _Header(key: const ValueKey('group-uncommitted'), title: uncommittedGroupTitle, count: cs.uncommittedFiles.length),
            for (final f in cs.uncommittedFiles) _file(f, 'uncommitted'),
          ],
          if (cs.committedFiles.isNotEmpty) ...[
            _Header(key: const ValueKey('group-committed'), title: committedGroupTitle, count: cs.committedFiles.length),
            for (final f in cs.committedFiles) _file(f, 'committed'),
          ],
        ],
      ]),
    );
  }

  Widget _file(FileChange f, String layer) => _Row(
        key: ValueKey('file-$layer-${f.path}'),
        selected: f.path == selectedPath && layer == selectedLayer,
        onTap: () => onPick(f.path, layer),
        status: f.status,
        path: f.path,
        added: f.added,
        removed: f.removed,
      );
}

class _Header extends StatelessWidget {
  final String title;
  final int count;
  const _Header({super.key, required this.title, required this.count});
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.fromLTRB(12, 8, 12, 2),
        child: Text('$title · ${fileCount(count)}', style: const TextStyle(color: C.dim, fontSize: 11.5, fontWeight: FontWeight.w600)),
      );
}

class _Row extends StatelessWidget {
  final String label;
  final String? path, status;
  final int added, removed;
  final bool selected;
  final VoidCallback onTap;
  const _Row({super.key, required this.selected, required this.onTap, this.label = '', this.path, this.status, this.added = 0, this.removed = 0});
  @override
  Widget build(BuildContext context) {
    final isFile = path != null;
    return InkWell(
      onTap: onTap,
      child: Container(
        color: selected ? C.panel2 : null,
        padding: EdgeInsets.symmetric(horizontal: 12, vertical: isFile ? 4 : 5),
        child: isFile
            ? Row(children: [
                SizedBox(width: 16, child: Text((status ?? '').isEmpty ? 'M' : status![0].toUpperCase(), style: const TextStyle(color: C.warn, fontSize: 11))),
                Expanded(child: Text(path!, style: mono.copyWith(fontSize: 11.5), overflow: TextOverflow.ellipsis)),
                Text('+$added', style: const TextStyle(color: C.ok, fontSize: 11)),
                const SizedBox(width: 4),
                Text('-$removed', style: const TextStyle(color: C.bad, fontSize: 11)),
              ])
            : Text(label, style: TextStyle(fontSize: 12, color: selected ? C.accent : C.dim)),
      ),
    );
  }
}
