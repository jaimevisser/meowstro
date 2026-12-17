import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/files/file_view.dart';
import 'package:meowstro/ui/center/files/files_helpers.dart';
import 'package:meowstro/ui/center/files/ref_picker.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Read-only browser of the project's files at a ref: lazy tree (or search results) on the left, the selected file on the right.
class FilesTab extends ConsumerStatefulWidget {
  final String projectId;
  const FilesTab(this.projectId, {super.key});
  @override
  ConsumerState<FilesTab> createState() => _FilesTabState();
}

class _FilesTabState extends ConsumerState<FilesTab> {
  final _children = <String, List<TreeEntry>>{}; // folder path ('' = root) -> entries
  final _expanded = <String>{};
  final _loading = <String>{};
  String? _treeError;
  String? _selected;
  int _line = 0; // line to show and highlight for a content hit
  Future<ProjectFile>? _file;

  final _q = TextEditingController();
  String _mode = 'files';
  Timer? _debounce;
  int _seq = 0; // a response for an older query is ignored
  bool _searching = false;
  String? _searchError;
  ProjectSearchResult? _hits;
  String _hitQuery = '';

  String get _ref => ref.read(filesRefProvider(widget.projectId));

  @override
  void initState() {
    super.initState();
    _load('');
  }

  @override
  void dispose() {
    _debounce?.cancel();
    _q.dispose();
    super.dispose();
  }

  Future<void> _load(String path) async {
    final refAtStart = _ref;
    setState(() => _loading.add(path));
    try {
      final e = await ref.read(apiProvider).projectTree(widget.projectId, path: path, ref: refAtStart);
      if (!mounted || refAtStart != _ref) return;
      setState(() {
        _children[path] = e;
        if (path.isEmpty) _treeError = null;
      });
    } catch (e) {
      if (!mounted || refAtStart != _ref) return;
      setState(() {
        if (path.isEmpty) {
          _treeError = apiErrorText(e);
        } else {
          _expanded.remove(path);
        }
      });
      if (path.isNotEmpty) ScaffoldMessenger.maybeOf(context)?.showSnackBar(SnackBar(content: Text(apiErrorText(e))));
    } finally {
      if (mounted) setState(() => _loading.remove(path));
    }
  }

  /// The ref changed: everything shown for the old one is stale.
  void _refChanged() {
    setState(() {
      _children.clear();
      _expanded.clear();
      _treeError = null;
      if (_selected != null) _file = _fetch(_selected!);
    });
    _load('');
    if (_q.text.trim().isNotEmpty) _runSearch();
  }

  void _toggle(TreeEntry e) {
    if (_expanded.contains(e.path)) {
      setState(() => _expanded.remove(e.path));
      return;
    }
    setState(() => _expanded.add(e.path));
    if (!_children.containsKey(e.path)) _load(e.path);
  }

  void _openFile(String path, {int line = 0}) => setState(() {
        _selected = path;
        _line = line;
        _file = _fetch(path);
      });

  /// The error is shown by the file view, which subscribes a frame later; ignore() keeps it from also surfacing as unhandled.
  Future<ProjectFile> _fetch(String path) => ref.read(apiProvider).projectFile(widget.projectId, path, ref: _ref)..ignore();

  // ---- search

  void _onQuery(String _) {
    _debounce?.cancel();
    if (_q.text.trim().isEmpty) {
      _seq++; // drop anything in flight
      setState(() {
        _hits = null;
        _searching = false;
        _searchError = null;
      });
      return;
    }
    _debounce = Timer(const Duration(milliseconds: 250), _runSearch);
  }

  Future<void> _runSearch() async {
    final q = _q.text.trim();
    if (q.isEmpty) return;
    final my = ++_seq;
    setState(() {
      _searching = true;
      _searchError = null;
    });
    try {
      final r = await ref.read(apiProvider).projectSearch(widget.projectId, q, mode: _mode, ref: _ref);
      if (!mounted || my != _seq) return;
      setState(() {
        _hits = r;
        _hitQuery = q;
        _searching = false;
      });
    } catch (e) {
      if (!mounted || my != _seq) return;
      setState(() {
        _searchError = apiErrorText(e);
        _hits = null;
        _searching = false;
      });
    }
  }

  // ---- tree

