import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/backlog.dart';
import 'package:meowstro/state/backlog_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/backlog/backlog_row.dart';
import 'package:meowstro/ui/center/backlog/backlog_tab.dart'
    show AddresseePicker;
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// The large detail view of a card ([item]) or, with [item] null, the new-item form for [projectId] with [intent] preset
/// (the '+' of a column). Edit and Delete live here, not on the cards.
Future<void> showBacklogDetail(
  BuildContext context, {
  BacklogItem? item,
  required Backlog backlog,
  required List<Agent> pvs,
  String? projectId,
  String intent = 'do',
}) => showDialog<void>(
  context: context,
  builder: (_) => _Detail(
    item: item,
    backlog: backlog,
    pvs: pvs,
    projectId: projectId ?? item!.projectId,
    intent: intent,
  ),
);

class _Detail extends ConsumerStatefulWidget {
  final BacklogItem? item;
  final Backlog backlog;
  final List<Agent> pvs;
  final String projectId, intent;
  const _Detail({
    required this.item,
    required this.backlog,
    required this.pvs,
    required this.projectId,
    required this.intent,
  });
  @override
  ConsumerState<_Detail> createState() => _DetailState();
}

class _DetailState extends ConsumerState<_Detail> {
  late final _title = TextEditingController(text: widget.item?.title ?? '');
  late final _text = TextEditingController(text: widget.item?.text ?? '');
  late final _prio = TextEditingController(
    text: '${widget.item?.priority ?? 0}',
  );
  late final _labels = TextEditingController(
    text: (widget.item?.labels ?? const <String>[]).join(', '),
  );
  late String intent = widget.item?.intent ?? widget.intent,
      assignee = widget.item?.assigneeAgentId ?? '';
  late bool editing = widget.item == null;
  String? addDep;
  bool busy = false;

  @override
  void dispose() {
    _title.dispose();
    _text.dispose();
    _prio.dispose();
    _labels.dispose();
    super.dispose();
  }

  Backlog get backlog =>
      ref.read(backlogProvider(widget.projectId)).value ?? widget.backlog;

  /// The live item (a `backlog.updated` may have changed it while the dialog is open).
  BacklogItem? get item {
    final i = widget.item;
    if (i == null) return null;
    return backlog.items.where((x) => x.id == i.id).firstOrNull ?? i;
  }

  void _refresh() => ref.invalidate(backlogProvider(widget.projectId));

  Future<void> _save() async {
    final prio = parsePriority(_prio.text);
    if (prio == null) {
      toast(context, 'Priority must be a whole number.', error: true);
      return;
    }
    if (_title.text.trim().isEmpty && _text.text.trim().isEmpty) {
      toast(context, 'Give it a title.', error: true);
      return;
    }
    final api = ref.read(apiProvider);
    final it = item;
    setState(() => busy = true);
    final ok = await guarded(context, () async {
      if (it == null) {
        await api.createBacklogItem(
          widget.projectId,
          title: _title.text,
          text: _text.text,
          intent: intent,
          assigneeAgentId: assignee,
          priority: prio,
          labels: parseLabels(_labels.text),
        );
      } else {
        await api.patchBacklogItem(it.id, {
          'title': _title.text,
          'text': _text.text,
          'intent': intent,
          'assignee_agent_id': assignee,
          'priority': prio,
          'labels': parseLabels(_labels.text),
        });
      }
    });
    if (!mounted) return;
    setState(() => busy = false);
    if (ok) {
      _refresh();
      if (it == null) {
        Navigator.pop(context);
      } else {
        setState(() => editing = false);
      }
    }
  }

