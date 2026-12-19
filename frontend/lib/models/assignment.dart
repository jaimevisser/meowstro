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

/// A reference the cat claims for its submission. Claimed, never checked or fetched: `kind` is file, link or commit.
class AssignmentEvidence {
  final String kind, ref, note;
  const AssignmentEvidence({this.kind = '', this.ref = '', this.note = ''});
  factory AssignmentEvidence.fromJson(Json j) => AssignmentEvidence(kind: jStr(j['kind']), ref: jStr(j['ref']), note: jStr(j['note']));
}

/// A requirement as declared on the assignment. `reviewer` is a peer_review's designated cat (id, or name when given that way).
class DeclaredRequirement {
  final String id, type, label, reviewer;
  const DeclaredRequirement({required this.id, this.type = '', this.label = '', this.reviewer = ''});
  factory DeclaredRequirement.fromJson(Json j) {
    final p = jMap(j['params']);
    return DeclaredRequirement(id: jStr(j['id']), type: jStr(j['type']), label: jStr(j['label']), reviewer: jStr(p['reviewer']));
  }
}

/// One explicit decision on a requirement. `submission` says which submission it decided: other than the current one, it is stale.
class AssignmentReview {
  final String requirement, decision, by, byId, note;
  final int submission, at;
  const AssignmentReview({this.requirement = '', this.decision = '', this.by = '', this.byId = '', this.note = '', this.submission = 0, this.at = 0});
  factory AssignmentReview.fromJson(Json j) => AssignmentReview(
        requirement: jStr(j['requirement']),
        decision: jStr(j['decision']),
        by: jStr(j['by']),
        byId: jStr(j['by_id']),
        note: jStr(j['note']),
        submission: jInt(j['submission']),
        at: jInt(j['at']),
      );
}

/// `GET /agents/{id}/assignments` item. Assignments are never edited; a new one closes the active one.
class Assignment {
  final String id, agentId, goal, scope, acceptance, constraints, baseHead;
  final int seq, createdAt, closedAt;
  /// Reports on this assignment so far (`submission`); the report shown here is submission N of it.
  final int submission;
  /// `code`, `review`, `research` or `general`. Unknown values count as `code`, the default.
  final String kind;
  /// `active` or `closed`.
  final String state;
  final List<AssignmentCheck> checks;
  final List<String> deliverables;
  final AssignmentAck? ack;
  /// The cat's last `report_done` on this assignment (a claim, never verification); empty when none.
  final String reportedSummary;
  final int reportedAt;
  /// The references the last report claimed (the current submission's claims); never verified.
  final List<AssignmentEvidence> evidence;
  /// Every explicit decision on this assignment, all submissions; the ones not on the current submission are stale.
  final List<AssignmentReview> reviews;
  /// The requirements as declared (empty = the defaults of the kind apply).
  final List<DeclaredRequirement> requirements;
  const Assignment({
    required this.id,
    this.agentId = '',
    this.seq = 0,
    this.goal = '',
    this.scope = '',
    this.acceptance = '',
    this.constraints = '',
    this.kind = 'code',
    this.baseHead = '',
    this.state = 'active',
    this.createdAt = 0,
    this.closedAt = 0,
    this.checks = const [],
    this.deliverables = const [],
    this.ack,
    this.reportedSummary = '',
    this.reportedAt = 0,
    this.submission = 0,
    this.evidence = const [],
    this.reviews = const [],
    this.requirements = const [],
  });
  bool get active => state == 'active';
  /// Review and research are acknowledged by the supervisor, never by checks.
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
      constraints: jStr(j['constraints']),
      kind: const {'review', 'research', 'general'}.contains(k) ? k : 'code',
      baseHead: jStr(j['base_head']),
      state: jStr(j['state'], 'active'),
      createdAt: jInt(j['created_at']),
      closedAt: jInt(j['closed_at']),
      checks: jList(j['checks'], AssignmentCheck.fromJson),
      deliverables: jStrs(j['deliverables']),
      ack: j['ack'] is Map ? AssignmentAck.fromJson(jMap(j['ack'])) : null,
      reportedSummary: jStr(j['reported_summary']),
      reportedAt: jInt(j['reported_at']),
      submission: jInt(j['submission']),
      evidence: jList(j['evidence'], AssignmentEvidence.fromJson),
      reviews: jList(j['reviews'], AssignmentReview.fromJson),
      requirements: jList(j['requirements'], DeclaredRequirement.fromJson),
    );
  }
}

