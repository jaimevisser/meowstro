import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/state/backlog_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/backlog/backlog_edit_dialog.dart';
import 'package:meowstro/ui/center/backlog/backlog_tab.dart' show AddresseePicker;
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Claims [item] for [pv] (explicit; the board's drop on In progress and the Claim menu both use it). Everything that
/// outlives an await is captured before it (container, messenger, names): the card may be moved or disposed by a
/// `backlog.updated` before the node answers, and a [WidgetRef] must not be read then. A refusal is told in plain words.
Future<void> claimBacklog(BuildContext context, WidgetRef ref, BacklogItem item, Agent pv) async {
  final container = ProviderScope.containerOf(context);
  final messenger = ScaffoldMessenger.maybeOf(context);
  final api = ref.read(apiProvider);
  final agents = ref.read(agentsProvider).value ?? const <Agent>[];
  String nameOf(String id) => agents.where((a) => a.id == id).firstOrNull?.name ?? 'another Purrvisor';
  try {
    await api.claimBacklogItem(item.id, pv.id);
    container.invalidate(backlogProvider(item.projectId));
    container.invalidate(workQueueProvider(pv.id));
    toastOn(messenger, 'Claimed by ${pv.name}. It is in its work queue.');
  } catch (e) {
    container.invalidate(backlogProvider(item.projectId)); // a lost race: show who has it now
    toastOn(messenger, claimErrorText(e, claimer: pv.name, item: item, nameOf: nameOf), error: true);
  }
}

/// One backlog item with the actions its status allows. [pvs] are the Purrvisors that may be chosen to claim it.
class BacklogRow extends ConsumerWidget {
  final BacklogItem item;
  final Backlog backlog;
  final List<Agent> pvs;
  /// The board's drag handle (open items only); the card's text sits beside it.
  final Widget? handle;
  const BacklogRow(this.item, this.backlog, this.pvs, {super.key, this.handle});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final api = ref.read(apiProvider);
    final s = item.status;
    final finished = s == 'done' || s == 'cancelled';
    Future<void> run(Future<Object?> Function() f) async {
      final container = ProviderScope.containerOf(context);
      final messenger = ScaffoldMessenger.maybeOf(context);
      try {
        await f();
        container.invalidate(backlogProvider(item.projectId));
      } catch (e) {
        toastOn(messenger, '$e', error: true);
      }
    }

    final agents = ref.watch(agentsProvider).value ?? const <Agent>[];
    String nameOf(String id) =>
        agents.where((a) => a.id == id).firstOrNull?.name ?? 'a Purrvisor';
    final blocked = item.isOpen && item.blocked;
    // a named item can only be claimed by its addressee; an Anyone item by any Purrvisor of the project
    final claimers = item.anyone ? pvs : [for (final a in pvs) if (a.id == item.assigneeAgentId) a];
    return Container(
      key: ValueKey('backlog-${item.id}'),
      margin: const EdgeInsets.symmetric(vertical: 4),
      padding: const EdgeInsets.fromLTRB(10, 8, 6, 8),
      decoration: BoxDecoration(
        color: C.panel,
        border: Border.all(color: s == 'claimed' ? C.accent : C.line),
        borderRadius: BorderRadius.circular(10),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Expanded(
                      child: Text(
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
                    ),
                    ?handle,
                  ],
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
                    if (s == 'claimed')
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
                    if (item.issue != null)
                      Tooltip(
                        message: item.issue!.url.isEmpty ? 'Imported from a tracker issue' : 'Open ${item.issue!.url}',
                        child: InkWell(
                          key: const ValueKey('issue-badge'),
                          onTap: item.issue!.url.isEmpty ? null : () => openMarkdownLink(item.issue!.url),
                          child: Pill(item.issue!.label, icon: Icons.open_in_new),
                        ),
                      ),
                    if (blocked)
                      Pill(
                        'Blocked',
                        key: const ValueKey('blocked-badge'),
                        icon: Icons.lock_outline,
                      ),
                  ],
                ),
                if (item.issue != null && item.issue!.note.isNotEmpty)
                  Padding(
                    padding: const EdgeInsets.only(top: 6),
                    child: Text(item.issue!.note, key: const ValueKey('issue-note'), style: const TextStyle(color: C.warn, fontSize: 12.5)),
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
          Wrap(
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
          if (item.isOpen) _assignee(ref, api),
          if (item.isOpen) _claimMenu(context, ref, blocked, claimers),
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
        ],
      ),
    );
  }

  /// The cat of an open item: a dropdown of the project's Purrvisors; "Anyone" (the clear option) unassigns.
  Widget _assignee(WidgetRef ref, ApiClient api) {
    final container = ProviderScope.containerOf(ref.context);
    final messenger = ScaffoldMessenger.maybeOf(ref.context);
    return AddresseePicker(
      key: ValueKey('assignee-${item.id}'),
      value: item.assigneeAgentId,
      purrvisors: pvs,
      onChanged: (v) async {
        if (v == item.assigneeAgentId) return;
        try {
          await api.patchBacklogItem(item.id, {'assignee_agent_id': v});
          container.invalidate(backlogProvider(item.projectId));
        } catch (e) {
          toastOn(messenger, '$e', error: true);
        }
      },
    );
  }

  Widget _claimMenu(BuildContext context, WidgetRef ref, bool blocked, List<Agent> claimers) {
    final why = blocked ? blockedLabel(item, backlog) : claimers.isEmpty ? 'The Purrvisor this item is for is not available here' : 'Claim for a Purrvisor';
    final enabled = !blocked && claimers.isNotEmpty;
    return PopupMenuButton<Agent>(
      key: const ValueKey('claim-menu'),
      tooltip: why,
      enabled: enabled,
      onSelected: (a) => claimBacklog(context, ref, item, a),
      itemBuilder: (_) => [for (final a in claimers) PopupMenuItem(value: a, child: Text('Claim for ${a.name}'))],
      child: Padding(padding: const EdgeInsets.all(6), child: Text('Claim', style: TextStyle(color: enabled ? C.accent : C.line, fontWeight: FontWeight.w600))),
    );
  }
}
