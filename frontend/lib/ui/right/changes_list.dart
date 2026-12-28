import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/changes_logic.dart';
import 'package:meowstro/ui/theme.dart';

/// The right pane's file list: "All" (the net diff), then the two groups, Uncommitted and Committed, not merged.
/// An older backend sends no groups: then one list, as before (all of it is the net layer).
/// Every row of the list has this height, so the list can be lazy (a cat can have thousands of files).
const double _rowHeight = 24;

class ChangesList extends StatelessWidget {
  final ChangeSet changes;
  final String selectedPath, selectedLayer;
  final void Function(String path, String layer) onPick;
  const ChangesList({super.key, required this.changes, required this.selectedPath, required this.selectedLayer, required this.onPick});

  @override
  Widget build(BuildContext context) {
    final cs = changes;
    final all = cs.files.length;
    // one flat list of rows, built lazily: only the visible ones become widgets
    final rows = <_Entry>[
      _Entry.all(cs.hasGroups ? 'All changes (${fileCount(all)})' : 'All files ($all)'),
      if (!cs.hasGroups)
        for (final f in cs.files) _Entry.file(f, 'all'),
      if (cs.hasGroups) ...[
        if (cs.uncommittedFiles.isNotEmpty) ...[
          _Entry.header(const ValueKey('group-uncommitted'), uncommittedGroupTitle, cs.uncommittedFiles.length),
          for (final f in cs.uncommittedFiles) _Entry.file(f, 'uncommitted'),
        ],
        if (cs.committedFiles.isNotEmpty) ...[
          _Entry.header(const ValueKey('group-committed'), committedGroupTitle, cs.committedFiles.length),
          for (final f in cs.committedFiles) _Entry.file(f, 'committed'),
        ],
      ],
    ];
    return Container(
      constraints: const BoxConstraints(maxHeight: 220),
      decoration: const BoxDecoration(border: Border(bottom: BorderSide(color: C.line))),
      child: ListView.builder(
        shrinkWrap: true,
        itemExtent: _rowHeight,
        itemCount: rows.length,
        itemBuilder: (_, i) {
          final e = rows[i];
          if (e.header != null) return e.header!;
          if (e.file == null) {
            return _Row(
              key: const ValueKey('changes-all'),
              label: e.label,
              selected: selectedPath.isEmpty,
              onTap: () => onPick('', 'all'),
            );
          }
          return _file(e.file!, e.layer!);
        },
      ),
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

/// One row of [ChangesList]: the All row, a group header, or a file in a layer.
class _Entry {
  final String label;
  final Widget? header;
  final FileChange? file;
  final String? layer;
  const _Entry._({this.label = '', this.header, this.file, this.layer});
  factory _Entry.all(String label) => _Entry._(label: label);
  factory _Entry.header(Key key, String title, int count) => _Entry._(header: _Header(key: key, title: title, count: count));
  factory _Entry.file(FileChange f, String layer) => _Entry._(file: f, layer: layer);
}

class _Header extends StatelessWidget {
  final String title;
  final int count;
  const _Header({super.key, required this.title, required this.count});
  @override
  Widget build(BuildContext context) => Container(
        height: _rowHeight,
        padding: const EdgeInsets.fromLTRB(12, 0, 12, 0),
        alignment: Alignment.bottomLeft,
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
        height: _rowHeight,
        color: selected ? C.panel2 : null,
        padding: const EdgeInsets.symmetric(horizontal: 12),
        alignment: Alignment.centerLeft,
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
