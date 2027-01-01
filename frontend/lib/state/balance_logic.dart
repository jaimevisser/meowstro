import 'package:meowstro/models/models.dart';

/// Why [s] is not a usable set of balancing thresholds, mirroring the node's rule (docs/api.md "Balancing suggestions"):
/// `1 <= near <= exhausted <= 100`, `0 < horizon <= 168`, `0 <= headroom < 100`. Null when valid.
String? balanceError(BalanceSettings s) {
  if (s.exhaustedPct < 1 || s.exhaustedPct > 100) return 'Exhausted must be from 1 to 100.';
  if (s.nearPct < 1 || s.nearPct > s.exhaustedPct) return 'Near must be from 1 up to the exhausted value.';
  if (s.horizonHours < 1 || s.horizonHours > 168) return 'Horizon must be from 1 to 168 hours.';
  if (s.minHeadroomPct < 0 || s.minHeadroomPct >= 100) return 'Min headroom must be from 0 to 99%.';
  if (s.spawnMinFreePct < 0 || s.spawnMinFreePct >= 100) return 'Spawn min free must be from 0 to 99%.';
  return null;
}

/// Headline of the usage chip and the list: "1 suggested move", "3 suggested moves", or "No suggested moves".
String suggestedMovesLabel(int n) => n == 0 ? 'No suggested moves' : '$n suggested move${n == 1 ? '' : 's'}';

/// A cat can be moved only while idle or done (finished); the node filters suggestions the same way, but it may have started work since.
bool canMoveCat(Agent? a) => a != null && (a.status == 'idle' || a.status == 'done') && !a.replica;

/// The model line of a move: "Model haiku → claude-haiku-4.5." when the target runs another id, otherwise null.
String? modelChange(String current, String toModel) {
  if (toModel.isEmpty || toModel == current) return null;
  return current.isEmpty ? 'Model becomes $toModel.' : 'Model $current → $toModel.';
}

/// Extra lines for the confirm dialog of a move. A move to another provider starts a new session like any switch, and
/// the model becomes the target's id; effort and context size are dropped when the new provider lacks them.
String moveNote({required BalanceSuggestion s, required String cur, required String fromProvider, required String Function(String id) providerName}) {
  final lines = <String>[];
  if (fromProvider.isNotEmpty && s.toProvider != fromProvider) {
    lines.add('Moves to ${providerName(s.toProvider)}. Effort and context size are dropped if that provider does not take them.');
  }
  final model = modelChange(cur, s.toModel);
  if (model != null) lines.add(model);
  return lines.join(' ');
}
