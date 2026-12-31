import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/backlog_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/backlog/backlog_detail.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Claims [item] for [pv] (explicit; the board's drop on In progress and the Claim menu both use it). Everything that
/// outlives an await is captured before it (container, messenger, names): the card may be moved or disposed by a
/// `backlog.updated` before the node answers, and a [WidgetRef] must not be read then. A refusal is told in plain words.
Future<void> claimBacklog(
  BuildContext context,
  WidgetRef ref,
  BacklogItem item,
  Agent pv,
) async {
  final container = ProviderScope.containerOf(context);
  final messenger = ScaffoldMessenger.maybeOf(context);
  final api = ref.read(apiProvider);
  final agents = ref.read(agentsProvider).value ?? const <Agent>[];
  String nameOf(String id) =>
      agents.where((a) => a.id == id).firstOrNull?.name ?? 'another Purrvisor';
  try {
    await api.claimBacklogItem(item.id, pv.id);
    container.invalidate(backlogProvider(item.projectId));
    container.invalidate(workQueueProvider(pv.id));
    toastOn(messenger, 'Claimed by ${pv.name}. It is in its work queue.');
  } catch (e) {
    container.invalidate(
      backlogProvider(item.projectId),
    ); // a lost race: show who has it now
    toastOn(
      messenger,
      claimErrorText(e, claimer: pv.name, item: item, nameOf: nameOf),
      error: true,
    );
  }
}

/// Opens the work row of a claimed or done item in the claimer's Work tab (the row is highlighted).
void openItemInWork(WidgetRef ref, BacklogItem item) {
  if (item.claimedBy.isEmpty) return;
  ref.read(workFocusProvider.notifier).set(item.workItemId);
  ref.read(agentTabProvider.notifier).set(item.claimedBy, AgentTab.work);
  ref.read(selectionProvider.notifier).go(AppView.agent, id: item.claimedBy);
}

/// The cat of a card: the claimer of a claimed or done item, else the addressee ("Anyone" when none).
class CatChip extends ConsumerWidget {
  final BacklogItem item;
  const CatChip(this.item, {super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final agents = ref.watch(agentsProvider).value ?? const <Agent>[];
    final id = item.claimedBy.isNotEmpty && item.status != 'open'
        ? item.claimedBy
        : item.assigneeAgentId;
    final name = id.isEmpty
        ? 'Anyone'
        : (agents.where((a) => a.id == id).firstOrNull?.name ?? 'a Purrvisor');
    return Container(
      key: ValueKey('cat-${item.id}'),
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
      decoration: BoxDecoration(
        color: C.panel2,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: C.line),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(Icons.pets, size: 12, color: id.isEmpty ? C.dim : C.accent),
          const SizedBox(width: 4),
          Flexible(
            child: Text(
              name,
              overflow: TextOverflow.ellipsis,
              style: const TextStyle(fontSize: 12, color: C.text),
            ),
          ),
        ],
      ),
    );
  }
}

/// One backlog card: title, pills, cat. Tapping it opens the detail view (the only place to edit or delete).
class BacklogRow extends ConsumerWidget {
  final BacklogItem item;
  final Backlog backlog;
  final List<Agent> pvs;

  /// The board's drag handle (open and claimed items); the card's text sits beside it.
  final Widget? handle;
  const BacklogRow(this.item, this.backlog, this.pvs, {super.key, this.handle});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final s = item.status;
    final finished = s == 'done' || s == 'cancelled';
    final blocked = item.isOpen && item.blocked;
    final title = itemTitle(item, max: 200);
    return Container(
      key: ValueKey('backlog-${item.id}'),
      margin: const EdgeInsets.symmetric(vertical: 4),
      decoration: BoxDecoration(
        color: C.panel,
        border: Border.all(color: s == 'claimed' ? C.accent : C.line),
        borderRadius: BorderRadius.circular(10),
      ),
      child: Material(
        color: Colors.transparent,
        borderRadius: BorderRadius.circular(10),
        child: InkWell(
          key: ValueKey('open-${item.id}'),
          borderRadius: BorderRadius.circular(10),
          onTap: () => showBacklogDetail(
            context,
            item: item,
            backlog: backlog,
            pvs: pvs,
          ),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(10, 8, 6, 8),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Expanded(
                      child: Padding(
                        padding: const EdgeInsets.only(top: 2),
                        child: Text(
                          title,
                          key: ValueKey('title-${item.id}'),
                          maxLines: 3,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontWeight: FontWeight.w600,
                            decoration: s == 'cancelled'
                                ? TextDecoration.lineThrough
                                : null,
                            color: finished ? C.dim : C.text,
                          ),
                        ),
                      ),
                    ),
                    ?handle,
                  ],
                ),
                const SizedBox(height: 6),
                Wrap(
                  spacing: 6,
                  runSpacing: 4,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    CatChip(item),
                    Pill(intentLabel(item.intent)),
                    if (item.priority != 0) Pill('Priority ${item.priority}'),
                    for (final l in item.labels)
                      Pill(l, icon: Icons.sell_outlined),
                    if (s == 'done')
                      Pill(
                        'done${item.doneAt > 0 ? ' ${relTime(item.doneAt)}' : ''}',
                      ),
                    if (s == 'cancelled') const Pill('cancelled'),
                    if (item.issue != null)
                      Tooltip(
                        message: item.issue!.url.isEmpty
                            ? 'Imported from a tracker issue'
                            : 'Open ${item.issue!.url}',
                        child: InkWell(
                          key: const ValueKey('issue-badge'),
                          onTap: item.issue!.url.isEmpty
                              ? null
                              : () => openMarkdownLink(item.issue!.url),
                          child: Pill(
                            item.issue!.label,
                            icon: Icons.open_in_new,
                          ),
                        ),
                      ),
                    if (blocked)
                      const Pill(
                        'Blocked',
                        key: ValueKey('blocked-badge'),
                        icon: Icons.lock_outline,
                      ),
                    if ((s == 'claimed' || s == 'done') &&
                        item.claimedBy.isNotEmpty)
                      Tooltip(
                        message:
                            "Open the work item in the Purrvisor's Work tab",
                        child: InkWell(
                          key: const ValueKey('open-work'),
                          borderRadius: BorderRadius.circular(10),
                          onTap: () => openItemInWork(ref, item),
                          child: const Pill('Work item', icon: Icons.link),
                        ),
                      ),
                  ],
                ),
                if (item.issue != null && item.issue!.note.isNotEmpty)
                  Padding(
                    padding: const EdgeInsets.only(top: 6),
                    child: Text(
                      item.issue!.note,
                      key: const ValueKey('issue-note'),
                      style: const TextStyle(color: C.warn, fontSize: 12.5),
                    ),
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
              ],
            ),
          ),
        ),
      ),
    );
  }
}
