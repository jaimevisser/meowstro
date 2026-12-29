import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/task_logic.dart';
import 'package:meowstro/ui/theme.dart';

/// The lines under a task's command that say where it ran and what went wrong: "on NODE", the snapshot, a worker that
/// cannot be reached, the reason of a failed or unknown task, and the note that an unknown outcome is never retried.
/// Renders nothing for a plain local task with no reason.
class PlacedTaskLines extends StatelessWidget {
  final TaskInfo task;
  const PlacedTaskLines(this.task, {super.key});

  @override
  Widget build(BuildContext context) {
    final t = task;
    final place = taskPlacementText(t);
    final snap = taskSnapshotText(t);
    final lines = <Widget>[
      if (place != null || snap != null)
        Text(
          [?place, ?snap].join(' · '),
          key: ValueKey('task-place-${t.id}'),
          style: const TextStyle(color: C.dim, fontSize: 11),
        ),
      if (t.workerUnreachable) ...[
        Text(taskWorkerUnreachableText, key: ValueKey('task-unreachable-${t.id}'), style: const TextStyle(color: C.warn, fontSize: 11)),
        Text(t.reason, style: const TextStyle(color: C.dim, fontSize: 11)),
      ] else if (t.reason.isNotEmpty)
        Text(t.reason, key: ValueKey('task-reason-${t.id}'), style: TextStyle(color: t.failed ? C.bad : C.dim, fontSize: 11)),
      if (t.unknown) Text(taskUnknownNote, key: ValueKey('task-unknown-note-${t.id}'), style: const TextStyle(color: C.warn, fontSize: 11)),
      if (t.retryOf.isNotEmpty) Text('Retry of an earlier task', style: const TextStyle(color: C.dim, fontSize: 11)),
    ];
    if (lines.isEmpty) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(top: 2),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: lines),
    );
  }
}
