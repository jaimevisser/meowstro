import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../api/api_client.dart';
import '../../models/models.dart';
import '../../state/connection.dart';
import '../common/markdown_text.dart';
import '../theme.dart';

/// Read-only browser of the project's files: lazy tree on the left, the selected file on the right.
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
  Future<ProjectFile>? _file;

  @override
  void initState() {
    super.initState();
    _load('');
  }

  Future<void> _load(String path) async {
    setState(() => _loading.add(path));
    try {
      final e = await ref.read(apiProvider).projectTree(widget.projectId, path: path);
      if (!mounted) return;
      setState(() {
        _children[path] = e;
        if (path.isEmpty) _treeError = null;
      });
    } catch (e) {
      if (!mounted) return;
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

  void _toggle(TreeEntry e) {
    if (_expanded.contains(e.path)) {
      setState(() => _expanded.remove(e.path));
      return;
    }
    setState(() => _expanded.add(e.path));
    if (!_children.containsKey(e.path)) _load(e.path);
  }

  void _open(TreeEntry e) => setState(() {
        _selected = e.path;
        _file = ref.read(apiProvider).projectFile(widget.projectId, e.path);
      });

  List<Widget> _rows(String folder, int depth) {
    final out = <Widget>[];
    for (final e in _children[folder] ?? const <TreeEntry>[]) {
      final open = _expanded.contains(e.path);
      out.add(InkWell(
        canRequestFocus: false,
        onTap: () => e.isDir ? _toggle(e) : _open(e),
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

  @override
  Widget build(BuildContext context) {
    final Widget tree;
    if (_treeError != null) {
      tree = _Message(_treeError!, retry: () => _load(''));
    } else if (!_children.containsKey('')) {
      tree = const Center(child: CircularProgressIndicator(strokeWidth: 2));
    } else if (_children['']!.isEmpty) {
      tree = const _Message('This project has no files yet.');
    } else {
      tree = ListView(children: _rows('', 0));
    }
    return Row(children: [
      SizedBox(width: 280, child: DecoratedBox(decoration: const BoxDecoration(border: Border(right: BorderSide(color: C.line))), child: tree)),
      Expanded(child: _selected == null ? const _Message('Select a file') : _FileView(_selected!, _file!)),
    ]);
  }
}

class _FileView extends StatelessWidget {
  final String path;
  final Future<ProjectFile> file;
  const _FileView(this.path, this.file);

  @override
  Widget build(BuildContext context) => FutureBuilder<ProjectFile>(
        future: file,
        builder: (context, snap) {
          if (snap.hasError) return _Message(apiErrorText(snap.error!));
          final f = snap.data;
          if (f == null) return const Center(child: CircularProgressIndicator(strokeWidth: 2));
          final md = path.toLowerCase().endsWith('.md');
          return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Container(
              height: 34,
              padding: const EdgeInsets.symmetric(horizontal: 12),
              alignment: Alignment.centerLeft,
              decoration: const BoxDecoration(border: Border(bottom: BorderSide(color: C.line))),
              child: Row(children: [
                Expanded(child: Text(path, style: mono.copyWith(fontSize: 12, color: C.dim), overflow: TextOverflow.ellipsis)),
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
