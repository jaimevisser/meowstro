import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/backlog_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/backlog/backlog_edit_dialog.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// One backlog item with the actions its status allows. [pvs] are the Purrvisors that may be chosen to claim it.
class BacklogRow extends ConsumerWidget {
  final BacklogItem item;
  final Backlog backlog;
  final List<Agent> pvs;
  const BacklogRow(this.item, this.backlog, this.pvs, {super.key});

  String _name(WidgetRef ref, String id) =>
      (ref.read(agentsProvider).value ?? const <Agent>[])
          .where((a) => a.id == id)
          .firstOrNull
          ?.name ??
      'another Purrvisor';

  Future<void> _claim(BuildContext context, WidgetRef ref, Agent pv) async {
    try {
      await ref.read(apiProvider).claimBacklogItem(item.id, pv.id);
      ref.invalidate(backlogProvider(item.projectId));
      ref.invalidate(workQueueProvider(pv.id));
      if (context.mounted) {
        toast(context, 'Claimed by ${pv.name}. It is in its work queue.');
      }
    } catch (e) {
      ref.invalidate(
        backlogProvider(item.projectId),
      ); // a lost race: show who has it now
      if (context.mounted) {
        toast(
          context,
          claimErrorText(
            e,
            claimer: pv.name,
            item: item,
            nameOf: (id) => _name(ref, id),
          ),
          error: true,
        );
      }
    }
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final api = ref.read(apiProvider);
    final s = item.status;
    final finished = s == 'done' || s == 'cancelled';
    Future<void> run(Future<Object?> Function() f) async {
      final ok = await guarded(context, () async => await f());
      if (ok) ref.invalidate(backlogProvider(item.projectId));
    }

    final agents = ref.watch(agentsProvider).value ?? const <Agent>[];
    String nameOf(String id) =>
        agents.where((a) => a.id == id).firstOrNull?.name ?? 'a Purrvisor';
    final blocked = item.isOpen && item.blocked;
    return Container(
      key: ValueKey('backlog-${item.id}'),
      margin: const EdgeInsets.symmetric(vertical: 4),
      padding: const EdgeInsets.fromLTRB(10, 8, 6, 8),
      decoration: BoxDecoration(
        color: C.panel,
        border: Border.all(color: s == 'claimed' ? C.accent : C.line),
        borderRadius: BorderRadius.circular(10),
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  item.text,
                  maxLines: 4,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    decoration: s == 'cancelled'
                        ? TextDecoration.lineThrough
                        : null,
                    color: finished ? C.dim : C.text,
                  ),
                ),
                const SizedBox(height: 4),
                Wrap(
                  spacing: 6,
                  runSpacing: 4,
                  children: [
                    Pill(intentLabel(item.intent)),
                    if (item.priority != 0) Pill('Priority ${item.priority}'),
                    for (final l in item.labels)
                      Pill(l, icon: Icons.sell_outlined),
                    if (!finished)
                      Pill(
                        item.anyone
                            ? 'For anyone'
                            : 'For ${nameOf(item.assigneeAgentId)}',
                      ),
                    if (s == 'done')
                      Pill(
                        'done${item.doneAt > 0 ? ' ${relTime(item.doneAt)}' : ''}',
                      ),
                    if (s == 'cancelled') const Pill('cancelled'),
                    if (blocked)
                      Pill(
                        'Blocked',
                        key: const ValueKey('blocked-badge'),
                        icon: Icons.lock_outline,
                      ),
                  ],
                ),
                if (blocked)
                  Padding(
                    padding: const EdgeInsets.only(top: 6),
                    child: Text(
                      blockedLabel(item, backlog),
                      key: const ValueKey('blocked-by'),
                      style: const TextStyle(color: C.warn, fontSize: 12.5),
                    ),
                  ),
                if (s == 'claimed')
                  Padding(
                    padding: const EdgeInsets.only(top: 6),
                    child: Wrap(
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        Text(
                          'Claimed by ${nameOf(item.claimedBy)}',
                          key: const ValueKey('claimed-by'),
                          style: const TextStyle(color: C.dim, fontSize: 12.5),
                        ),
                        TextButton(
                          key: const ValueKey('open-work'),
                          onPressed: () {
                            ref
                                .read(agentTabProvider.notifier)
                                .set(item.claimedBy, AgentTab.work);
                            ref
                                .read(selectionProvider.notifier)
                                .go(AppView.agent, id: item.claimedBy);
                          },
                          child: const Text('Open in Work'),
                        ),
                      ],
                    ),
                  ),
              ],
            ),
          ),
          if (item.isOpen)
            PopupMenuButton<Agent>(
              key: const ValueKey('claim-menu'),
              tooltip: 'Claim for a Purrvisor',
              enabled: pvs.isNotEmpty,
              onSelected: (a) => _claim(context, ref, a),
              itemBuilder: (_) => [
                for (final a in pvs)
                  PopupMenuItem(value: a, child: Text('Claim for ${a.name}')),
              ],
              child: Padding(
                padding: const EdgeInsets.all(6),
                child: Text(
                  'Claim',
                  style: TextStyle(
                    color: pvs.isEmpty ? C.line : C.accent,
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
            ),
          if (item.isOpen || s == 'claimed' || s == 'cancelled')
            TinyIcon(
              Icons.edit_outlined,
              'Edit',
              () => showBacklogEditDialog(context, item, backlog, pvs),
            ),
          if (item.isOpen)
            TinyIcon(
              Icons.block,
              'Withdraw (cancel)',
              () => run(
                () => api.patchBacklogItem(item.id, {'status': 'cancelled'}),
              ),
            ),
          if (s == 'cancelled')
            TinyIcon(
              Icons.undo,
              'Reopen',
              () =>
                  run(() => api.patchBacklogItem(item.id, {'status': 'open'})),
            ),
          if (s != 'claimed')
            TinyIcon(
              Icons.delete_outline,
              'Remove',
              () => run(() => api.deleteBacklogItem(item.id)),
            ),
        ],
      ),
    );
  }
}
