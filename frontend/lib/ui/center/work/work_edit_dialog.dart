import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/common/widgets.dart';

Future<void> showWorkEditDialog(BuildContext context, WorkItem item) => showDialog<void>(context: context, builder: (_) => _EditDialog(item));

class _EditDialog extends ConsumerStatefulWidget {
  final WorkItem item;
  const _EditDialog(this.item);
  @override
  ConsumerState<_EditDialog> createState() => _EditDialogState();
}

class _EditDialogState extends ConsumerState<_EditDialog> {
  late final _text = TextEditingController(text: widget.item.text);
  late String intent = widget.item.intent;
  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
        title: const Text('Edit item'),
        content: SizedBox(
          width: 460,
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            TextField(key: const ValueKey('edit-text'), controller: _text, autofocus: true, minLines: 2, maxLines: 8),
            const SizedBox(height: 10),
            Wrap(spacing: 6, children: [for (final i in workIntents) ChoiceChip(label: Text(intentLabel(i)), selected: intent == i, onSelected: (_) => setState(() => intent = i))]),
          ]),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(
            key: const ValueKey('edit-save'),
            onPressed: () async {
              if (_text.text.trim().isEmpty) return; // the node refuses a blank brief; the text itself is sent exactly as typed
              final ok = await guarded(context, () => ref.read(apiProvider).patchWork(widget.item.id, {'text': _text.text, 'intent': intent}));
              if (ok && context.mounted) Navigator.pop(context);
            },
            child: const Text('Save'),
          ),
        ],
      );
}

Future<void> showTransferDialog(BuildContext context, WorkItem item) => showDialog<void>(context: context, builder: (_) => _TransferDialog(item));

class _TransferDialog extends ConsumerWidget {
  final WorkItem item;
  const _TransferDialog(this.item);
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final others = [for (final a in ref.watch(agentsProvider).value ?? const <Agent>[]) if (a.isPurrvisor && !a.replica && a.id != item.agentId) a];
    return AlertDialog(
      title: const Text('Move to another Purrvisor'),
      content: SizedBox(
        width: 360,
        child: others.isEmpty
            ? const Text('There is no other Purrvisor.')
            : Column(mainAxisSize: MainAxisSize.min, children: [
                for (final a in others)
                  ListTile(
                    key: ValueKey('transfer-${a.id}'),
                    dense: true,
                    title: Text(a.name),
                    onTap: () async {
                      final ok = await guarded(context, () => ref.read(apiProvider).transferWork(item.id, a.id), ok: 'Moved to ${a.name}');
                      if (ok && context.mounted) Navigator.pop(context);
                    },
                  ),
              ]),
      ),
      actions: [TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel'))],
    );
  }
}
