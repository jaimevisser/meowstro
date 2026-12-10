import 'dart:io';

/// Reads the node's local token (macOS app convenience).
Future<String?> readLocalToken() async {
  try {
    final home = Platform.environment['HOME'];
    if (home == null) return null;
    String path;
    if (Platform.isMacOS) {
      path = '$home/Library/Application Support/Meowstro/local-token';
    } else if (Platform.isLinux) {
      path = '${Platform.environment['XDG_DATA_HOME'] ?? '$home/.local/share'}/meowstro/local-token';
    } else {
      return null;
    }
    final f = File(path);
    if (!await f.exists()) return null;
    final t = (await f.readAsString()).trim();
    return t.isEmpty ? null : t;
  } catch (_) {
    return null;
  }
}
