import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/sync_logic.dart' show syncAgo;

/// The cat's active assignment (the newest one still open), or null.
Assignment? activeAssignment(List<Assignment> all) {
  Assignment? best;
  for (final a in all) {
    if (a.active && (best == null || a.seq > best.seq)) best = a;
  }
  return best;
}

/// The chip text of a verification state. Only `verified` reads as verified, and only when the API says so.
String verificationChipText(String state) => switch (state) {
      'verified' => 'Verified',
      'reviewed' => 'Reviewed',
      'none' => 'No assignment',
      _ => 'Unverified',
    };

String checkStateText(CheckState s) => switch (s) {
      CheckState.passed => 'passed',
      CheckState.failed => 'failed',
      CheckState.interrupted => 'interrupted',
      CheckState.running => 'running',
      CheckState.missing => 'missing',
      CheckState.stale => 'stale',
    };

/// The legacy Ack is offered only when the API says the supervisor_review is decided by `ack` (legacy review or research without requirements).
bool canAcknowledge(Assignment? a, Verification v) => a != null && a.active && v.completion.path == 'ack' && v.state != 'reviewed';

/// "Reviewed by user 3 min ago" with the note, when there is one.
String ackLine(AssignmentAck ack, int nowMs) {
  final by = ack.by.isEmpty ? 'someone' : ack.by;
  final when = ack.at > 0 ? ' ${syncAgo(ack.at, nowMs)}' : '';
  return 'Reviewed by $by$when${ack.note.isEmpty ? '' : ' · "${ack.note}"'}';
}

/// Events of one cat that can change its assignments or verdict: a report, a task or revision change, a turn, a message.
/// The open Assignment tab refetches that cat only, so it does not depend on `assignment.updated` being published.
bool affectsAssignments(ApiEvent e) {
  if (e.agentId.isEmpty || e.type == 'task.output') return false; // streamed output changes no verdict
  const prefixes = ['assignment.', 'agent.', 'task.', 'message.', 'cat_message.', 'feed.'];
  return prefixes.any(e.type.startsWith) || e.type.contains('revision') || e.type.contains('report');
}

/// The verdict that belongs to [a]. The API labels a verdict with its assignment; an unlabelled one (older API) belongs to the active
/// assignment. Anything else, and `none`, is not a verdict for [a]: null.
Verification? verdictFor(Assignment a, Verification v) {
  if (v.state == 'none') return null;
  if (v.assignmentId.isNotEmpty) return v.assignmentId == a.id ? v : null;
  return a.active ? v : null;
}

/// The shown text when an assignment has no report.
const notReported = 'Not reported';

/// The cat's report on [a], or "Not reported" when it has none (or an empty one). Never the cat's current status.
String reportedSummary(Assignment a) => a.reportedSummary.trim().isEmpty ? notReported : a.reportedSummary;

/// The newest closed assignment (the one the active assignment replaced), or null.
Assignment? latestClosed(List<Assignment> all) {
  Assignment? best;
  for (final a in all) {
    if (!a.active && (best == null || a.seq > best.seq)) best = a;
  }
  return best;
}

/// The verdict state as shown. While any requirement is open (pending, failed or returned) nothing reads as verified or reviewed.
/// Evidence is a claim, so a completion made only of evidence (no decision type, no check) never reads as reviewed.
String displayVerificationState(Verification v) {
  if (v.state == 'none') return v.state;
  final open = v.completion.requirements.any((r) => r.state != RequirementStatus.satisfied);
  if (open) return 'unverified';
  final decided = v.completion.requirements.any((r) => const {'check', 'supervisor_review', 'peer_review', 'human_signoff'}.contains(r.type));
  if (v.state == 'reviewed' && v.completion.requirements.isNotEmpty && !decided) return 'unverified';
  return v.state;
}

/// Complete only when the API says satisfied, there is at least one requirement and every one is satisfied. An empty set is never complete.
bool completionSatisfied(Completion c) => c.state == 'satisfied' && c.requirements.isNotEmpty && c.requirements.every((r) => r.state == RequirementStatus.satisfied);

/// The decision as read in the history: approve is Approved, return is Returned for changes.
String reviewDecisionText(AssignmentReview r) => switch (r.decision) {
      'approve' => 'Approved',
      'return' => 'Returned for changes',
      _ => r.decision,
    };

/// The completion line. A returned submission reads as waiting for the cat to resubmit.
String completionText(Completion c) {
  if (completionSatisfied(c)) return 'Complete';
  if (c.state == 'returned') return 'Returned for changes, waiting for resubmission';
  return 'Incomplete';
}

String requirementTypeText(String type) => switch (type) {
      'check' => 'Check',
      'supervisor_review' => 'Supervisor review',
      'evidence' => 'Evidence',
      'peer_review' => 'Peer review',
      'human_signoff' => 'Sign-off',
      _ => type,
    };