  Future<void> _delete(BacklogItem it) async {
    final sure = await showDialog<bool>(
      context: context,
      builder: (c) => AlertDialog(
        title: const Text('Delete this item?'),
        content: Text(
          '“${itemTitle(it, max: 80)}” is removed for good, and items that wait on it are freed.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(c, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('delete-confirm'),
            onPressed: () => Navigator.pop(c, true),
            child: const Text('Delete'),
          ),
        ],
      ),
    );
    if (sure != true || !mounted) return;
    final api = ref.read(apiProvider);
    final ok = await guarded(context, () => api.deleteBacklogItem(it.id));
    if (!ok) return;
    _refresh();
    if (mounted) Navigator.pop(context);
  }

  Future<void> _patch(BacklogItem it, Json body) async {
    final api = ref.read(apiProvider);
    final ok = await guarded(context, () => api.patchBacklogItem(it.id, body));
    if (ok) _refresh();
  }

  Future<void> _dep(Future<BacklogItem> Function() f) async {
    final ok = await guarded(context, f);
    if (ok) _refresh();
  }

  @override
  Widget build(BuildContext context) {
    ref.watch(
      backlogProvider(widget.projectId),
    ); // rebuild on a `backlog.updated`
    final it = item;
    final size = MediaQuery.sizeOf(context);
    final editable =
        it == null || it.status == 'open' || it.status == 'cancelled';
    return Dialog(
      key: const ValueKey('backlog-detail'),
      backgroundColor: C.panel,
      insetPadding: const EdgeInsets.all(16),
      child: ConstrainedBox(
        constraints: BoxConstraints(
          maxWidth: 820,
          maxHeight: size.height * 0.9,
          minWidth: 0,
        ),
        child: SizedBox(
          width: 820,
          child: Padding(
            padding: const EdgeInsets.fromLTRB(20, 16, 20, 12),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Flexible(
                  child: SingleChildScrollView(
                    child: editing ? _form(it) : _view(it!),
                  ),
                ),
                const SizedBox(height: 10),
                Row(
                  children: [
                    if (!editing && it != null) ..._viewActions(it, editable),
                    const Spacer(),
                    TextButton(
                      key: const ValueKey('detail-close'),
                      onPressed: () => editing && it != null
                          ? setState(() => editing = false)
                          : Navigator.pop(context),
                      child: Text(editing ? 'Cancel' : 'Close'),
                    ),
                    if (editing)
                      FilledButton(
                        key: const ValueKey('detail-save'),
                        onPressed: busy ? null : _save,
                        child: Text(it == null ? 'Add' : 'Save'),
                      ),
                  ],
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  List<Widget> _viewActions(BacklogItem it, bool editable) {
    final claimers = it.anyone
        ? widget.pvs
        : [
            for (final a in widget.pvs)
              if (a.id == it.assigneeAgentId) a,
          ];
    final blocked = it.isOpen && it.blocked;
    return [
      if (editable)
        TextButton.icon(
          key: const ValueKey('detail-edit'),
          onPressed: () => setState(() => editing = true),
          icon: const Icon(Icons.edit_outlined, size: 16),
          label: const Text('Edit'),
        ),
      if (it.status != 'claimed')
        TextButton.icon(
          key: const ValueKey('detail-delete'),
          onPressed: () => _delete(it),
          icon: const Icon(Icons.delete_outline, size: 16),
          label: const Text('Delete'),
        ),
      if (it.isOpen)
        TextButton(
          key: const ValueKey('detail-withdraw'),
          onPressed: () => _patch(it, {'status': 'cancelled'}),
          child: const Text('Withdraw'),
        ),
      if (it.status == 'cancelled')
        TextButton(
          key: const ValueKey('detail-reopen'),
          onPressed: () => _patch(it, {'status': 'open'}),
          child: const Text('Reopen'),
        ),
      if (it.isOpen) _claimMenu(it, blocked, claimers),
    ];
  }

  Widget _claimMenu(BacklogItem it, bool blocked, List<Agent> claimers) {
    final why = blocked
        ? blockedLabel(it, backlog)
        : claimers.isEmpty
        ? 'The Purrvisor this item is for is not available here'
        : 'Claim for a Purrvisor';
    final enabled = !blocked && claimers.isNotEmpty;
    return PopupMenuButton<Agent>(
      key: const ValueKey('claim-menu'),
      tooltip: why,
      enabled: enabled,
      onSelected: (a) => claimBacklog(context, ref, it, a),
      itemBuilder: (_) => [
        for (final a in claimers)
          PopupMenuItem(value: a, child: Text('Claim for ${a.name}')),
      ],
      child: Padding(
        padding: const EdgeInsets.all(8),
        child: Text(
          'Claim',
          style: TextStyle(
            color: enabled ? C.accent : C.line,
            fontWeight: FontWeight.w600,
          ),
        ),
      ),
    );
  }

  Widget _view(BacklogItem it) {
    final deps = [
      for (final d in it.dependsOn)
        backlog.items.where((x) => x.id == d).firstOrNull,
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SelectableText(
          itemTitle(it, max: 200),
          key: const ValueKey('detail-title'),
          style: const TextStyle(
            fontSize: 20,
            fontWeight: FontWeight.w700,
            color: C.text,
          ),
        ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 6,
          runSpacing: 4,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            CatChip(it),
            Pill(intentLabel(it.intent)),
            Pill(it.status),
            if (it.priority != 0) Pill('Priority ${it.priority}'),
            for (final l in it.labels) Pill(l, icon: Icons.sell_outlined),
            if (it.isOpen && it.blocked)
              Pill('Blocked', icon: Icons.lock_outline),
            if ((it.status == 'claimed' || it.status == 'done') &&
                it.claimedBy.isNotEmpty)
              InkWell(
                key: const ValueKey('detail-open-work'),
                borderRadius: BorderRadius.circular(10),
                onTap: () {
                  Navigator.pop(context);
                  openItemInWork(ref, it);
                },
                child: const Pill('Open work item', icon: Icons.link),
              ),
          ],
        ),
        if (it.isOpen && it.blocked)
          Padding(
            padding: const EdgeInsets.only(top: 6),
            child: Text(
              blockedLabel(it, backlog),
              style: const TextStyle(color: C.warn, fontSize: 12.5),
            ),
          ),
        for (final c in it.lostClaims)
          Padding(
            padding: const EdgeInsets.only(top: 6),
            child: Text(
              c.isCancel
                  ? "A cancel${c.nodeId.isEmpty ? '' : ' on ${c.nodeId}'} didn't take effect: the item was already claimed"
                  : 'Also claimed by ${c.agentName.isEmpty ? 'another cat' : c.agentName} (lost)',
              key: const ValueKey('detail-lost-claim'),
              style: const TextStyle(color: C.dim, fontSize: 12.5),
            ),
          ),
        if (it.depConflict)
          const Padding(
            padding: EdgeInsets.only(top: 6),
            child: Text(
              'Dependency cycle: two nodes added dependencies at the same time. One is ignored; remove one of them.',
              key: ValueKey('detail-dep-conflict'),
              style: TextStyle(color: C.warn, fontSize: 12.5),
            ),
          ),
        const SizedBox(height: 14),
        SelectableText(
          it.text.isEmpty ? 'No further details.' : it.text,
          key: const ValueKey('detail-text'),
          style: TextStyle(
            color: it.text.isEmpty ? C.dim : C.text,
            height: 1.4,
          ),
        ),
        if (deps.isNotEmpty) ...[
          const SizedBox(height: 14),
          const Text(
            'Depends on',
            style: TextStyle(
              color: C.dim,
              fontSize: 12,
              fontWeight: FontWeight.w600,
            ),
          ),
          for (final d in deps)
            Text(
              d == null
                  ? 'an item that is no longer listed'
                  : '• ${itemTitle(d)}${d.status == 'done' ? ' (done)' : ''}',
              style: const TextStyle(fontSize: 13),
            ),
        ],
      ],
    );
  }

  Widget _form(BacklogItem? it) {
    final api = ref.read(apiProvider);
    final deps = it?.dependsOn ?? const <String>[];
    BacklogItem? find(String id) =>
        backlog.items.where((i) => i.id == id).firstOrNull;
    final candidates = [
      for (final i in backlog.items)
        if (it != null &&
            i.id != it.id &&
            !deps.contains(i.id) &&
            i.status != 'cancelled')
          i,
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          it == null ? 'New backlog item' : 'Edit backlog item',
          style: const TextStyle(
            color: C.dim,
            fontSize: 12,
            fontWeight: FontWeight.w600,
          ),
        ),
        const SizedBox(height: 8),
        TextField(
          key: const ValueKey('edit-title'),
          controller: _title,
          autofocus: true,
          maxLength: 200,
          decoration: const InputDecoration(labelText: 'Title', isDense: true),
        ),
        const SizedBox(height: 8),
        TextField(
          key: const ValueKey('edit-text'),
          controller: _text,
          minLines: 6,
          maxLines: 14,
          decoration: const InputDecoration(
            labelText: 'Details',
            alignLabelWithHint: true,
            border: OutlineInputBorder(),
          ),
        ),
        const SizedBox(height: 10),
        Wrap(
          spacing: 6,
          children: [
            for (final i in workIntents.where((i) => i != 'note'))
              ChoiceChip(
                key: ValueKey('intent-$i'),
                label: Text(intentLabel(i)),
                selected: intent == i,
                onSelected: (_) => setState(() => intent = i),
              ),
          ],
        ),
        const SizedBox(height: 6),
        AddresseePicker(
          key: const ValueKey('edit-assignee'),
          value: assignee,
          purrvisors: widget.pvs,
          onChanged: (v) => setState(() => assignee = v),
        ),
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
        if (it != null) ...[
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
                    find(d) == null ? 'unlisted item' : itemTitle(find(d)!),
                    overflow: TextOverflow.ellipsis,
                  ),
                  onDeleted: () => _dep(() => api.removeBacklogDep(it.id, d)),
                ),
            ],
          ),
          if (candidates.isNotEmpty)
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
                          await _dep(() => api.addBacklogDep(it.id, id));
                        },
                  child: const Text('Add'),
                ),
              ],
            ),
        ],
      ],
    );
  }
}