  List<Widget> _rows(String folder, int depth) {
    final out = <Widget>[];
    for (final e in _children[folder] ?? const <TreeEntry>[]) {
      final open = _expanded.contains(e.path);
      out.add(InkWell(
        canRequestFocus: false,
        onTap: () => e.isDir ? _toggle(e) : _openFile(e.path),
        child: Container(
          color: _selected == e.path ? C.panel2 : null,
          padding: EdgeInsets.fromLTRB(8.0 + depth * 14, 4, 8, 4),
          child: Row(children: [
            Icon(e.isDir ? (open ? Icons.expand_more : Icons.chevron_right) : Icons.insert_drive_file_outlined, size: 15, color: C.dim),
            const SizedBox(width: 4),
            Expanded(child: Text(e.name, overflow: TextOverflow.ellipsis, style: TextStyle(fontSize: 13, color: e.type == 'symlink' || e.type == 'submodule' ? C.dim : C.text))),
            if (_loading.contains(e.path)) const SizedBox(width: 10, height: 10, child: CircularProgressIndicator(strokeWidth: 1.5)),
          ]),
        ),
      ));
      if (e.isDir && open) out.addAll(_rows(e.path, depth + 1));
    }
    return out;
  }

  Widget _results() {
    if (_searchError != null) return FileMessage(_searchError!, retry: _runSearch);
    final h = _hits;
    if (h == null) return const Center(child: CircularProgressIndicator(strokeWidth: 2));
    if (h.results.isEmpty) return FileMessage(_searching ? 'Searching…' : 'No matches for "$_hitQuery".');
    return ListView(children: [
      for (final r in h.results)
        InkWell(
          canRequestFocus: false,
          onTap: () => _openFile(r.path, line: r.line),
          child: Container(
            color: _selected == r.path && _line == r.line ? C.panel2 : null,
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 5),
            child: r.line > 0
                ? Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                    Text('${r.path}:${r.line}', style: mono.copyWith(fontSize: 11, color: C.dim), overflow: TextOverflow.ellipsis),
                    highlightMatch(r.text.trim(), _hitQuery, mono.copyWith(fontSize: 12)),
                  ])
                : _nameHit(r.path),
          ),
        ),
      if (h.truncated) const Padding(padding: EdgeInsets.all(10), child: Text('More results, refine your search.', style: TextStyle(color: C.warn, fontSize: 12))),
    ]);
  }

  Widget _nameHit(String path) {
    final i = path.lastIndexOf('/');
    final dir = i < 0 ? '' : path.substring(0, i + 1), name = i < 0 ? path : path.substring(i + 1);
    return Row(children: [
      if (dir.isNotEmpty) Flexible(flex: 0, child: Text(dir, style: const TextStyle(fontSize: 12, color: C.dim), overflow: TextOverflow.ellipsis)),
      Expanded(child: highlightMatch(name, _hitQuery, const TextStyle(fontSize: 13))),
    ]);
  }

  @override
  Widget build(BuildContext context) {
    ref.listen<String>(filesRefProvider(widget.projectId), (_, _) => _refChanged());
    final searching = _q.text.trim().isNotEmpty;
    final Widget tree;
    if (searching) {
      tree = _results();
    } else if (_treeError != null) {
      tree = FileMessage(_treeError!, retry: () => _load(''));
    } else if (!_children.containsKey('')) {
      tree = const Center(child: CircularProgressIndicator(strokeWidth: 2));
    } else if (_children['']!.isEmpty) {
      tree = const FileMessage('No files on this ref.');
    } else {
      tree = ListView(children: _rows('', 0));
    }
    return Column(children: [
      Container(
        height: 40,
        padding: const EdgeInsets.symmetric(horizontal: 10),
        decoration: const BoxDecoration(border: Border(bottom: BorderSide(color: C.line))),
        child: Row(children: [
          RefPicker(widget.projectId),
          const SizedBox(width: 12),
          SizedBox(
            width: 260,
            child: TextField(
              controller: _q,
              onChanged: _onQuery,
              style: const TextStyle(fontSize: 13),
              decoration: InputDecoration(
                isDense: true,
                hintText: _mode == 'files' ? 'Search file names' : 'Search file contents',
                prefixIcon: const Icon(Icons.search, size: 16),
                suffixIcon: searching ? TinyIcon(Icons.close, 'Clear search', () {
                  _q.clear();
                  _onQuery('');
                }) : null,
              ),
            ),
          ),
          const SizedBox(width: 8),
          for (final m in const [('files', 'Names'), ('content', 'Contents')])
            Padding(
              padding: const EdgeInsets.only(right: 4),
              child: ChoiceChip(
                label: Text(m.$2, style: const TextStyle(fontSize: 12)),
                selected: _mode == m.$1,
                visualDensity: VisualDensity.compact,
                onSelected: (_) {
                  setState(() => _mode = m.$1);
                  if (_q.text.trim().isNotEmpty) _runSearch();
                },
              ),
            ),
          if (_searching) const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2)),
        ]),
      ),
      Expanded(
        child: Row(children: [
          SizedBox(width: 320, child: DecoratedBox(decoration: const BoxDecoration(border: Border(right: BorderSide(color: C.line))), child: tree)),
          Expanded(
              child: _selected == null
                  ? const FileMessage('Select a file')
                  : FileView(_selected!, _file!, line: _line, key: ValueKey('$_selected:$_line:$_ref'))),
        ]),
      ),
    ]);
  }
}
