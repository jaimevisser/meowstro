import 'package:meowstro/models/json.dart';
import 'package:meowstro/models/worker.dart';

class NodeCaps {
  final String os, arch, dockerMode;
  final bool inContainer, git, gh, browser;
  /// Null when the node does not advertise worker capabilities (not a worker, or an older node).
  final WorkerCaps? worker;
  const NodeCaps({this.os = '', this.arch = '', this.dockerMode = 'none', this.inContainer = false, this.git = false, this.gh = false, this.browser = false, this.worker});
  factory NodeCaps.fromJson(Json j) => NodeCaps(
        os: jStr(j['os']),
        arch: jStr(j['arch']),
        dockerMode: jStr(jMap(j['docker'])['mode'], 'none'),
        inContainer: j['in_container'] == true,
        git: j['git'] == true,
        gh: j['gh'] == true,
        browser: j['browser'] == true,
        worker: j['worker'] is Map ? WorkerCaps.fromJson(jMap(j['worker'])) : null,
      );
}

class MNode {
  final String id, name, url, status;
  final bool isSelf;
  final NodeCaps caps;
  final int lastSeenAt;
  /// Short fingerprint of the pinned node key ("" = none, e.g. this node or an unpinned peer).
  final String fingerprint;
  /// The peer presents another key than the pinned one: no sync or secrets until it is removed and re-paired.
  final bool keyChanged;
  const MNode({required this.id, required this.name, this.url = '', this.status = 'offline', this.isSelf = false, this.caps = const NodeCaps(), this.lastSeenAt = 0, this.fingerprint = '', this.keyChanged = false});
  bool get online => status == 'online';
  factory MNode.fromJson(Json j) => MNode(
        id: jStr(j['id']),
        name: jStr(j['name']),
        url: jStr(j['url']),
        status: jStr(j['status'], 'offline'),
        isSelf: j['is_self'] == true,
        caps: NodeCaps.fromJson(jMap(j['capabilities'])),
        lastSeenAt: jInt(j['last_seen_at']),
        fingerprint: jStr(j['fingerprint']),
        keyChanged: j['key_changed'] == true,
      );
}

/// The node's keep-awake setting (`GET/PUT /settings/keep-awake`): [keepAwake] is the switch, [keepingAwake] whether the
/// node holds the Mac awake right now (a cat or task is working).
class KeepAwakeSettings {
  final bool keepAwake, keepingAwake;
  const KeepAwakeSettings({this.keepAwake = true, this.keepingAwake = false});
  factory KeepAwakeSettings.fromJson(Json j) => KeepAwakeSettings(keepAwake: j['keep_awake'] != false, keepingAwake: j['keeping_awake'] == true);
  Json toJson() => {'keep_awake': keepAwake};
}

/// `GET /nodes/{id}/credential`: how the app talks to a paired peer directly. [token] is the peer's pairing key: keep it
/// in memory only, never log or store it ([toString] leaves it out).
class NodeCredential {
  final String url, token;
  const NodeCredential({required this.url, required this.token});
  factory NodeCredential.fromJson(Json j) => NodeCredential(url: jStr(j['url']), token: jStr(j['token']));
  @override
  String toString() => 'NodeCredential($url)';
}
