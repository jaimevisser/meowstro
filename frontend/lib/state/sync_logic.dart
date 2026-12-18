import 'package:meowstro/models/models.dart';

/// Visual tone of a peer's memory sync line.
enum SyncTone { ok, failed, syncing, idle }

class SyncLine {
  final String text;
  final SyncTone tone;

  /// The peer is offline: the line is greyed and keeps the last sync time.
  final bool dim;
  const SyncLine(this.text, this.tone, {this.dim = false});
}

/// "12 s ago", "3 min ago", "2 h ago", "4 d ago". Future times read as "0 s ago".
String syncAgo(int atMs, int nowMs) {
  final s = ((nowMs - atMs) / 1000).floor().clamp(0, 1 << 31);
  if (s < 60) return '$s s ago';
  if (s < 3600) return '${s ~/ 60} min ago';
  if (s < 86400) return '${s ~/ 3600} h ago';
  return '${s ~/ 86400} d ago';
}

/// The one-line memory sync state of a peer: syncing beats an error, an error beats "synced".
SyncLine syncLineFor(SyncPeer p, int nowMs) {
  final m = p.memory;
  final ago = m.okAt > 0 ? syncAgo(m.okAt, nowMs) : '';
  final SyncLine line;
  if (m.syncing) {
    line = SyncLine(
      ago.isEmpty ? 'memory syncing…' : 'memory syncing… (synced $ago)',
      SyncTone.syncing,
    );
  } else if (m.error.isNotEmpty) {
    line = SyncLine(
      'memory sync failed: ${m.error}${ago.isEmpty ? '' : ' · synced $ago'}',
      SyncTone.failed,
    );
  } else if (ago.isNotEmpty) {
    line = SyncLine('memory synced $ago', SyncTone.ok);
  } else {
    line = const SyncLine('memory not synced yet', SyncTone.idle);
  }
  return SyncLine(line.text, line.tone, dim: !p.online);
}
