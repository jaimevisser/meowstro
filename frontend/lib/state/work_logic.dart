import 'package:meowstro/models/models.dart';

/// How a captured thought enters the queue; the wire values of `mode` in `POST /agents/{id}/work`.
enum CaptureMode {
  now('now', 'Send now', 'Sends as a normal chat message now; the queue is untouched'),
  next('next', 'Do next', 'Front of the queue, after the current item'),
  queue('queue', 'Queue', 'End of the queue'),
  later('later', 'Save for later', 'Parked, never run until you promote it');

  final String wire, label, hint;
  const CaptureMode(this.wire, this.label, this.hint);
}

/// Intent chips of a captured thought (`intent`); `note` is only saved, never run.
const workIntents = ['do', 'investigate', 'discuss', 'review', 'note'];

String intentLabel(String i) => i.isEmpty ? 'Do' : '${i[0].toUpperCase()}${i.substring(1)}';

/// The queue split into the Work tab's sections.
class WorkSections {
  final List<WorkItem> inProgress, upNext, waiting, saved, completed;
  const WorkSections(this.inProgress, this.upNext, this.waiting, this.saved, this.completed);
  bool get isEmpty => inProgress.isEmpty && upNext.isEmpty && waiting.isEmpty && saved.isEmpty && completed.isEmpty;
}

WorkSections workSections(WorkQueue q) => WorkSections(
      [for (final i in q.items) if (i.state == 'active') i],
      [for (final i in q.items) if (i.state == 'queued') i],
      [for (final i in q.items) if (i.state == 'waiting') i],
      [for (final i in q.items) if (i.state == 'saved') i],
      q.finished,
    );

/// The badge beside Chat: what is in progress, queued or waits for the user. Saved items do not count.
int pendingWorkCount(WorkQueue? q) => q == null ? 0 : q.items.where((i) => i.state == 'active' || i.state == 'queued' || i.state == 'waiting').length;

/// What to tell the user after a Redeliver, from the backend's `{item, queued}`.
String redeliverMessage(WorkItem item, bool queued) => queued ? 'Redelivered' : item.dispatchPending ? "Already waiting for the agent's turn" : 'Already started';

/// Nothing starts by itself: the user paused after the current item, or cancelled the active one (hold). Resume lifts both.
bool isStopped(WorkQueue q) => q.paused || q.hold;

/// "Start next" shows only when nothing is active, the queue is not paused and a queued item is ready (waiting items need the user first).
bool canStartNext(WorkQueue q) => !q.paused && !q.items.any((i) => i.state == 'active') && q.items.any((i) => i.state == 'queued');

/// New order of the queued ids after dragging [oldIndex] to [newIndex] (`onReorderItem` semantics: [newIndex] is the final position).
List<String> reorderedIds(List<String> ids, int oldIndex, int newIndex) {
  final l = [...ids];
  if (oldIndex < 0 || oldIndex >= l.length) return l;
  l.insert(newIndex.clamp(0, l.length - 1), l.removeAt(oldIndex));
  return l;
}

/// `source_ref` for the capture call; null when there is no source.
Map<String, dynamic>? sourceRef(String kind, String id) => kind.isEmpty || id.isEmpty ? null : {'kind': kind, 'id': id};

/// The mode actually sent: a note is always saved.
CaptureMode effectiveMode(CaptureMode m, String intent) => intent == 'note' ? CaptureMode.later : m;

/// Where "Queue this" goes by default: this cat when it is a Purrvisor, else the first Purrvisor of the cat's project, else any.
Agent? defaultQueueTarget(List<Agent> agents, {String fromAgentId = ''}) {
  final pvs = [for (final a in agents) if (a.isPurrvisor && !a.replica) a];
  if (pvs.isEmpty) return null;
  final from = agents.where((a) => a.id == fromAgentId).firstOrNull;
  if (from != null && from.isPurrvisor && !from.replica) return from;
  if (from != null && from.projectId.isNotEmpty) {
    final same = pvs.where((p) => p.projectId == from.projectId).firstOrNull;
    if (same != null) return same;
  }
  return pvs.first;
}
