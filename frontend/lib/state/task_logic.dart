import 'package:meowstro/models/event.dart';
import 'package:meowstro/models/task.dart';

/// Pure rules for the background task list and the heavy task queue (docs/api.md "Heavy task queue").

/// The state word on a task row: "running", "queued (position N)", "exited N", or the bare state when there is no exit code.
String taskStateText(TaskInfo t) {
  if (t.running) return 'running';
  if (t.queued) return t.queuePosition == null ? 'queued' : 'queued (position ${t.queuePosition})';
  return t.exitCode != null ? 'exited ${t.exitCode}' : t.state;
}

/// Whether a `task.*` event changes the queue or a task's state (queued, started, exited, cancelled), so the lists and the
/// slot count need a refetch. `task.output` is streamed text: the open output view polls it itself, and the lists do not change.
bool affectsTaskQueue(ApiEvent e) => e.type.startsWith('task.') && e.type != 'task.output';

/// Kill for a running task; a queued one has no process, so its button is Cancel.
String taskStopLabel(TaskInfo t) => t.queued ? 'Cancel' : 'Kill';

/// The node-wide summary: "1/2 heavy running · 3 queued" (the queued part is left out when none wait).
String taskSlotsText(TaskSlots s) {
  final base = '${s.running}/${s.heavySlots} heavy running';
  return s.queued > 0 ? '$base · ${s.queued} queued' : base;
}

/// Only the heavy tasks, running first, then queued in their start order.
List<TaskInfo> heavyQueue(List<TaskInfo> tasks) {
  final heavy = tasks.where((t) => t.heavy && t.active).toList();
  heavy.sort((a, b) {
    if (a.running != b.running) return a.running ? -1 : 1;
    return (a.queuePosition ?? 1 << 30).compareTo(b.queuePosition ?? 1 << 30);
  });
  return heavy;
}

/// Null when [text] is a whole number from 1 to 64, else the sentence the form shows (the node refuses the rest too).
String? taskLimitError(String text) {
  final n = int.tryParse(text.trim());
  if (n == null) return 'Enter a whole number from 1 to 64.';
  if (n < 1 || n > 64) return 'Heavy slots must be between 1 and 64.';
  return null;
}