/// The label of a claimed reference. Claims are shown as claims: the kind is a label, never a verified check. An unknown kind is labelled as such, never trusted.
String evidenceKindText(String kind) => switch (kind) {
      'file' => 'File',
      'link' => 'Link',
      'commit' => 'Commit',
      'note' => 'Note',
      _ => 'Unknown kind',
    };

/// A review on an older submission than the completion's: it shows as stale and never counts.
bool isStaleReview(AssignmentReview r, Completion c) => r.submission != c.submission;

/// The state text of a requirement. A pending one on a returned submission is closed, not waiting: nothing can decide it until the cat reports again.
String requirementStatusText(RequirementState r, {bool closed = false}) => switch (r.state) {
      RequirementStatus.satisfied => 'Satisfied',
      RequirementStatus.failed => 'Failed',
      RequirementStatus.returned => 'Returned for changes',
      RequirementStatus.pending when closed => 'Closed by return',
      RequirementStatus.pending => switch (r.type) {
          'supervisor_review' => 'Waiting for review',
          'peer_review' => 'Waiting for peer review',
          'human_signoff' => 'Waiting for sign-off',
          'evidence' => 'Waiting for evidence',
          _ => 'Pending',
        },
    };

/// A decision (Approve/Return) is offered only when the report on screen, the completion and the assignment id are one snapshot:
/// the same assignment, and the same submission number on the assignment and on its completion.
bool sameSnapshot(Assignment a, Verification v) => v.assignmentId.isNotEmpty && v.assignmentId == a.id && a.submission > 0 && a.submission == v.completion.submission;

/// Which requirement types the user decides on the current completion. supervisor_review only on the `review` path; human_signoff always
/// (through /signoff, never /review). peer_review is decided only over MCP by its reviewer, so it is never decidable here.
bool _decidable(String type, String path) => type == 'human_signoff' || (type == 'supervisor_review' && path == 'review');

/// A sign-off goes to its own endpoint; every other decision goes to /review.
bool isSignoff(String type) => type == 'human_signoff';

/// The reviewer a requirement names in the assignment as declared (`params.reviewer`), or empty.
String designatedReviewer(Assignment? a, String requirementId) {
  if (a == null) return '';
  for (final d in a.requirements) {
    if (d.id == requirementId) return d.reviewer;
  }
  return '';
}

/// The reviewer as shown: the name of the cat it refers to (by id or name), else the reference itself.
String reviewerLabel(String reviewer, List<Agent> agents) {
  if (reviewer.isEmpty) return 'not named';
  for (final g in agents) {
    if (g.id == reviewer || g.name == reviewer) return g.name;
  }
  return reviewer;
}

/// A return closes every decision on the submission: no control shows until the cat resubmits (the completion is no longer `returned`).
bool _decisionsOpen(Assignment a, Verification v) => a.active && v.completion.state != 'returned';

/// Approve/Return (and each G2 decision) for a pending requirement, on a snapshot that matches, while decisions are open.
bool canDecide(Assignment? a, Verification v, RequirementState r) =>
    a != null && _decisionsOpen(a, v) && r.state == RequirementStatus.pending && _decidable(r.type, v.completion.path) && sameSnapshot(a, v) && _rowCurrent(r, v);

/// A row that names its submission must name the completion's; a row without one (0, legacy) is not compared.
bool _rowCurrent(RequirementState r, Verification v) => r.submission == 0 || r.submission == v.completion.submission;

/// The requirement could be decided, but the screen's snapshot is not yet the same: the controls wait and the tab refetches.
/// Both at submission 0 on the same assignment is "No submission yet", not a mismatch: nothing waits and nothing refetches.
bool awaitingSnapshot(Assignment? a, Verification v, RequirementState r) =>
    a != null &&
    _decisionsOpen(a, v) &&
    r.state == RequirementStatus.pending &&
    _decidable(r.type, v.completion.path) &&
    (!sameSnapshot(a, v) || !_rowCurrent(r, v)) &&
    !(v.assignmentId == a.id && a.submission == 0 && v.completion.submission == 0);

/// What the tab says after a decision. Only a plain result is success; a saved decision whose message did not reach the cat,
/// or a repeat that recorded nothing new, is a warning.
class ReviewOutcome {
  final String text;
  final bool warning;
  const ReviewOutcome(this.text, {this.warning = false});
}

ReviewOutcome reviewOutcome(ReviewResult r, String decision) {
  if (r.delivered == false) {
    return ReviewOutcome(r.warning.isEmpty ? 'Decision saved, message not delivered' : r.warning, warning: true);
  }
  if (!r.changed) {
    return ReviewOutcome(r.warning.isEmpty ? 'Already recorded; delivery not retried' : r.warning, warning: true);
  }
  if (r.warning.isNotEmpty) return ReviewOutcome(r.warning, warning: true);
  return ReviewOutcome(decision == 'approve' ? 'Approved' : 'Returned for changes');
}
