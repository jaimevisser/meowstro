import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/backlog_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/backlog/backlog_tab.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

Future<void> showBacklogEditDialog(
  BuildContext context,
  BacklogItem item,
  Backlog backlog,
  List<Agent> pvs,
) => showDialog<void>(
  context: context,
  builder: (_) => _EditDialog(item, backlog, pvs),
);

/// Edit text, intent, addressee, priority and labels, and add or remove dependencies. A claimed item only takes
/// priority and labels (the node refuses the rest); no new dependency (it is already running); existing ones can be removed.
class _EditDialog extends ConsumerStatefulWidget {
  final BacklogItem item;
  final Backlog backlog;
  final List<Agent> pvs;
  const _EditDialog(this.item, this.backlog, this.pvs);
  @override
  ConsumerState<_EditDialog> createState() => _EditDialogState();
}

class _EditDialogState extends ConsumerState<_EditDialog> {
  late final _text = TextEditingController(text: widget.item.text);
  late final _prio = TextEditingController(text: '${widget.item.priority}');
  late final _labels = TextEditingController(
    text: widget.item.labels.join(', '),
  );
  late String intent = widget.item.intent,
      assignee = widget.item.assigneeAgentId;
  late List<String> deps = [...widget.item.dependsOn];
  String? addDep;

  @override
  void dispose() {
    _text.dispose();
    _prio.dispose();
    _labels.dispose();
    super.dispose();
  }

  bool get _editable =>
      widget.item.status == 'open' || widget.item.status == 'cancelled';
  BacklogItem? _find(String id) =>
      widget.backlog.items.where((i) => i.id == id).firstOrNull;

  Future<void> _dep(Future<BacklogItem> Function() f) async {
    try {
      final r = await f();
      if (mounted) setState(() => deps = [...r.dependsOn]);
      ref.invalidate(backlogProvider(widget.item.projectId));
    } catch (e) {
      if (mounted) toast(context, '$e', error: true);
    }
  }

  @override
  Widget build(BuildContext context) {
    final api = ref.read(apiProvider);
    final candidates = [
      for (final i in widget.backlog.items)
        if (i.id != widget.item.id &&
            !deps.contains(i.id) &&
            i.status != 'cancelled')
          i,
    ];
    return AlertDialog(
      title: const Text('Edit backlog item'),
      content: SizedBox(
        width: 460,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              if (_editable) ...[
                TextField(
                  key: const ValueKey('edit-text'),
                  controller: _text,
                  autofocus: true,
                  minLines: 2,
                  maxLines: 8,
                ),
                const SizedBox(height: 10),
                Wrap(
                  spacing: 6,
                  children: [
                    for (final i in workIntents.where((i) => i != 'note'))
                      ChoiceChip(
                        label: Text(intentLabel(i)),
                        selected: intent == i,
                        onSelected: (_) => setState(() => intent = i),
                      ),
                  ],
                ),
                const SizedBox(height: 6),
                AddresseePicker(
                  value: assignee,
                  purrvisors: widget.pvs,
                  onChanged: (v) => setState(() => assignee = v),
                ),
              ] else
                Text(widget.item.text, style: const TextStyle(color: C.dim)),
              const SizedBox(height: 6),
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  SizedBox(
                    width: 90,
                    child: TextField(
                      key: const ValueKey('edit-priority'),
                      controller: _prio,
                      keyboardType: TextInputType.number,
                      decoration: const InputDecoration(
                        labelText: 'Priority',
                        isDense: true,
                      ),
                    ),
                  ),
                  SizedBox(
                    width: 220,
                    child: TextField(
                      key: const ValueKey('edit-labels'),
                      controller: _labels,
                      decoration: const InputDecoration(
                        labelText: 'Labels, comma separated',
                        isDense: true,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 14),
              const Text(
                'Depends on',
                style: TextStyle(
                  color: C.dim,
                  fontSize: 12,
                  fontWeight: FontWeight.w600,
                ),
              ),
              if (deps.isEmpty)
                const Padding(
                  padding: EdgeInsets.only(top: 4),
                  child: Text(
                    'Nothing: it can be claimed as soon as it is open.',
                    style: TextStyle(color: C.dim, fontSize: 12.5),
                  ),
                ),
              Wrap(
                spacing: 6,
                runSpacing: 4,
                children: [
                  for (final d in deps)
                    InputChip(
                      key: ValueKey('dep-$d'),
                      label: Text(
                        _find(d) == null
                            ? 'unlisted item'
                            : itemTitle(_find(d)!),
                        overflow: TextOverflow.ellipsis,
                      ),
                      onDeleted: () =>
                          _dep(() => api.removeBacklogDep(widget.item.id, d)),
                    ),
                ],
              ),
              if (candidates.isNotEmpty && widget.item.status != 'claimed')
                Row(
                  children: [
                    Expanded(
                      child: DropdownButton<String>(
                        key: const ValueKey('dep-picker'),
                        isExpanded: true,
                        isDense: true,
                        hint: const Text('Add a dependency'),
                        value: addDep,
                        items: [
                          for (final c in candidates)
                            DropdownMenuItem(
                              value: c.id,
                              child: Text(
                                itemTitle(c),
                                overflow: TextOverflow.ellipsis,
                              ),
                            ),
                        ],
                        onChanged: (v) => setState(() => addDep = v),
                      ),
                    ),
                    TextButton(
                      key: const ValueKey('dep-add'),
                      onPressed: addDep == null
                          ? null
                          : () async {
                              final id = addDep!;
                              setState(() => addDep = null);
                              await _dep(
                                () => api.addBacklogDep(widget.item.id, id),
                              );
                            },
                      child: const Text('Add'),
                    ),
                  ],
                ),
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          key: const ValueKey('edit-save'),
          onPressed: () async {
            final prio = parsePriority(_prio.text);
            if (prio == null) {
              return toast(
                context,
                'Priority must be a whole number.',
                error: true,
              );
            }
            if (_editable && _text.text.trim().isEmpty) return;
            final body = {
              if (_editable) ...{
                'text': _text.text,
                'intent': intent,
                'assignee_agent_id': assignee,
              },
              'priority': prio,
              'labels': parseLabels(_labels.text),
            };
            final ok = await guarded(
              context,
              () => api.patchBacklogItem(widget.item.id, body),
            );
            if (ok) ref.invalidate(backlogProvider(widget.item.projectId));
            if (ok && context.mounted) Navigator.pop(context);
          },
          child: const Text('Save'),
        ),
      ],
    );
  }
}
