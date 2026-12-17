import 'package:meowstro/models/models.dart';

/// What the API returns in place of secret env and header values; sending it back keeps the stored value.
const kMaskedSecret = '********';

/// Placeholders the Playwright preset leaves for the user to replace; a form with one still in it is refused.
const kPlaywrightProfile = '<profile-path>';
const kPlaywrightBrowser = '<browser-path>';

final _nameRe = RegExp(r'^[a-z0-9_-]{1,32}$');
final _placeholderRe = RegExp(r'^<.+>$');

/// One env or header row of the form. Mutable so the rows can be edited in place.
class KeyValue {
  String key, value;
  KeyValue([this.key = '', this.value = '']);
}

/// Editable state of the MCP server form, with the conversions to and from the API body.
class McpServerDraft {
  String name, type, command, url, description;

  /// One argument per line in the form.
  String argsText;
  List<KeyValue> env, headers;

  McpServerDraft({this.name = '', this.type = 'stdio', this.command = '', this.argsText = '', this.url = '', this.description = '', List<KeyValue>? env, List<KeyValue>? headers})
    : env = env ?? [],
      headers = headers ?? [];

  factory McpServerDraft.fromServer(McpServer s) => McpServerDraft(
    name: s.name,
    type: s.isStdio ? 'stdio' : 'http',
    command: s.command,
    argsText: s.args.join('\n'),
    url: s.url,
    description: s.description,
    env: _rows(s.env),
    headers: _rows(s.headers),
  );

  /// The Playwright preset from the docs: drives the user's own browser through its extension.
  factory McpServerDraft.playwright() => McpServerDraft(
    name: 'playwright',
    command: 'npx',
    argsText: ['@playwright/mcp@latest', '--extension', '--user-data-dir', kPlaywrightProfile].join('\n'),
    description: 'Playwright driving your own browser',
    env: [KeyValue('PLAYWRIGHT_MCP_EXECUTABLE_PATH', kPlaywrightBrowser)],
  );

  static List<KeyValue> _rows(Map<String, String> m) => [for (final e in m.entries) KeyValue(e.key, e.value)];

  bool get isStdio => type != 'http';

  List<String> get args => [
    for (final l in argsText.split('\n'))
      if (l.trim().isNotEmpty) l.trim(),
  ];

  /// The first problem with the form, or null when it can be saved.
  String? validate() {
    final n = name.trim();
    if (!_nameRe.hasMatch(n)) {
      return 'Name: 1-32 characters, lowercase letters, digits, - or _';
    }
    if (n == 'meowstro') {
      return '"meowstro" is reserved';
    }
    if (isStdio) {
      if (command.trim().isEmpty) {
        return 'Command is required';
      }
    } else {
      final u = Uri.tryParse(url.trim());
      if (u == null || !(u.scheme == 'http' || u.scheme == 'https') || u.host.isEmpty) {
        return 'URL must start with http:// or https://';
      }
    }
    final values = [isStdio ? command.trim() : url.trim(), ...args, ...(isStdio ? env : headers).map((e) => e.value.trim())];
    if (values.any(_placeholderRe.hasMatch)) {
      return 'Replace the <placeholder> values';
    }
    final label = isStdio ? 'Env' : 'Header';
    final keys = (isStdio ? env : headers).where((e) => e.key.trim().isNotEmpty || e.value.isNotEmpty);
    if (keys.any((e) => e.key.trim().isEmpty)) {
      return '$label rows need a key';
    }
    final names = keys.map((e) => e.key.trim()).toList();
    if (names.toSet().length != names.length) {
      return '$label keys must be unique';
    }
    return null;
  }

  /// The PUT body. Fields of the other transport are sent empty, as the API requires.
  Json toBody() {
    Map<String, String> map(List<KeyValue> rows) => {
      for (final e in rows)
        if (e.key.trim().isNotEmpty) e.key.trim(): e.value,
    };
    if (isStdio) {
      return {'type': 'stdio', 'command': command.trim(), 'args': args, 'env': map(env), 'url': '', 'headers': <String, String>{}, 'description': description.trim()};
    }
    return {'type': 'http', 'command': '', 'args': <String>[], 'env': <String, String>{}, 'url': url.trim(), 'headers': map(headers), 'description': description.trim()};
  }
}

/// The picked names the registry still has. A name deleted elsewhere is dropped before a save, since the API refuses unknown names.
Set<String> registeredNames(Set<String> picked, List<McpServer> registry) => {
  for (final s in registry)
    if (picked.contains(s.name)) s.name,
};
