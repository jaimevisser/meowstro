import 'package:meowstro/models/json.dart';

/// A declared check: the exact command the supervisor wants passing.
class AssignmentCheck {
  final String label, command;
  const AssignmentCheck({this.label = '', this.command = ''});
  factory AssignmentCheck.fromJson(Json j) => AssignmentCheck(label: jStr(j['label']), command: jStr(j['command']));
}

/// The supervisor's acknowledgement of a review or research assignment.
class AssignmentAck {
  final String by, note;
  final int at;
  const AssignmentAck({this.by = '', this.at = 0, this.note = ''});
  factory AssignmentAck.fromJson(Json j) => AssignmentAck(by: jStr(j['by']), at: jInt(j['at']), note: jStr(j['note']));
}

/// `GET /agents/{id}/assignments` item. Assignments are never edited; a new one closes the active one.
class Assignment {
  final String id, agentId, goal, scope, acceptance, baseHead;
  final int seq, createdAt, closedAt;
  /// `code`, `review` or `research`. Unknown values count as `code`, the default.
  final String kind;
  /// `active` or `closed`.
  final String state;
  final List<AssignmentCheck> checks;
  final AssignmentAck? ack;
  /// The cat's last `report_done` on this assignment (a claim, never verification); empty when none.
  final String reportedSummary;
  final int reportedAt;
  const Assignment({
    required this.id,
    this.agentId = '',
    this.seq = 0,
    this.goal = '',
    this.scope = '',
    this.acceptance = '',
    this.kind = 'code',
    this.baseHead = '',
    this.state = 'active',
    this.createdAt = 0,
    this.closedAt = 0,
    this.checks = const [],
    this.ack,
    this.reportedSummary = '',
    this.reportedAt = 0,
  });
  bool get active => state == 'active';
  /// Review and research are judged by the supervisor, never by checks.
  bool get acknowledgeable => kind == 'review' || kind == 'research';
  factory Assignment.fromJson(Json j) {
    final k = jStr(j['kind'], 'code');
    return Assignment(
      id: jStr(j['id']),
      agentId: jStr(j['agent_id']),
      seq: jInt(j['seq']),
      goal: jStr(j['goal']),
      scope: jStr(j['scope']),
      acceptance: jStr(j['acceptance']),
      kind: k == 'review' || k == 'research' ? k : 'code',
      baseHead: jStr(j['base_head']),
      state: jStr(j['state'], 'active'),
      createdAt: jInt(j['created_at']),
      closedAt: jInt(j['closed_at']),
      checks: jList(j['checks'], AssignmentCheck.fromJson),
      ack: j['ack'] is Map ? AssignmentAck.fromJson(jMap(j['ack'])) : null,
      reportedSummary: jStr(j['reported_summary']),
      reportedAt: jInt(j['reported_at']),
    );
  }
}

/// Per-check state. Anything the client does not know counts as [missing], never as passing.
enum CheckState { passed, failed, interrupted, running, missing, stale }

CheckState checkStateOf(String s) => switch (s) {
      'passed' => CheckState.passed,
      'failed' => CheckState.failed,
      'interrupted' => CheckState.interrupted,
      'running' => CheckState.running,
      'stale' => CheckState.stale,
      _ => CheckState.missing,
    };

class VerificationCheck {
  final String label, command, taskId, reason;
  final CheckState state;
  const VerificationCheck({this.label = '', this.command = '', this.state = CheckState.missing, this.taskId = '', this.reason = ''});
  factory VerificationCheck.fromJson(Json j) => VerificationCheck(
        label: jStr(j['label']),
        command: jStr(j['command']),
        state: checkStateOf(jStr(j['state'])),
        taskId: jStr(j['task_id']),
        reason: jStr(j['reason']),
      );
}

/// `GET /agents/{id}/verification`. Derived on the backend; the client only shows it.
class Verification {
  /// `none` (no active assignment), `verified`, `unverified` or `reviewed`.
  final String state;
  final String assignmentId, kind;
  /// The assignment's number, and whether it is no longer active (set on `?assignment=` verdicts).
  final int assignmentSeq;
  final bool superseded;
  final List<String> reasons;
  final List<VerificationCheck> checks;
  final bool revisionOk;
  final String revisionHead;
  final int dirtyFiles;
  const Verification({
    this.state = 'none',
    this.assignmentId = '',
    this.kind = '',
    this.assignmentSeq = 0,
    this.superseded = false,
    this.reasons = const [],
    this.checks = const [],
    this.revisionOk = false,
    this.revisionHead = '',
    this.dirtyFiles = 0,
  });
  /// Only the states the API names pass through; anything else is `unverified` (fail closed).
  factory Verification.fromJson(Json j) {
    final raw = jStr(j['state'], 'none');
    final rev = jMap(j['revision']);
    return Verification(
      state: const {'none', 'verified', 'unverified', 'reviewed'}.contains(raw) ? raw : 'unverified',
      assignmentId: jStr(j['assignment_id']),
      kind: jStr(j['kind']),
      assignmentSeq: jInt(j['assignment_seq']),
      superseded: j['superseded'] == true,
      reasons: jStrs(j['reasons']),
      checks: jList(j['checks'], VerificationCheck.fromJson),
      revisionOk: rev['ok'] == true,
      revisionHead: jStr(rev['head']),
      dirtyFiles: jInt(rev['dirty_files']),
    );
  }
}
