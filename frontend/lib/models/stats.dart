import 'package:meowstro/models/json.dart';

/// How often one MCP tool was called in the window of `GET /stats/tools`.
class ToolStat {
  final String name;
  final int calls, cats, avgResultChars, maxResultChars, lastUsed;
  /// Verbosity in UTF-8 bytes: the call's input JSON and the paired result text.
  final int totalInputBytes, avgInputBytes, maxInputBytes, totalResultBytes, avgResultBytes, maxResultBytes;
  /// Whether the toy is on for the cat (only sent when the request names one cat); null = not said.
  final bool? enabled;
  const ToolStat({
    required this.name,
    this.calls = 0,
    this.cats = 0,
    this.avgResultChars = 0,
    this.maxResultChars = 0,
    this.lastUsed = 0,
    this.totalInputBytes = 0,
    this.avgInputBytes = 0,
    this.maxInputBytes = 0,
    this.totalResultBytes = 0,
    this.avgResultBytes = 0,
    this.maxResultBytes = 0,
    this.enabled,
  });
  factory ToolStat.fromJson(Json j) => ToolStat(
        name: jStr(j['name']),
        calls: jInt(j['calls']),
        cats: jInt(j['cats']),
        avgResultChars: jInt(j['avg_result_chars']),
        maxResultChars: jInt(j['max_result_chars']),
        lastUsed: jInt(j['last_used']),
        totalInputBytes: jInt(j['total_input_bytes']),
        avgInputBytes: jInt(j['avg_input_bytes']),
        maxInputBytes: jInt(j['max_input_bytes']),
        totalResultBytes: jInt(j['total_result_bytes']),
        avgResultBytes: jInt(j['avg_result_bytes']),
        maxResultBytes: jInt(j['max_result_bytes']),
        enabled: j['enabled'] is bool ? j['enabled'] as bool : null,
      );
}

/// Tool use over the last `days` days: the tools that were called, and the ones never called.
/// Sums over the listed tools of `GET /stats/tools`.
class ToolTotals {
  final int calls, inputBytes, resultBytes;
  const ToolTotals({this.calls = 0, this.inputBytes = 0, this.resultBytes = 0});
  factory ToolTotals.fromJson(Json j) => ToolTotals(calls: jInt(j['calls']), inputBytes: jInt(j['input_bytes']), resultBytes: jInt(j['result_bytes']));
}

class ToolStats {
  final int days;
  final List<ToolStat> tools;
  final ToolTotals totals;
  /// The `sort` the server applied (only when one was asked for).
  final String sort;
  final List<String> neverCalled;
  /// Toys enabled for the cat (one-cat requests) that it did not call in the window.
  final List<String> enabledUnused;
  const ToolStats({this.days = 0, this.tools = const [], this.totals = const ToolTotals(), this.sort = '', this.neverCalled = const [], this.enabledUnused = const []});
  factory ToolStats.fromJson(Json j) => ToolStats(
        days: jInt(j['days']),
        tools: jList(j['tools'], ToolStat.fromJson),
        totals: j['totals'] is Map ? ToolTotals.fromJson(Map<String, dynamic>.from(j['totals'] as Map)) : const ToolTotals(),
        sort: jStr(j['sort']),
        neverCalled: jStrs(j['never_called']),
        enabledUnused: jStrs(j['enabled_unused']),
      );
}
