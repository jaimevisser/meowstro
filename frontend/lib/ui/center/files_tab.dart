import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Case-insensitive highlight of [q] inside [text].
Widget highlightMatch(String text, String q, TextStyle base, {int maxLines = 1}) {
  if (q.isEmpty) return Text(text, style: base, maxLines: maxLines, overflow: TextOverflow.ellipsis);
  final lower = text.toLowerCase(), lq = q.toLowerCase();
  final spans = <TextSpan>[];
  var i = 0;
  while (i < text.length) {
    final j = lower.indexOf(lq, i);
    if (j < 0) {
      spans.add(TextSpan(text: text.substring(i)));
      break;
    }
    if (j > i) spans.add(TextSpan(text: text.substring(i, j)));
    spans.add(TextSpan(text: text.substring(j, j + lq.length), style: TextStyle(color: C.accent, fontWeight: FontWeight.w700, backgroundColor: C.accent.withValues(alpha: 0.15))));
    i = j + lq.length;
  }
  return Text.rich(TextSpan(style: base, children: spans), maxLines: maxLines, overflow: TextOverflow.ellipsis);
}

/// Label of a ref in the picker: a commit id (from "Browse files at this commit") shows as a short detached id.
String refLabel(String ref, GitRefs? refs) {
  if (ref.isEmpty) return refs?.defaultBranch.isNotEmpty == true ? refs!.defaultBranch : 'default branch';
  final known = refs != null && (refs.branches.any((b) => b.name == ref) || refs.tags.any((t) => t.name == ref));
  if (!known && RegExp(r'^[0-9a-f]{7,40}$').hasMatch(ref)) return '${ref.substring(0, 7)} (detached)';
  return ref;
}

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
    if (_searchError != null) return _Message(_searchError!, retry: _runSearch);
    final h = _hits;
    if (h == null) return const Center(child: CircularProgressIndicator(strokeWidth: 2));
    if (h.results.isEmpty) return _Message(_searching ? 'Searching…' : 'No matches for "$_hitQuery".');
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
      tree = _Message(_treeError!, retry: () => _load(''));
    } else if (!_children.containsKey('')) {
      tree = const Center(child: CircularProgressIndicator(strokeWidth: 2));
    } else if (_children['']!.isEmpty) {
      tree = const _Message('No files on this ref.');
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
                  ? const _Message('Select a file')
                  : _FileView(_selected!, _file!, line: _line, key: ValueKey('$_selected:$_line:$_ref'))),
        ]),
      ),
    ]);
  }
}

/// Branch / tag dropdown with a filter box; the choice lives in [filesRefProvider].
class RefPicker extends ConsumerWidget {
  final String projectId;
  const RefPicker(this.projectId, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final cur = ref.watch(filesRefProvider(projectId));
    final refs = ref.watch(gitRefsProvider(projectId)).value;
    return OutlinedButton.icon(
      onPressed: () async {
        final r = refs ?? await ref.read(gitRefsProvider(projectId).future).catchError((_) => const GitRefs('', '', [], []));
        if (!context.mounted) return;
        final pick = await showDialog<String>(context: context, builder: (_) => _RefDialog(r, cur));
        if (pick != null) ref.read(filesRefProvider(projectId).notifier).set(pick == r.defaultBranch ? '' : pick);
      },
      icon: Icon(cur.isEmpty || refs?.tags.any((t) => t.name == cur) != true ? Icons.call_split : Icons.sell_outlined, size: 15),
      label: Text(refLabel(cur, refs), style: const TextStyle(fontSize: 12)),
    );
  }
}

class _RefDialog extends StatefulWidget {
  final GitRefs refs;
  final String current;
  const _RefDialog(this.refs, this.current);
  @override
  State<_RefDialog> createState() => _RefDialogState();
}

class _RefDialogState extends State<_RefDialog> {
  String _f = '';

