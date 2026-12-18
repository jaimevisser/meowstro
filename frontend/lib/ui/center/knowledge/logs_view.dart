import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/knowledge.dart';
import 'package:meowstro/ui/center/knowledge/log_composer.dart';
import 'package:meowstro/ui/center/knowledge/log_list.dart';
import 'package:meowstro/ui/center/knowledge/log_row.dart';
import 'package:meowstro/ui/center/knowledge/scope_picker.dart';
import 'package:meowstro/ui/theme.dart';

/// A log with its filters: the note box on top, then scope (all logs only), search and cat chips, then the list.
/// On a project's tab it shows that project's log ([project]); with [allScopes] (the Knowledge page) it shows every
/// scope and each row names its project.
class LogsView extends ConsumerStatefulWidget {
  final String project;
  final bool allScopes;
  const LogsView({super.key, this.project = '', this.allScopes = false});

  @override
  ConsumerState<LogsView> createState() => _LogsViewState();
}

class _LogsViewState extends ConsumerState<LogsView> {
  /// Only with [LogsView.allScopes]: '' = all logs, `general`, or a project id.
  String _scope = '';
  String _cat = '', _q = '';
  Timer? _debounce;

  @override
  void dispose() {
    _debounce?.cancel();
    super.dispose();
  }

  String get _projectFilter => !widget.allScopes
      ? widget.project
      : (_scope == generalScope ? '' : _scope);

  LogQuery get _query => LogQuery(
    project: _projectFilter,
    scope: widget.allScopes && _scope == generalScope ? generalScope : '',
    cat: _cat,
    q: _q,
  );

  void _search(String v) {
    _debounce?.cancel();
    _debounce = Timer(const Duration(milliseconds: 300), () {
      if (mounted) setState(() => _q = v.trim());
    });
  }

  @override
  Widget build(BuildContext context) {
    final cats =
        ref.watch(knowledgeCatsProvider(_projectFilter)).value ??
        const <String>[];
    final filtered = _cat.isNotEmpty || _q.isNotEmpty;
    final emptyText = filtered
        ? 'No entries match these filters.'
        : widget.allScopes
        ? 'Knowledge is what the cats remember. Cats log decisions and gotchas as they work, and your notes show up here too. Nothing logged yet.'
        : 'No log entries for this project yet. Cats log decisions and gotchas here as they work; add a note above to start it.';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        LogComposer(
          project: widget.project,
          pickScope: widget.allScopes,
          initialScope: _scope.isEmpty ? generalScope : _scope,
        ),
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 4, 16, 4),
          child: Row(
            children: [
              if (widget.allScopes) ...[
                ScopePicker(
                  value: _scope,
                  allLabel: 'All logs',
                  projects:
                      ref.watch(projectsProvider).value ?? const <Project>[],
                  onChanged: (v) => setState(() {
                    _scope = v;
                    _cat = '';
                  }),
                ),
                const SizedBox(width: 10),
              ],
              Expanded(
                child: TextField(
                  onChanged: _search,
                  decoration: const InputDecoration(
                    hintText: 'Search logs',
                    prefixIcon: Icon(Icons.search, size: 16, color: C.dim),
                  ),
                ),
              ),
            ],
          ),
        ),
        if (cats.isNotEmpty)
          SizedBox(
            height: 40,
            child: ListView(
              scrollDirection: Axis.horizontal,
              padding: const EdgeInsets.symmetric(horizontal: 16),
              children: [
                _CatChip(
                  label: 'All',
                  selected: _cat.isEmpty,
                  onTap: () => setState(() => _cat = ''),
                ),
                for (final c in cats)
                  _CatChip(
                    label: c,
                    color: catColor(c),
                    selected: _cat == c,
                    onTap: () => setState(() => _cat = _cat == c ? '' : c),
                  ),
              ],
            ),
          ),
        Expanded(
          child: LogList(
            _query,
            showLabels: widget.allScopes,
            emptyText: emptyText,
          ),
        ),
      ],
    );
  }
}

class _CatChip extends StatelessWidget {
  final String label;
  final Color? color;
  final bool selected;
  final VoidCallback onTap;
  const _CatChip({
    required this.label,
    this.color,
    required this.selected,
    required this.onTap,
  });

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.only(right: 6, top: 6, bottom: 6),
    child: ChoiceChip(
      label: Text(label),
      avatar: color == null
          ? null
          : CircleAvatar(backgroundColor: color, radius: 4),
      selected: selected,
      visualDensity: VisualDensity.compact,
      selectedColor: C.panel2,
      side: const BorderSide(color: C.line),
      onSelected: (_) => onTap(),
    ),
  );
}
