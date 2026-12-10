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

Future<bool> _healthy(Uri base) async {
  final c = HttpClient()..connectionTimeout = const Duration(seconds: 1);
  try {
    final req = await c.getUrl(base.replace(path: '/healthz'));
    final res = await req.close().timeout(const Duration(seconds: 2));
    await res.drain<void>();
    return res.statusCode == 200;
  } catch (_) {
    return false;
  } finally {
    c.close(force: true);
  }
}

/// On macOS, start the bundled node helper (Meowstro.app/Contents/Library/LoginItems/MeowstroNode.app)
/// if no local node answers yet, then wait briefly for it.
Future<void> ensureLocalNode(String url) async {
  if (!Platform.isMacOS) return;
  final uri = Uri.tryParse(url);
  if (uri == null || (uri.host != '127.0.0.1' && uri.host != 'localhost')) return;
  if (await _healthy(uri)) return;
  final exe = Platform.resolvedExecutable;
  final i = exe.indexOf('.app/Contents/MacOS/');
  if (i < 0) return;
  final helper = '${exe.substring(0, i + 4)}/Contents/Library/LoginItems/MeowstroNode.app';
  if (!await Directory(helper).exists()) return;
  await Process.run('open', ['-g', helper]);
  for (var n = 0; n < 40; n++) {
    if (await _healthy(uri)) return;
    await Future<void>.delayed(const Duration(milliseconds: 200));
  }
}
