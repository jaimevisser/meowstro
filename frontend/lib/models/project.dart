import 'package:meowstro/models/git_credential.dart';
import 'package:meowstro/models/json.dart';

class Replica {
  final String nodeId, nodeName;
  final int syncedAt;
  const Replica(this.nodeId, this.nodeName, this.syncedAt);
  factory Replica.fromJson(Json j) => Replica(jStr(j['node_id']), jStr(j['node_name']), jInt(j['synced_at']));
}

class Project {
  final String id, name, upstreamKind, upstreamUrl, defaultBranch, context;
  final Json settings;
  final int agentCount;
  final List<Replica> replicas;
  /// The explicit repo credential choice; '' = automatic (match by host, else the ambient gh login).
  final String gitCredentialId;
  /// The credential actually used (read-only, resolved by the backend); null when none applies.
  final GitCredential? gitCredential;
  const Project({
    required this.id,
    required this.name,
    this.upstreamKind = 'none',
    this.upstreamUrl = '',
    this.defaultBranch = 'main',
    this.context = '',
    this.settings = const {},
    this.agentCount = 0,
    this.replicas = const [],
    this.gitCredentialId = '',
    this.gitCredential,
  });
  factory Project.fromJson(Json j) => Project(
        id: jStr(j['id']),
        name: jStr(j['name']),
        upstreamKind: jStr(j['upstream_kind'], 'none'),
        upstreamUrl: jStr(j['upstream_url']),
        defaultBranch: jStr(j['default_branch'], 'main'),
        context: jStr(j['context']),
        settings: jMap(j['settings']),
        agentCount: jInt(j['agent_count']),
        replicas: jList(j['replicas'], Replica.fromJson),
        gitCredentialId: jStr(j['git_credential_id']),
        gitCredential: j['git_credential'] is Map ? GitCredential.fromJson(jMap(j['git_credential'])) : null,
      );
}

class Changes {
  final int files, added, removed;
  const Changes([this.files = 0, this.added = 0, this.removed = 0]);
  factory Changes.fromJson(Json j) => Changes(jInt(j['files']), jInt(j['added']), jInt(j['removed']));
}
