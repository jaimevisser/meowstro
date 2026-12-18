import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/knowledge.dart';
import 'package:meowstro/ui/center/knowledge/manual_dialog.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/theme.dart';

/// Shared manuals: a list on the left (README pinned on top), the chosen manual on the right. Narrow screens show the
/// list first and open a manual on its own page.
class ManualsView extends ConsumerStatefulWidget {
  const ManualsView({super.key});

  @override
  ConsumerState<ManualsView> createState() => _ManualsViewState();
}

class _ManualsViewState extends ConsumerState<ManualsView> {
  String _selected = 'README';

  Future<void> _new(bool wide) async {
    final name = await showNewManualDialog(context);
    if (name != null && mounted) _open(name, wide);
  }

  void _open(String name, bool wide) {
    if (wide) {
      setState(() => _selected = name);
    } else {
      Navigator.of(context)
          .push(MaterialPageRoute<void>(builder: (_) => _ManualPage(name)));
    }
  }

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, c) {
      final wide = c.maxWidth >= 640;
      final list = _ManualList(
        selected: _selected,
        onSelect: (n) => _open(n, wide),
        onNew: () => _new(wide),
      );
      if (!wide) return list;
      return Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          SizedBox(width: 300, child: list),
          const VerticalDivider(width: 1),
          Expanded(
            child: ManualPane(
              _selected,
              key: ValueKey(_selected),
              onDeleted: () => setState(() => _selected = 'README'),
            ),
          ),
        ],
      );
    },
  );
}

class _ManualPage extends StatelessWidget {
  final String name;
  const _ManualPage(this.name);
  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(
      backgroundColor: C.panel,
      title: Text(name, style: mono.copyWith(fontSize: 14)),
    ),
    body: SafeArea(
      child: ManualPane(name, onDeleted: () => Navigator.of(context).pop()),
    ),
  );
}

class _ManualList extends ConsumerWidget {
  final String selected;
  final ValueChanged<String> onSelect;
  final VoidCallback onNew;
  const _ManualList({
    required this.selected,
    required this.onSelect,
    required this.onNew,
  });

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final manuals = ref.watch(manualsProvider);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(12, 10, 12, 8),
          child: Row(
            children: [
              const Expanded(
                child: Text(
                  'Manuals',
                  style: TextStyle(fontWeight: FontWeight.w600),
                ),
              ),
              OutlinedButton.icon(
                onPressed: onNew,
                icon: const Icon(Icons.add, size: 16),
                label: const Text('New manual'),
              ),
            ],
          ),
        ),
        Expanded(
          child: ListView(
            children: [
              _ManualRow(
                name: 'README',
                description:
                    'The index: which manuals exist and when to read each one.',
                pinned: true,
                selected: selected == 'README',
                onTap: () => onSelect('README'),
              ),
              const Divider(height: 1),
              switch (manuals) {
                AsyncData(:final value) when value.isEmpty => const Padding(
                  padding: EdgeInsets.all(16),
                  child: Text(
                    'No manuals yet. Manuals are shared how-to notes every cat can read, like "How we deploy". Write one with New manual.',
                    style: TextStyle(color: C.dim, height: 1.5, fontSize: 12.5),
                  ),
                ),
                AsyncData(:final value) => Column(
                  children: [
                    for (final m in value)
                      _ManualRow(
                        name: m.name,
                        description: m.description,
                        selected: selected == m.name,
                        onTap: () => onSelect(m.name),
                      ),
                  ],
                ),
                AsyncError(:final error) => Padding(
                  padding: const EdgeInsets.all(16),
                  child: Text(
                    apiErrorText(error),
                    style: const TextStyle(color: C.warn),
                  ),
                ),
                _ => const Padding(
                  padding: EdgeInsets.all(16),
                  child: Center(child: CircularProgressIndicator()),
                ),
              },
            ],
          ),
        ),
      ],
    );
  }
}

class _ManualRow extends StatelessWidget {
  final String name, description;
  final bool pinned, selected;
  final VoidCallback onTap;
  const _ManualRow({
    required this.name,
    this.description = '',
    this.pinned = false,
    required this.selected,
    required this.onTap,
  });

  @override
  Widget build(BuildContext context) => InkWell(
    onTap: onTap,
    child: Container(
      width: double.infinity,
      color: selected ? C.panel2 : null,
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 9),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(
                pinned ? Icons.push_pin_outlined : Icons.menu_book_outlined,
                size: 14,
                color: selected ? C.accent : C.dim,
              ),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  name,
                  overflow: TextOverflow.ellipsis,
                  style: mono.copyWith(
                    fontSize: 13,
                    fontWeight: FontWeight.w600,
                    color: selected ? C.accent : C.text,
                  ),
                ),
              ),
            ],
          ),
          if (description.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 3, left: 20),
              child: Text(
                description,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: const TextStyle(
                  fontSize: 12,
                  color: C.dim,
                  height: 1.35,
                ),
              ),
            ),
        ],
      ),
    ),
  );
}

