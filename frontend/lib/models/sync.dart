import 'package:meowstro/models/json.dart';

/// `GET /sync/status` (also the answer of `POST /sync/run`): one entry per paired peer.
class SyncStatus {
  final String nodeId;
  final List<SyncPeer> peers;
  const SyncStatus({this.nodeId = '', this.peers = const []});
  factory SyncStatus.fromJson(Json j) => SyncStatus(
    nodeId: jStr(j['node_id']),
    peers: jList(j['peers'], SyncPeer.fromJson),
  );

  /// The peer with [nodeId], or null when that node is not paired.
  SyncPeer? peer(String nodeId) {
    for (final p in peers) {
      if (p.nodeId == nodeId) return p;
    }
    return null;
  }
}

/// A paired node's memory repo sync. `ops` is reserved for stage 2 and not read.
class SyncPeer {
  final String nodeId, name;
  final bool online;
  final SyncMemory memory;
  const SyncPeer({
    required this.nodeId,
    this.name = '',
    this.online = true,
    this.memory = const SyncMemory(),
  });
  factory SyncPeer.fromJson(Json j) => SyncPeer(
    nodeId: jStr(j['node_id']),
    name: jStr(j['name']),
    online: jStr(j['status'], 'online') == 'online',
    memory: SyncMemory.fromJson(jMap(j['memory'])),
  );
}

class SyncMemory {
  final String tip, error;

  /// Unix ms of the last successful pull and merge (0 = never).
  final int okAt, attemptAt;
  final bool syncing;
  const SyncMemory({
    this.tip = '',
    this.okAt = 0,
    this.attemptAt = 0,
    this.error = '',
    this.syncing = false,
  });
  factory SyncMemory.fromJson(Json j) => SyncMemory(
    tip: jStr(j['tip']),
    okAt: jInt(j['ok_at']),
    attemptAt: jInt(j['attempt_at']),
    error: jStr(j['error']),
    syncing: j['syncing'] == true,
  );
}
