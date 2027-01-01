import 'package:meowstro/models/json.dart';

/// One suggested move of a cat to another provider account (docs/api.md "Balancing suggestions").
class BalanceSuggestion {
  final String agentId, agentName, fromAccountId, toAccountId, toProvider, toModel, reason;
  final double fromPercent, toPercent;
  /// When the target's shortest window resets (unix ms); null when unknown.
  final int? resetsAt;
  const BalanceSuggestion({
    required this.agentId,
    required this.agentName,
    required this.fromAccountId,
    required this.toAccountId,
    required this.toProvider,
    this.toModel = '',
    required this.reason,
    required this.fromPercent,
    required this.toPercent,
    this.resetsAt,
  });
  factory BalanceSuggestion.fromJson(Json j) => BalanceSuggestion(
        agentId: jStr(j['agent_id']),
        agentName: jStr(j['agent_name']),
        fromAccountId: jStr(j['from_account_id']),
        toAccountId: jStr(j['to_account_id']),
        toProvider: jStr(j['to_provider']),
        toModel: jStr(j['to_model']),
        reason: jStr(j['reason']),
        fromPercent: jDouble(j['from_percent']),
        toPercent: jDouble(j['to_percent']),
        resetsAt: j['resets_at'] == null ? null : jInt(j['resets_at']),
      );
}

/// An account left out of the ranking, with why (`?explain=1`).
class BalanceSkipped {
  final String accountId, label, reason;
  const BalanceSkipped({required this.accountId, this.label = '', required this.reason});
  factory BalanceSkipped.fromJson(Json j) => BalanceSkipped(accountId: jStr(j['account_id']), label: jStr(j['label']), reason: jStr(j['reason']));
}

/// `GET /usage/suggestions?explain=1`: the suggestions and the accounts that were skipped.
class BalanceExplain {
  final List<BalanceSuggestion> suggestions;
  final List<BalanceSkipped> skipped;
  const BalanceExplain({this.suggestions = const [], this.skipped = const []});
  factory BalanceExplain.fromJson(Json j) => BalanceExplain(
        suggestions: jList(j['suggestions'], BalanceSuggestion.fromJson),
        skipped: jList(j['skipped'], BalanceSkipped.fromJson),
      );
}

/// The node-local balancing thresholds (`GET/PUT /settings/balance`). Defaults 95 / 90 / 6 / 50 / 25, and
/// [autoSwitch] on: a cat whose account hits its usage limit moves to another account and carries on.
class BalanceSettings {
  final double exhaustedPct, nearPct, horizonHours, minHeadroomPct, spawnMinFreePct;
  final bool autoSwitch;
  const BalanceSettings({this.exhaustedPct = 95, this.nearPct = 90, this.horizonHours = 6, this.minHeadroomPct = 50, this.spawnMinFreePct = 25, this.autoSwitch = true});
  factory BalanceSettings.fromJson(Json j) => BalanceSettings(
        exhaustedPct: jDouble(j['exhausted_pct'], 95),
        nearPct: jDouble(j['near_pct'], 90),
        horizonHours: jDouble(j['horizon_hours'], 6),
        minHeadroomPct: jDouble(j['min_headroom_pct'], 50),
        spawnMinFreePct: jDouble(j['spawn_min_free_pct'], 25),
        autoSwitch: j['auto_switch'] != false,
      );
  Json toJson() => {
        'exhausted_pct': exhaustedPct,
        'near_pct': nearPct,
        'horizon_hours': horizonHours,
        'min_headroom_pct': minHeadroomPct,
        'spawn_min_free_pct': spawnMinFreePct,
        'auto_switch': autoSwitch,
      };
}
