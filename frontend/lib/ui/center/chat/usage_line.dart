
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// What a finished cat turn used: tokens, as for every provider. Credits (Copilot) are the label only when the turn has no tokens, and a hint in the tooltip otherwise. A turn with neither shows nothing.
class UsageLine extends StatelessWidget {
  final TurnUsage usage;
  const UsageLine(this.usage, {super.key});
  @override
  Widget build(BuildContext context) {
    final u = usage;
    final credits = u.credits;
    if (!u.hasTokens && credits == null) return const SizedBox.shrink();
    final label = u.hasTokens ? '${formatTokens(u.billed)} tk' : '${formatCredits(credits!)} credits';
    final breakdown = 'in ${formatTokens(u.input)} · out ${formatTokens(u.output)} · cache read ${formatTokens(u.cacheRead)} · cache write ${formatTokens(u.cacheWrite)} · context ${formatTokens(u.context)}';
    final tip = !u.hasTokens ? 'AI credits of this turn' : (credits == null ? breakdown : '$breakdown · ${formatCredits(credits)} credits');
    return Padding(
      padding: const EdgeInsets.only(left: 44, bottom: 6),
      child: Tooltip(
        message: tip,
        child: Text(label, key: const ValueKey('turn-usage'), style: const TextStyle(color: C.dim, fontSize: 11)),
      ),
    );
  }
}
