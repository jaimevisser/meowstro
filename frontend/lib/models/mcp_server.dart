import 'package:meowstro/models/json.dart';

/// A user-defined MCP server from the node's registry (docs/api.md `/mcp-servers`). Env and header values are masked by the API.
class McpServer {
  final String name, type, command, url, description;
  final List<String> args;
  final Map<String, String> env, headers;

  /// Cats with this server enabled.
  final int usedBy;
  const McpServer({
    required this.name,
    this.type = 'stdio',
    this.command = '',
    this.args = const [],
    this.env = const {},
    this.url = '',
    this.headers = const {},
    this.description = '',
    this.usedBy = 0,
  });

  bool get isStdio => type != 'http';

  /// One-line summary of what starts or is reached.
  String get target => isStdio ? [command, ...args].join(' ') : url;

  factory McpServer.fromJson(Json j) => McpServer(
    name: jStr(j['name']),
    type: jStr(j['type'], 'stdio'),
    command: jStr(j['command']),
    args: jStrs(j['args']),
    env: _strMap(j['env']),
    url: jStr(j['url']),
    headers: _strMap(j['headers']),
    description: jStr(j['description']),
    usedBy: jInt(j['used_by']),
  );
}

Map<String, String> _strMap(Object? v) => {for (final e in jMap(v).entries) e.key: '${e.value}'};
