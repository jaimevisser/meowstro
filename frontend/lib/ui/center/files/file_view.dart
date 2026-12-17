import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/ui/theme.dart';

const _lineH = 19.0;

class FileView extends StatefulWidget {
  final String path;
  final Future<ProjectFile> file;
  final int line;
  const FileView(this.path, this.file, {this.line = 0, super.key});
  @override
  State<FileView> createState() => _FileViewState();
}

class _FileViewState extends State<FileView> {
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
          if (err != null) return FileMessage(err is ApiException && err.status == 404 ? 'Not on this ref.' : apiErrorText(err));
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
                  ? FileMessage('Binary file, ${f.size} bytes')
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

class FileMessage extends StatelessWidget {
  final String text;
  final VoidCallback? retry;
  const FileMessage(this.text, {super.key, this.retry});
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
