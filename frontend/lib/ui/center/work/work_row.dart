import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/work/work_edit_dialog.dart';
import 'package:meowstro/ui/center/work/source_link.dart';
import 'package:meowstro/ui/center/work/work_receipt.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// One item of the queue with the actions its state allows. [readOnly]: the Purrvisor lives on another node.
class WorkRow extends ConsumerWidget {
  final WorkItem item;
  final bool readOnly;
  final Widget? handle; // drag handle, queued items only
  const WorkRow(this.item, {super.key, this.readOnly = false, this.handle});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final api = ref.read(apiProvider);
    final s = item.state;
    Future<void> run(Future<void> Function() f, {String? ok}) => guarded(context, f, ok: ok);
    final open = item.isOpen;
    final focused = ref.watch(workFocusProvider) == item.id; // opened from its backlog card
    return Container(
      key: ValueKey('work-${item.id}'),
      margin: const EdgeInsets.symmetric(vertical: 4),
      padding: const EdgeInsets.fromLTRB(10, 8, 6, 8),
      decoration: BoxDecoration(color: C.panel, border: Border.all(color: s == 'active' || focused ? C.accent : C.line, width: focused ? 2 : 1), borderRadius: BorderRadius.circular(10)),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        if (handle != null) Padding(padding: const EdgeInsets.only(right: 6, top: 2), child: handle!),
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(item.text, maxLines: 4, overflow: TextOverflow.ellipsis, style: TextStyle(decoration: s == 'cancelled' ? TextDecoration.lineThrough : null, color: s == 'done' || s == 'cancelled' ? C.dim : C.text)),
            const SizedBox(height: 4),
            Wrap(spacing: 6, runSpacing: 4, children: [
              Pill(intentLabel(item.intent)),
              if (item.backlogId.isNotEmpty) _backlogLink(context, ref),
              if ((item.source.kind.isNotEmpty || item.source.id.isNotEmpty) && item.source.kind != 'backlog') SourceLink(item),
              if (s == 'done' && item.completedAt > 0) Pill('done ${relTime(item.completedAt)}'),
              if (s == 'active' && item.dispatchPending) const Pill('not started yet', icon: Icons.warning_amber_rounded),
              if (s == 'active' && item.startedAt > 0) Pill('started ${relTime(item.startedAt)}'),
              if (s != 'done' && s != 'active' && item.createdAt > 0) Pill('added ${relTime(item.createdAt)}'),
            ]),
            if (s == 'waiting' && item.blockedReason.isNotEmpty)
              Padding(padding: const EdgeInsets.only(top: 6), child: Text(item.blockedReason, key: const ValueKey('blocked-reason'), style: const TextStyle(color: C.warn, fontSize: 12.5))),
          ]),
        ),
        if (s == 'done' || s == 'cancelled') TinyIcon(Icons.receipt_long_outlined, s == 'done' ? 'Receipt' : 'Details', () => showReceipt(context, item)),
        if (open && !readOnly) ...[
          if (s == 'active' && item.dispatchPending)
            TinyIcon(Icons.send_outlined, 'Redeliver', () async {
              try {
                final r = await api.redeliverWork(item.id);
                ref.read(workQueueProvider(item.agentId).notifier).applyItem(r.item);
                if (context.mounted) toast(context, redeliverMessage(r.item, r.queued));
              } catch (e) {
                if (context.mounted) toast(context, '$e', error: true);
              }
            }),
          if (s == 'active') TinyIcon(Icons.check_circle_outline, 'Mark done', () => showCompleteDialog(context, ref, item)),
          if ((s == 'saved' && item.intent != 'note') || s == 'waiting') TinyIcon(Icons.playlist_add, 'Queue it', () => run(() => api.patchWork(item.id, {'state': 'queued'}))),
          if (s == 'queued') TinyIcon(Icons.bookmark_border, 'Save for later', () => run(() => api.patchWork(item.id, {'state': 'saved'}))),
          if (s != 'active') TinyIcon(Icons.edit_outlined, 'Edit', () => showWorkEditDialog(context, item)),
          if (s != 'active' && item.source.kind != 'backlog') TinyIcon(Icons.swap_horiz, 'Move to another Purrvisor', () => showTransferDialog(context, item)),
          if (s == 'active') TinyIcon(Icons.close, 'Cancel (does not start the next)', () => run(() => api.patchWork(item.id, {'state': 'cancelled'}))),
          if (s != 'active') TinyIcon(Icons.delete_outline, 'Remove', () => run(() => api.deleteWork(item.id))),
        ],
      ]),
    );
  }

  /// Back to the backlog card this work was claimed from: the card's project is read from the item, then its detail opens.
  Widget _backlogLink(BuildContext context, WidgetRef ref) => Tooltip(
        message: 'Open the backlog card this work came from',
        child: InkWell(
          key: ValueKey('backlog-link-${item.id}'),
          borderRadius: BorderRadius.circular(10),
          onTap: () async {
            final container = ProviderScope.containerOf(context);
            final messenger = ScaffoldMessenger.maybeOf(context);
            try {
              final b = await container.read(apiProvider).backlogItem(item.backlogId);
              container.read(backlogFocusProvider.notifier).set(b.id);
              container.read(selectionProvider.notifier).go(AppView.projectBacklog, id: b.projectId);
            } catch (e) {
              toastOn(messenger, '$e', error: true);
            }
          },
          child: const Pill('Backlog card', icon: Icons.checklist_outlined),
        ),
      );
}
