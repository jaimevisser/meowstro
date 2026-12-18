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

/// The shared-table lines of a peer, in order: synced time, changes behind, error, needs resync.
List<SyncLine> opsLinesFor(SyncPeer p, int nowMs) {
  final o = p.ops;
  if (o == null) return const [];
  final lines = <SyncLine>[
    o.okAt > 0
        ? SyncLine(
            'projects & canvas synced ${syncAgo(o.okAt, nowMs)}',
            SyncTone.ok,
          )
        : const SyncLine('projects & canvas not synced yet', SyncTone.idle),
    if (o.behind > 0) SyncLine('${o.behind} changes behind', SyncTone.syncing),
    if (o.error.isNotEmpty)
      SyncLine('projects & canvas sync failed: ${o.error}', SyncTone.failed),
    if (o.needsResync) const SyncLine('needs a full resync', SyncTone.failed),
  ];
  return [for (final l in lines) SyncLine(l.text, l.tone, dim: !p.online)];
}

String parkedText(int count) => count == 1
    ? '1 change could not be applied'
    : '$count changes could not be applied';

/// Replicated attachments still waiting for their bytes, and projects whose repo replica failed or diverged (Cat Trees card).
List<SyncLine> replicaSyncLines(SyncStatus s) => [
      if (s.blobsPending > 0)
        SyncLine('${s.blobsPending} replicated ${s.blobsPending == 1 ? 'image' : 'images'} waiting for bytes', SyncTone.syncing),
      for (final r in s.repos) ...[
        if (r.error.isNotEmpty) SyncLine('repo ${r.name} not synced: ${r.error}', SyncTone.failed),
        if (r.diverged.isNotEmpty) SyncLine('repo ${r.name} differs from its peer (${r.diverged.join(', ')} left alone)', SyncTone.failed),
      ],
    ];

/// Shown when a peer presents another key than the pinned one (`key_changed`).
const keyChangedText = 'identity changed, sync refused; remove and re-pair';

/// Shown when pairing answers `409 key_changed`.
const keyChangedPairText = "This node's identity changed since it was paired, so pairing is refused. Remove the old entry, then pair again.";

/// Shown when secrets wait for a node that holds them to come online.
const secretsPendingText = 'secrets pending: owner offline';

/// The warning on Remove: an unpaired node keeps the secrets it already received.
String unpairWarning(String name) =>
    '$name stops syncing with this node. It keeps the secrets it already received (account tokens, repo credentials, MCP env). '
    'Rotate those on the other nodes, then remove $name on every node.';

/// The key and secrets lines of a peer: a changed identity, and secrets that wait for an owner that is offline.
List<SyncLine> peerKeyLines(SyncPeer p) => [
      if (p.keyChanged) const SyncLine(keyChangedText, SyncTone.failed),
      if (p.secrets.deferred > 0) SyncLine(secretsPendingText, SyncTone.syncing, dim: !p.online),
    ];
