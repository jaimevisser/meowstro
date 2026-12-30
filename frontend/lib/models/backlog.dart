import 'package:meowstro/models/json.dart';

/// One item of a project's shared backlog (docs/api.md "Shared backlog").
class BacklogItem {
  final String id,
      projectId,
      text,
      intent,
      assigneeAgentId,
      status,
      claimedBy,
      workItemId,
      createdBy;
  final int priority, createdAt, claimedAt, doneAt;
  final List<String> labels, dependsOn, blockedBy;

  /// Derived by the node: an open item is blocked while a dependency is not done.
  final bool blocked;
  const BacklogItem({
    required this.id,
    this.projectId = '',
    this.text = '',
    this.intent = 'do',
    this.assigneeAgentId = '',
    this.priority = 0,
    this.labels = const [],
    this.status = 'open',
    this.claimedBy = '',
    this.workItemId = '',
    this.createdBy = '',
    this.createdAt = 0,
    this.claimedAt = 0,
    this.doneAt = 0,
    this.dependsOn = const [],
    this.blocked = false,
    this.blockedBy = const [],
  });
  factory BacklogItem.fromJson(Json j) => BacklogItem(
    id: jStr(j['id']),
    projectId: jStr(j['project_id']),
    text: jStr(j['text']),
    intent: jStr(j['intent'], 'do'),
    assigneeAgentId: jStr(j['assignee_agent_id']),
    priority: jInt(j['priority']),
    labels: jStrs(j['labels']),
    status: jStr(j['status'], 'open'),
    claimedBy: jStr(j['claimed_by']),
    workItemId: jStr(j['work_item_id']),
    createdBy: jStr(j['created_by']),
    createdAt: jInt(j['created_at']),
    claimedAt: jInt(j['claimed_at']),
    doneAt: jInt(j['done_at']),
    dependsOn: jStrs(j['depends_on']),
    blocked: j['blocked'] == true,
    blockedBy: jStrs(j['blocked_by']),
  );
  Json toJson() => {
    'id': id,
    'project_id': projectId,
    'text': text,
    'intent': intent,
    'assignee_agent_id': assigneeAgentId,
    'priority': priority,
    'labels': labels,
    'status': status,
    'claimed_by': claimedBy,
    'work_item_id': workItemId,
    'created_by': createdBy,
    'created_at': createdAt,
    'claimed_at': claimedAt,
    'done_at': doneAt,
    'depends_on': dependsOn,
    'blocked': blocked,
    'blocked_by': blockedBy,
  };
  bool get isOpen => status == 'open';
  bool get isClaimed => status == 'claimed';
  bool get anyone => assigneeAgentId.isEmpty;
}

/// A project's backlog: open and claimed items by priority, then the last done and cancelled ones.
class Backlog {
  final String projectId;
  final List<BacklogItem> items;
  const Backlog({this.projectId = '', this.items = const []});
  factory Backlog.fromJson(Json j) => Backlog(
    projectId: jStr(j['project_id']),
    items: jList(j['items'], BacklogItem.fromJson),
  );
  Json toJson() => {
    'project_id': projectId,
    'items': [for (final i in items) i.toJson()],
  };
}

/// The answer of a claim: the backlog item and the work item it became in the claimer's queue.
class BacklogClaim {
  final BacklogItem item;
  final String workItemId;
  const BacklogClaim(this.item, this.workItemId);
  factory BacklogClaim.fromJson(Json j) {
    final w = jMap(j['work_item']);
    return BacklogClaim(BacklogItem.fromJson(jMap(j['item'])), jStr(w['id']));
  }
}

/// `GET /agents/{id}/backlog/next`: a suggestion only; [item] is null when nothing qualifies ([reason] says why).
class BacklogNext {
  final BacklogItem? item;
  final String reason;
  const BacklogNext(this.item, this.reason);
  factory BacklogNext.fromJson(Json j) => BacklogNext(
    j['item'] is Map ? BacklogItem.fromJson(jMap(j['item'])) : null,
    jStr(j['reason']),
  );
}
