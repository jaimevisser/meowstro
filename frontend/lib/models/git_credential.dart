import 'package:meowstro/models/json.dart';

/// A repo credential (docs/api.md `GitCredential`). The token is never sent back, so none is held here.
class GitCredential {
  final String id, kind, label, host, username;
  final int createdAt;
  const GitCredential({required this.id, required this.kind, this.label = '', this.host = '', this.username = '', this.createdAt = 0});
  factory GitCredential.fromJson(Json j) => GitCredential(
        id: jStr(j['id']),
        kind: jStr(j['kind']),
        label: jStr(j['label']),
        host: jStr(j['host']),
        username: jStr(j['username']),
        createdAt: jInt(j['created_at']),
      );

  /// Hosts the backend defaults to when `host` is left out.
  static String defaultHost(String kind) => kind == 'gitlab' ? 'gitlab.com' : 'github.com';
}
