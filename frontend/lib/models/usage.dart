import 'package:meowstro/models/json.dart';

/// Token use of one cat turn (the `usage` block of a `usage` transcript row). Copilot turns carry [credits] instead of tokens.
class TurnUsage {
  final int input, output, cacheRead, cacheWrite, context;
  final String model;
  /// AI credits of the turn (Copilot); null for other providers and when Copilot's figure is unknown.
  final double? credits;
  const TurnUsage({this.input = 0, this.output = 0, this.cacheRead = 0, this.cacheWrite = 0, this.context = 0, this.model = '', this.credits});
  /// Tokens the turn is charged for: input, cache writes and output (cache reads are left out).
  int get billed => input + cacheWrite + output;
  /// Whether any token count was reported.
  bool get hasTokens => input + output + cacheRead + cacheWrite > 0;
  /// The usage block in a row's content, or null when there is none.
  static TurnUsage? fromContent(dynamic content) {
    if (content is! List) return null;
    for (final b in content) {
      if (b is Map && b['type'] == 'usage') {
        return TurnUsage(
          input: jInt(b['input']),
          output: jInt(b['output']),
          cacheRead: jInt(b['cache_read']),
          cacheWrite: jInt(b['cache_write']),
          context: jInt(b['context']),
          model: jStr(b['model']),
          credits: b['credits'] is num ? (b['credits'] as num).toDouble() : null,
        );
      }
    }
    return null;
  }
}

class UsageWindow {
  final String window;
  final double used, quota, percent;
  final int resetsAt;
  const UsageWindow(this.window, this.used, this.quota, this.percent, this.resetsAt);
  factory UsageWindow.fromJson(Json j) {
    final used = jDouble(j['used']), quota = jDouble(j['quota']);
    final pct = j['percent'] != null ? jDouble(j['percent']) : (quota > 0 ? used / quota * 100 : 0.0);
    return UsageWindow(jStr(j['window']), used, quota, pct, jInt(j['resets_at']));
  }
}

class Usage {
  final String accountId, label, error;
  final List<UsageWindow> windows;
  const Usage(this.accountId, this.label, this.windows, {this.error = ''});
  factory Usage.fromJson(Json j) => Usage(jStr(j['account_id']), jStr(j['label']), jList(j['windows'], UsageWindow.fromJson), error: jStr(j['error']));
}
