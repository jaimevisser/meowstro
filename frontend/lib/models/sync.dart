import 'package:meowstro/models/json.dart';

/// `GET /sync/status` (also the answer of `POST /sync/run`): one entry per paired peer.
class SyncStatus {
  final String nodeId;
  final List<SyncPeer> peers;

  /// Shared-table ops that could not be applied yet (retried every round).
  final List<ParkedChange> parked;

  /// Replicated attachments whose bytes are not here yet.
  final int blobsPending;

  /// Projects whose repo replica failed to refresh, or whose branches differ from the peer's.
  final List<SyncRepo> repos;

  /// Secrets this node should hold but does not yet (a node holding them has to be online).
  final int secretsMissing;
  const SyncStatus({
    this.nodeId = '',
    this.peers = const [],
    this.parked = const [],
    this.blobsPending = 0,
    this.repos = const [],
    this.secretsMissing = 0,
  });
  factory SyncStatus.fromJson(Json j) => SyncStatus(
    nodeId: jStr(j['node_id']),
    peers: jList(j['peers'], SyncPeer.fromJson),
    parked: jList(j['parked'], ParkedChange.fromJson),
    blobsPending: jInt(j['blobs_pending']),
    repos: jList(j['repos'], SyncRepo.fromJson),
    secretsMissing: jInt(j['secrets_missing']),
  );

  /// The peer with [nodeId], or null when that node is not paired.
  SyncPeer? peer(String nodeId) {
    for (final p in peers) {
      if (p.nodeId == nodeId) return p;
    }
    return null;
  }
}

/// A paired node's sync: the memory repo and the shared tables (`ops`, null before stage 2 answers).
class SyncPeer {
  final String nodeId, name;
  final bool online;
  final SyncMemory memory;
  final SyncOps? ops;
  final SyncSecrets secrets;
  final String fingerprint;
  final bool keyChanged, registered;
  const SyncPeer({
    required this.nodeId,
    this.name = '',
    this.online = true,
    this.memory = const SyncMemory(),
    this.ops,
    this.secrets = const SyncSecrets(),
    this.fingerprint = '',
    this.keyChanged = false,
    this.registered = false,
  });
  factory SyncPeer.fromJson(Json j) => SyncPeer(
    nodeId: jStr(j['node_id']),
    name: jStr(j['name']),
    online: jStr(j['status'], 'online') == 'online',
    memory: SyncMemory.fromJson(jMap(j['memory'])),
    ops: j['ops'] is Map ? SyncOps.fromJson(jMap(j['ops'])) : null,
    secrets: SyncSecrets.fromJson(jMap(j['secrets'])),
    fingerprint: jStr(j['fingerprint']),
    keyChanged: j['key_changed'] == true,
    registered: j['registered'] == true,
  );
}

/// What the last secrets pull from a peer did; `deferred` envelopes wait for an account or credential row.
class SyncSecrets {
  final int okAt, applied, deferred;
  final String error;
  const SyncSecrets({this.okAt = 0, this.applied = 0, this.deferred = 0, this.error = ''});
  factory SyncSecrets.fromJson(Json j) => SyncSecrets(
    okAt: jInt(j['ok_at']),
    applied: jInt(j['applied']),
    deferred: jInt(j['deferred']),
    error: jStr(j['error']),
  );
}

/// Shared tables (projects, canvas, git credentials, settings) pulled from a peer.
class SyncOps {
  /// Unix ms of the last successful ops pull (0 = never).
  final int okAt;

  /// Ops the peer still has that this node is missing (0 = caught up).
  final int behind;
  final bool needsResync;
  final String error;
  const SyncOps({
    this.okAt = 0,
    this.behind = 0,
    this.needsResync = false,
    this.error = '',
  });
  factory SyncOps.fromJson(Json j) => SyncOps(
    okAt: jInt(j['ok_at']),
    behind: jInt(j['behind']),
    needsResync: j['needs_resync'] == true,
    error: jStr(j['error']),
  );
}

/// A project's repo replica that needs attention (`error`) or whose local branches were left alone (`diverged`).
class SyncRepo {
  final String projectId, name, error;
  final List<String> diverged;
  const SyncRepo({this.projectId = '', this.name = '', this.error = '', this.diverged = const []});
  factory SyncRepo.fromJson(Json j) => SyncRepo(
    projectId: jStr(j['project_id']),
    name: jStr(j['name']),
    error: jStr(j['error']),
    diverged: jStrs(j['diverged']),
  );
}

/// An op that could not be applied yet; `origin` is the node that wrote it.
class ParkedChange {
  final String origin, table, pk, error;
  final int seq, at;
  const ParkedChange({
    this.origin = '',
    this.seq = 0,
    this.table = '',
    this.pk = '',
    this.error = '',
    this.at = 0,
  });
  factory ParkedChange.fromJson(Json j) => ParkedChange(
    origin: jStr(j['origin']),
    seq: jInt(j['seq']),
    table: jStr(j['table']),
    pk: jStr(j['pk']),
    error: jStr(j['error']),
    at: jInt(j['at']),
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