/// One manual: its description and rendered body, with Edit, and Delete (not for the README, which is the index).
class ManualPane extends ConsumerStatefulWidget {
  final String name;
  final VoidCallback onDeleted;
  const ManualPane(this.name, {super.key, required this.onDeleted});

  @override
  ConsumerState<ManualPane> createState() => _ManualPaneState();
}

class _ManualPaneState extends ConsumerState<ManualPane> {
  final _body = TextEditingController();
  bool _editing = false, _saving = false;
  String? _error;

  bool get _isReadme => widget.name == 'README';

  @override
  void dispose() {
    _body.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    setState(() {
      _saving = true;
      _error = null;
    });
    try {
      await ref.read(apiProvider).putManual(widget.name, _body.text);
      ref.invalidate(manualProvider(widget.name));
      ref.invalidate(manualsProvider);
      if (mounted) setState(() => _editing = false);
    } catch (e) {
      if (mounted) setState(() => _error = apiErrorText(e));
    } finally {
      if (mounted) setState(() => _saving = false);
    }
  }

  Future<void> _delete() async {
    final sure = await showDialog<bool>(
      context: context,
      builder: (c) => AlertDialog(
        title: Text('Delete ${widget.name}?'),
        content: const Text('The cats will no longer find this manual.'),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(c, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(c, true),
            child: const Text('Delete'),
          ),
        ],
      ),
    );
    if (sure != true || !mounted) return;
    final api = ref.read(apiProvider);
    if (await guarded(context, () => api.deleteManual(widget.name))) {
      ref.invalidate(manualsProvider);
      widget.onDeleted();
    }
  }

  @override
  Widget build(BuildContext context) {
    final m = ref.watch(manualProvider(widget.name));
    return switch (m) {
      AsyncData(:final value) => _editing ? _editor() : _view(value),
      AsyncError(:final error) => Center(
        child: Text(apiErrorText(error), style: const TextStyle(color: C.warn)),
      ),
      _ => const Center(child: CircularProgressIndicator()),
    };
  }

  Widget _view(Manual m) {
    final empty = m.body.trim().isEmpty;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 12, 8, 8),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      m.name,
                      style: mono.copyWith(
                        fontSize: 15,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                    const SizedBox(height: 3),
                    Text(
                      m.description.isNotEmpty ? m.description : 'No description yet. The first line of the body is shown here; start it with “Use when…”.',
                      style: TextStyle(
                        fontSize: 12.5,
                        color: m.description.isNotEmpty ? C.dim : C.warn,
                      ),
                    ),
                  ],
                ),
              ),
              OutlinedButton.icon(
                onPressed: () => setState(() {
                  _editing = true;
                  _error = null;
                  _body.text = m.body;
                }),
                icon: const Icon(Icons.edit_outlined, size: 15),
                label: const Text('Edit'),
              ),
              if (!_isReadme)
                IconButton(
                  tooltip: 'Delete',
                  icon: const Icon(
                    Icons.delete_outline,
                    size: 18,
                    color: C.dim,
                  ),
                  onPressed: _delete,
                ),
            ],
          ),
        ),
        const Divider(height: 1),
        Expanded(
          child: empty
              ? Center(
                  child: Padding(
                    padding: const EdgeInsets.all(24),
                    child: Text(
                      _isReadme
                          ? 'The index is empty. Edit it to list the manuals and when to read each one.'
                          : 'This manual is empty. Edit it to write it.',
                      textAlign: TextAlign.center,
                      style: const TextStyle(color: C.dim, height: 1.5),
                    ),
                  ),
                )
              : SingleChildScrollView(
                  padding: const EdgeInsets.all(16),
                  child: MarkdownText(m.body),
                ),
        ),
      ],
    );
  }

  Widget _editor() => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      const Padding(
        padding: EdgeInsets.fromLTRB(16, 12, 16, 0),
        child: Text(manualHint, style: TextStyle(fontSize: 12, color: C.dim)),
      ),
      Expanded(
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
          child: TextField(
            controller: _body,
            expands: true,
            maxLines: null,
            textAlignVertical: TextAlignVertical.top,
            style: mono.copyWith(fontSize: 13),
            onChanged: (_) => setState(() {}),
            decoration: const InputDecoration(
              hintText: 'Use when …\n\n# Title\n\nThe manual in markdown.',
            ),
          ),
        ),
      ),
      if (_error != null)
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
          child: Text(
            _error!,
            style: const TextStyle(color: C.warn, fontSize: 12.5),
          ),
        ),
      Padding(
        padding: const EdgeInsets.all(16),
        child: Row(
          mainAxisAlignment: MainAxisAlignment.end,
          children: [
            TextButton(
              onPressed: _saving
                  ? null
                  : () => setState(() => _editing = false),
              child: const Text('Cancel'),
            ),
            const SizedBox(width: 8),
            FilledButton(
              onPressed: _saving || _body.text.trim().isEmpty ? null : _save,
              child: Text(_saving ? 'Saving…' : 'Save'),
            ),
          ],
        ),
      ),
    ],
  );
}