  @override
  Widget build(BuildContext context) {
    bool match(String n) => n.toLowerCase().contains(_f.toLowerCase());
    final bs = widget.refs.branches.where((b) => match(b.name)).toList(), ts = widget.refs.tags.where((t) => match(t.name)).toList();
    Widget row(String name, IconData icon, {bool emphasised = false}) => ListTile(
          dense: true,
          leading: Icon(icon, size: 16, color: emphasised ? C.accent : C.dim),
          title: Text(name, style: TextStyle(fontWeight: emphasised ? FontWeight.w600 : FontWeight.w400)),
          selected: widget.current == name || (widget.current.isEmpty && name == widget.refs.defaultBranch),
          onTap: () => Navigator.pop(context, name),
        );
    return AlertDialog(
      title: const Text('Branch or tag'),
      content: SizedBox(
        width: 380,
        height: 440,
        child: Column(children: [
          TextField(autofocus: true, decoration: const InputDecoration(hintText: 'Filter', prefixIcon: Icon(Icons.search, size: 16)), onChanged: (v) => setState(() => _f = v)),
          const SizedBox(height: 8),
          Expanded(
            child: ListView(children: [
              for (final b in bs) row(b.name, Icons.call_split, emphasised: b.isDefault),
              for (final t in ts) row(t.name, Icons.sell_outlined),
              if (bs.isEmpty && ts.isEmpty) const Padding(padding: EdgeInsets.all(16), child: Text('No matching branch or tag.', style: TextStyle(color: C.dim))),
            ]),
          ),
        ]),
      ),
      actions: [TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel'))],
    );
  }
}

const _lineH = 19.0;

class _FileView extends StatefulWidget {
  final String path;
  final Future<ProjectFile> file;
  final int line;
  const _FileView(this.path, this.file, {this.line = 0, super.key});
  @override
  State<_FileView> createState() => _FileViewState();
}

class _FileViewState extends State<_FileView> {
  final _scroll = ScrollController();
  bool _jumped = false;

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  void _jump() {
    if (_jumped || widget.line <= 0) return;
    _jumped = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (_scroll.hasClients) _scroll.jumpTo(((widget.line - 1) * _lineH - 120).clamp(0, _scroll.position.maxScrollExtent));
    });
  }

  @override
  Widget build(BuildContext context) => FutureBuilder<ProjectFile>(
        future: widget.file,
        builder: (context, snap) {
          final err = snap.error;
          if (err != null) return _Message(err is ApiException && err.status == 404 ? 'Not on this ref.' : apiErrorText(err));
          final f = snap.data;
          if (f == null) return const Center(child: CircularProgressIndicator(strokeWidth: 2));
          final md = widget.path.toLowerCase().endsWith('.md');
          final lines = f.content.split('\n');
          return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Container(
              height: 34,
              padding: const EdgeInsets.symmetric(horizontal: 12),
              alignment: Alignment.centerLeft,
              decoration: const BoxDecoration(border: Border(bottom: BorderSide(color: C.line))),
              child: Row(children: [
                Expanded(child: Text(widget.path, style: mono.copyWith(fontSize: 12, color: C.dim), overflow: TextOverflow.ellipsis)),
                if (!f.binary)
                  IconButton(
                    icon: const Icon(Icons.copy, size: 14, color: C.dim),
                    tooltip: 'Copy file',
                    visualDensity: VisualDensity.compact,
                    onPressed: () => Clipboard.setData(ClipboardData(text: f.content)),
                  ),
              ]),
            ),
            if (f.truncated)
              Container(
                width: double.infinity,
                color: C.panel2,
                padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
                child: const Text('Showing the first 512 KiB; the file is cut here.', style: TextStyle(color: C.warn, fontSize: 12)),
              ),
            Expanded(
              child: f.binary
                  ? _Message('Binary file, ${f.size} bytes')
                  : widget.line > 0
                      ? _lineView(lines)
                      : SingleChildScrollView(
                          padding: const EdgeInsets.all(14),
                          child: md
                              ? MarkdownText(f.content)
                              : SingleChildScrollView(scrollDirection: Axis.horizontal, child: SelectableText(f.content, style: mono.copyWith(fontSize: 12.5, height: 1.4))),
                        ),
            ),
          ]);
        },
      );

  /// One fixed-height row per line so a search hit can be scrolled to and highlighted.
  Widget _lineView(List<String> lines) {
    _jump();
    final width = lines.fold<int>(0, (m, l) => l.length > m ? l.length : m) * 7.8 + 70;
    return LayoutBuilder(
      builder: (context, c) => SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        child: SizedBox(
          width: width < c.maxWidth ? c.maxWidth : width,
          child: ListView.builder(
            controller: _scroll,
            itemExtent: _lineH,
            itemCount: lines.length,
            itemBuilder: (_, i) {
              final hit = i + 1 == widget.line;
              return Container(
                key: hit ? const ValueKey('hit-line') : null,
                color: hit ? C.accent.withValues(alpha: 0.18) : null,
                padding: const EdgeInsets.only(left: 8),
                child: Row(children: [
                  SizedBox(width: 44, child: Text('${i + 1}', style: mono.copyWith(fontSize: 11.5, color: C.dim))),
                  Expanded(child: Text(lines[i], softWrap: false, style: mono.copyWith(fontSize: 12.5))),
                ]),
              );
            },
          ),
        ),
      ),
    );
  }
}

class _Message extends StatelessWidget {
  final String text;
  final VoidCallback? retry;
  const _Message(this.text, {this.retry});
  @override
  Widget build(BuildContext context) => Center(
        child: Padding(
          padding: const EdgeInsets.all(20),
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Text(text, textAlign: TextAlign.center, style: const TextStyle(color: C.dim)),
            if (retry != null) TextButton(onPressed: retry, child: const Text('Retry')),
          ]),
        ),
      );
}
