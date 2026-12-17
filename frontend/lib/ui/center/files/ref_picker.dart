
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/files/files_helpers.dart';
import 'package:meowstro/ui/theme.dart';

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
