import 'package:meowstro/models/json.dart';

/// A work item's link back to where it was captured (`work_item.source_ref`, docs/api.md "Work queue").
/// Old refs are just `{kind, id}`; newer ones add `agent_id` (the chat a message lives in) and, for a captured
/// selection, `quote` (the selected text, cut at [maxQuoteChars]) and `quote_truncated`.
class SourceRef {
  final String kind, id, agentId, quote;
  final bool quoteTruncated;
  /// Transcript seq of a message source; 0 when the ref does not say (older refs).
  final int seq;
  const SourceRef({this.kind = '', this.id = '', this.agentId = '', this.quote = '', this.quoteTruncated = false, this.seq = 0});
  factory SourceRef.fromJson(Json j) => SourceRef(
        kind: jStr(j['kind']),
        id: jStr(j['id']),
        agentId: jStr(j['agent_id']),
        quote: jStr(j['quote']),
        quoteTruncated: j['quote_truncated'] == true,
        seq: jInt(j['seq']),
      );
  bool get isEmpty => kind.isEmpty && id.isEmpty;
  /// Something to point at: a known kind and an id. Anything else (old or foreign formats) is shown but not opened.
  bool get canOpen => id.isNotEmpty && const {'message', 'purr', 'hairball'}.contains(kind);
  bool get hasQuote => quote.isNotEmpty;
  String get label => hasQuote ? 'selection from $kind' : 'from $kind';
}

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
  final String id, agentId, text, intent, state, blockedReason, assignmentId, backlogId;
  /// An active item whose dispatch message never started a turn: it can be redelivered.
  final bool dispatchPending;
  final SourceRef source;
  final int seq, createdAt, startedAt, completedAt;
  final WorkReceipt? receipt;
  const WorkItem({
    required this.id,
    this.agentId = '',
    this.seq = 0,
    this.text = '',
    this.intent = 'do',
    this.state = 'queued',
    this.source = const SourceRef(),
    this.blockedReason = '',
    this.assignmentId = '',
    this.backlogId = '',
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
      source: SourceRef.fromJson(src),
      blockedReason: jStr(j['blocked_reason']),
      assignmentId: jStr(j['assignment_id']),
      backlogId: jStr(j['backlog_id']),
      dispatchPending: j['dispatch_pending'] == true,
      receipt: r is Map ? WorkReceipt.fromJson(jMap(r)) : null,
      createdAt: jInt(j['created_at']),
      startedAt: jInt(j['started_at']),
      completedAt: jInt(j['completed_at']),
    );
  }
  String get sourceKind => source.kind;
  String get sourceId => source.id;
  bool get hasSource => source.kind.isNotEmpty && source.id.isNotEmpty;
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