/// Per-requirement state. Anything the client does not know counts as [pending], never as satisfied.
enum RequirementStatus { pending, satisfied, failed, returned }

RequirementStatus requirementStatusOf(String s) => switch (s) {
      'satisfied' => RequirementStatus.satisfied,
      'failed' => RequirementStatus.failed,
      'returned' => RequirementStatus.returned,
      _ => RequirementStatus.pending,
    };

/// One condition of completion for the current submission (`completion.requirements`).
class RequirementState {
  final String id, type, label, by, reason;
  /// The submission this state is about; a decision is only ever sent for the current one.
  final int submission;
  final RequirementStatus state;
  final int at;
  const RequirementState({
    required this.id,
    this.type = '',
    this.label = '',
    this.state = RequirementStatus.pending,
    this.submission = 0,
    this.by = '',
    this.at = 0,
    this.reason = '',
  });
  factory RequirementState.fromJson(Json j) => RequirementState(
        id: jStr(j['id']),
        type: jStr(j['type']),
        label: jStr(j['label']),
        state: requirementStatusOf(jStr(j['state'])),
        submission: jInt(j['submission']),
        by: jStr(j['by']),
        at: jInt(j['at']),
        reason: jStr(j['reason']),
      );
}

/// `verification.completion`, derived on the backend. Unknown states count as `incomplete`.
class Completion {
  /// `incomplete`, `satisfied` or `returned`.
  final String state;
  /// The current submission number (0 when nothing was reported yet).
  final int submission;
  final List<RequirementState> requirements;
  final List<String> reasons;
  /// How a supervisor_review is decided: `review` (Approve/Return on a submission) or `ack` (legacy Ack only). Empty when none applies.
  final String path;
  const Completion({this.state = 'incomplete', this.submission = 0, this.requirements = const [], this.reasons = const [], this.path = ''});
  factory Completion.fromJson(Json j) {
    final raw = jStr(j['state'], 'incomplete');
    final p = jStr(j['path']);
    return Completion(
      state: const {'incomplete', 'satisfied', 'returned'}.contains(raw) ? raw : 'incomplete',
      submission: jInt(j['submission']),
      requirements: jList(j['requirements'], RequirementState.fromJson),
      reasons: jStrs(j['reasons']),
      path: p == 'review' || p == 'ack' ? p : '',
    );
  }
}

/// `POST /agents/{id}/assignments/{aid}/review` result: the stored review (flat), `changed` (false for an identical repeat),
/// `delivered` (set only when a return tried to reach the cat; false = saved but not delivered) and `warning`.
class ReviewResult {
  final String decision, requirement, by, note;
  final int submission, at;
  /// Defaults to true: only a repeat of an identical decision says false.
  final bool changed;
  /// Null when the call did not try to deliver anything.
  final bool? delivered;
  final String warning;
  const ReviewResult({
    this.decision = '',
    this.requirement = '',
    this.submission = 0,
    this.by = '',
    this.note = '',
    this.at = 0,
    this.changed = true,
    this.delivered,
    this.warning = '',
  });
  factory ReviewResult.fromJson(Json j) => ReviewResult(
        decision: jStr(j['decision']),
        requirement: jStr(j['requirement']),
        submission: jInt(j['submission']),
        by: jStr(j['by']),
        note: jStr(j['note']),
        at: jInt(j['at']),
        changed: j['changed'] != false,
        delivered: j['delivered'] is bool ? j['delivered'] as bool : null,
        warning: jStr(j['warning']),
      );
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
  /// Reference only: no requirement depends on it, so it neither counts nor is required.
  final bool informational;
  const VerificationCheck({this.label = '', this.command = '', this.state = CheckState.missing, this.taskId = '', this.reason = '', this.informational = false});
  factory VerificationCheck.fromJson(Json j) => VerificationCheck(
        label: jStr(j['label']),
        command: jStr(j['command']),
        state: checkStateOf(jStr(j['state'])),
        taskId: jStr(j['task_id']),
        reason: jStr(j['reason']),
        informational: j['informational'] == true,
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
  final Completion completion;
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
    this.completion = const Completion(),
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
      completion: j['completion'] is Map ? Completion.fromJson(jMap(j['completion'])) : const Completion(),
    );
  }
}
