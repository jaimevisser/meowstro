import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/work/work_row.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// A Purrvisor's queue: In progress, Up next (drag to reorder), Waiting for you, Saved for later, Completed.
class WorkTab extends ConsumerWidget {
  final Agent agent;
  const WorkTab(this.agent, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final async = ref.watch(workQueueProvider(agent.id));
    final q = async.value;
    if (q == null) return async.hasError ? Center(child: Text('${async.error}', style: const TextStyle(color: C.bad))) : const Center(child: CircularProgressIndicator());
    final sec = workSections(q);
    final api = ref.read(apiProvider);
    final ro = agent.replica;
    Widget header(String t, int n, {Widget? trailing}) => Padding(padding: const EdgeInsets.only(top: 14, bottom: 2), child: Row(children: [Text('$t · $n', style: const TextStyle(color: C.dim, fontSize: 12, fontWeight: FontWeight.w600)), const Spacer(), ?trailing]));
    return Align(
      alignment: Alignment.topCenter,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 760),
        child: ListView(padding: const EdgeInsets.all(16), children: [
          // a Wrap: at phone width the status line and the buttons stack instead of overflowing
          Wrap(spacing: 8, runSpacing: 4, crossAxisAlignment: WrapCrossAlignment.center, alignment: WrapAlignment.spaceBetween, children: [
            ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 420),
                child: Text(q.paused ? 'Paused after the current item' : q.hold ? 'Held after cancel: nothing starts until you press Start next or Resume' : 'Capture thoughts from the chat box: Cmd+Enter queues.', key: const ValueKey('work-status'), style: TextStyle(color: isStopped(q) ? C.warn : C.dim, fontSize: 12.5))),
            Wrap(spacing: 8, crossAxisAlignment: WrapCrossAlignment.center, children: [
              if (!ro && canStartNext(q))
                TextButton(key: const ValueKey('work-start-next'), onPressed: () => guarded(context, () => api.startNextWork(agent.id)), child: const Text('Start next')),
              if (!ro)
                OutlinedButton.icon(
                  key: const ValueKey('work-pause-toggle'),
                  icon: Icon(isStopped(q) ? Icons.play_arrow : Icons.pause, size: 16),
                  label: Text(isStopped(q) ? 'Resume' : 'Pause after current'),
                  onPressed: () => guarded(context, () => isStopped(q) ? api.resumeWork(agent.id) : api.pauseWork(agent.id)),
                ),
            ]),
          ]),
          if (sec.isEmpty) const Padding(padding: EdgeInsets.only(top: 48), child: Center(child: Text('Nothing queued.\nType a thought in the chat box and choose Queue or Save for later.', textAlign: TextAlign.center, style: TextStyle(color: C.dim, height: 1.5)))),
          if (sec.inProgress.isNotEmpty) ...[header('In progress', sec.inProgress.length), for (final i in sec.inProgress) WorkRow(i, readOnly: ro)],
          if (sec.upNext.isNotEmpty) ...[
            header('Up next', sec.upNext.length),
            ReorderableListView(
              key: const ValueKey('work-up-next'),
              shrinkWrap: true,
              buildDefaultDragHandles: false,
              physics: const NeverScrollableScrollPhysics(),
              onReorderItem: ro ? (_, _) {} : (o, n) => guarded(context, () => ref.read(workQueueProvider(agent.id).notifier).reorder(reorderedIds([for (final i in sec.upNext) i.id], o, n))),
              children: [
                for (var k = 0; k < sec.upNext.length; k++)
                  WorkRow(sec.upNext[k], key: ValueKey('row-${sec.upNext[k].id}'), readOnly: ro, handle: ro ? null : ReorderableDragStartListener(index: k, child: const MouseRegion(cursor: SystemMouseCursors.grab, child: Icon(Icons.drag_indicator, size: 18, color: C.dim)))),
              ],
            ),
          ],
          if (sec.waiting.isNotEmpty) ...[header('Waiting for you', sec.waiting.length), for (final i in sec.waiting) WorkRow(i, readOnly: ro)],
          if (sec.saved.isNotEmpty) ...[header('Saved for later', sec.saved.length), for (final i in sec.saved) WorkRow(i, readOnly: ro)],
          if (sec.completed.isNotEmpty) ...[header('Completed', sec.completed.length), for (final i in sec.completed) WorkRow(i, readOnly: ro)],
        ]),
      ),
    );
  }
}
