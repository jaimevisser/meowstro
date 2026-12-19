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

/// The supervisor may acknowledge an open review or research assignment that is not yet reviewed.
bool canAcknowledge(Assignment? a, Verification v) => a != null && a.active && a.acknowledgeable && a.ack == null && v.state != 'reviewed';

/// "Reviewed by user 3 min ago" with the note, when there is one.
String ackLine(AssignmentAck ack, int nowMs) {
  final by = ack.by.isEmpty ? 'someone' : ack.by;
  final when = ack.at > 0 ? ' ${syncAgo(ack.at, nowMs)}' : '';
  return 'Reviewed by $by$when${ack.note.isEmpty ? '' : ' · "${ack.note}"'}';
}
