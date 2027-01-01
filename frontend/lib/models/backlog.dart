import 'package:meowstro/models/json.dart';

/// The tracker issue a backlog item was imported from (`issue` on the item; absent for hand-written items).
class IssueRef {
  final String provider, host, repo, url, state, note;
  final int number;
  const IssueRef({this.provider = '', this.host = '', this.repo = '', this.number = 0, this.url = '', this.state = '', this.note = ''});
  factory IssueRef.fromJson(Json j) => IssueRef(provider: jStr(j['provider']), host: jStr(j['host']), repo: jStr(j['repo']), number: jInt(j['number']), url: jStr(j['url']), state: jStr(j['state']), note: jStr(j['note']));
  Json toJson() => {'provider': provider, 'host': host, 'repo': repo, 'number': number, 'url': url, 'state': state, 'note': note};

  /// `owner/repo#12`
  String get label => '$repo#$number';
}

/// A claim made on another node while the nodes could not reach each other, that lost to the claim the item shows.
class LostClaim {
  final String agentId, agentName, nodeId;

  /// `claim` (another cat's claim lost) or `cancel` (a user's cancel that came too late).
  final String kind;
  final int at;
  const LostClaim({this.agentId = '', this.agentName = '', this.nodeId = '', this.kind = 'claim', this.at = 0});
  bool get isCancel => kind == 'cancel';
  factory LostClaim.fromJson(Json j) => LostClaim(
      agentId: jStr(j['agent_id']), agentName: jStr(j['agent_name']), nodeId: jStr(j['node_id']), kind: jStr(j['kind']).isEmpty ? 'claim' : jStr(j['kind']), at: jInt(j['at']));
  Json toJson() => {'agent_id': agentId, 'agent_name': agentName, 'node_id': nodeId, 'kind': kind, 'at': at};
}

/// One item of a project's shared backlog (docs/api.md "Shared backlog").
class BacklogItem {
  final String id,
      projectId,
      title,
      text,
      intent,
      assigneeAgentId,
      status,
      claimedBy,
      workItemId,
      createdBy;
  final int priority, rank, createdAt, claimedAt, doneAt;
  final List<String> labels, dependsOn, blockedBy;
  final IssueRef? issue;

  /// Derived by the node: an open item is blocked while a dependency is not done.
  final bool blocked;

  /// Claims that lost to the one shown (made on another node while the nodes were apart).
  final List<LostClaim> lostClaims;

  /// The item is on a dependency cycle two nodes made at the same time; one edge is ignored for `blocked`.
  final bool depConflict;
  const BacklogItem({
    required this.id,
    this.projectId = '',
    this.title = '',
    this.text = '',
    this.intent = 'do',
    this.assigneeAgentId = '',
    this.priority = 0,
    this.rank = 0,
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
    this.issue,
    this.lostClaims = const [],
    this.depConflict = false,
  });
  factory BacklogItem.fromJson(Json j) => BacklogItem(
    id: jStr(j['id']),
    projectId: jStr(j['project_id']),
    title: jStr(j['title']),
    text: jStr(j['text']),
    intent: jStr(j['intent'], 'do'),
    assigneeAgentId: jStr(j['assignee_agent_id']),
    priority: jInt(j['priority']),
    rank: jInt(j['rank']),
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
    issue: j['issue'] is Map ? IssueRef.fromJson(jMap(j['issue'])) : null,
    lostClaims: jList(j['lost_claims'], LostClaim.fromJson),
    depConflict: j['dep_conflict'] == true,
  );
  Json toJson() => {
    'id': id,
    'project_id': projectId,
    'title': title,
    'text': text,
    'intent': intent,
    'assignee_agent_id': assigneeAgentId,
    'priority': priority,
    'rank': rank,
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
    if (issue != null) 'issue': issue!.toJson(),
    'lost_claims': [for (final c in lostClaims) c.toJson()],
    'dep_conflict': depConflict,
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
