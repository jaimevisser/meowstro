import 'package:meowstro/models/event.dart';
import 'package:meowstro/models/task.dart';
import 'package:meowstro/models/worker.dart';

/// Pure rules for the background task list and the heavy task queue (docs/api.md "Heavy task queue").

/// The state word on a task row: "running", "queued (position N)", "exited N", or the bare state when there is no exit code.
String taskStateText(TaskInfo t) {
  if (t.running) return 'running';
  if (t.queued) return t.queuePosition == null ? 'queued' : 'queued (position ${t.queuePosition})';
  if (t.unknown) return taskUnknownChipText;
  return t.exitCode != null ? 'exited ${t.exitCode}' : t.state;
}

/// The chip on an unknown task: the outcome is not known and nothing retries it by itself.
const taskUnknownChipText = 'outcome unknown · not retried automatically';

/// The line under an unknown task's chip: what the user may do about it.
const taskUnknownNote = 'The node could not learn how this run ended, so it did not retry it. Retry only if running the command again is safe.';

/// Shown on a running placed task whose worker cannot be reached yet (the task stays running until the grace period ends).
const taskWorkerUnreachableText = 'Worker unreachable · still waiting for it';

/// The toast after Retry: the node answers the replacement, which can already be finished (a repeat retry returns the
/// existing one), so its id and state come from the response, never a fixed "started".
String retryResultText(TaskInfo replacement) => 'Replacement task ${replacement.id} · ${taskStateText(replacement)}';

/// `on <node>` for a placed task, null for a local one.
String? taskPlacementText(TaskInfo t) {
  if (!t.placed) return null;
  return 'on ${t.nodeName.isEmpty ? t.nodeId : t.nodeName}';
}

/// The snapshot a placed task ran on: "snapshot 1a2b3c4d · 2 uncommitted files". Null when there is no snapshot.
String? taskSnapshotText(TaskInfo t) {
  if (!t.placed || t.snapshot.isEmpty) return null;
  final sha = t.snapshot.length > 8 ? t.snapshot.substring(0, 8) : t.snapshot;
  final n = t.snapshotDirty;
  return 'snapshot $sha · $n uncommitted ${n == 1 ? 'file' : 'files'}';
}

/// Lines of a snapshot-exclude editor (one git pathspec glob per line) to the list the node stores: trimmed, no blanks,
/// no repeats, in the order typed.
List<String> parseExcludeText(String text) {
  final out = <String>[];
  for (final raw in text.split('\n')) {
    final g = raw.trim();
    if (g.isNotEmpty && !out.contains(g)) out.add(g);
  }
  return out;
}

/// The editor text for a stored list: one glob per line.
String excludeListText(List<String> globs) => globs.join('\n');

/// Worker summary for a node picker: "worker · 2 slots free · 1 queued" (the queued part is left out when none wait).
String workerSlotsText(WorkerCaps w) {
  final base = '${w.slotsFree} ${w.slotsFree == 1 ? 'slot' : 'slots'} free';
  return w.queued > 0 ? '$base · ${w.queued} queued' : base;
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
