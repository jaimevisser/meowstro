import 'package:meowstro/models/json.dart';

/// What a finished work item produced (`work_item.receipt`).
class WorkReceipt {
  final String outcome, verification, conversation;
  final List<String> commits, decisions;
  const WorkReceipt({this.outcome = '', this.verification = '', this.conversation = '', this.commits = const [], this.decisions = const []});
  factory WorkReceipt.fromJson(Json j) => WorkReceipt(
        outcome: jStr(j['outcome']),
        verification: jStr(j['verification']),
        conversation: jStr(j['conversation']),
        commits: jStrs(j['commits']),
        decisions: jStrs(j['decisions']),
      );
  bool get isEmpty => outcome.isEmpty && verification.isEmpty && conversation.isEmpty && commits.isEmpty && decisions.isEmpty;
}

/// One captured thought in a Purrvisor's queue (docs/api.md "Work queue").
class WorkItem {
  final String id, agentId, text, intent, state, blockedReason, assignmentId;
  /// An active item whose dispatch message never started a turn: it can be redelivered.
  final bool dispatchPending;
  final String sourceKind, sourceId;
  final int seq, createdAt, startedAt, completedAt;
  final WorkReceipt? receipt;
  const WorkItem({
    required this.id,
    this.agentId = '',
    this.seq = 0,
    this.text = '',
    this.intent = 'do',
    this.state = 'queued',
    this.sourceKind = '',
    this.sourceId = '',
    this.blockedReason = '',
    this.assignmentId = '',
    this.dispatchPending = false,
    this.receipt,
    this.createdAt = 0,
    this.startedAt = 0,
    this.completedAt = 0,
  });
  factory WorkItem.fromJson(Json j) {
    final src = jMap(j['source_ref']);
    final r = j['receipt'];
    return WorkItem(
      id: jStr(j['id']),
      agentId: jStr(j['agent_id']),
      seq: jInt(j['seq']),
      text: jStr(j['text']),
      intent: jStr(j['intent'], 'do'),
      state: jStr(j['state'], 'queued'),
      sourceKind: jStr(src['kind']),
      sourceId: jStr(src['id']),
      blockedReason: jStr(j['blocked_reason']),
      assignmentId: jStr(j['assignment_id']),
      dispatchPending: j['dispatch_pending'] == true,
      receipt: r is Map ? WorkReceipt.fromJson(jMap(r)) : null,
      createdAt: jInt(j['created_at']),
      startedAt: jInt(j['started_at']),
      completedAt: jInt(j['completed_at']),
    );
  }
  bool get hasSource => sourceKind.isNotEmpty && sourceId.isNotEmpty;
  bool get isOpen => state == 'queued' || state == 'active' || state == 'waiting' || state == 'saved';
}

/// A Purrvisor's queue: `items` are the open ones (active first), `finished` the last done/cancelled.
class WorkQueue {
  final String agentId;
  final bool paused;
  /// The active item was cancelled: nothing starts until Start next or Resume.
  final bool hold;
  final List<WorkItem> items, finished;
  const WorkQueue({this.agentId = '', this.paused = false, this.hold = false, this.items = const [], this.finished = const []});
  factory WorkQueue.fromJson(Json j) => WorkQueue(
        agentId: jStr(j['agent_id']),
        paused: j['paused'] == true,
        hold: j['hold'] == true,
        items: jList(j['items'], WorkItem.fromJson),
        finished: jList(j['finished'], WorkItem.fromJson),
      );
}
