import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/balance_logic.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/left/balance_dialog.dart';
import 'package:meowstro/ui/theme.dart';

/// A quiet line in the litter box: "N suggested moves" (accent when there are some). Click for the list. Hidden until the
/// first answer arrives and when the node cannot answer.
class BalanceChip extends ConsumerWidget {
  const BalanceChip({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final explain = ref.watch(balanceExplainProvider).value;
    if (explain == null) return const SizedBox.shrink();
    final n = explain.suggestions.length;
    return Align(
      alignment: Alignment.centerLeft,
      child: MouseRegion(
        cursor: SystemMouseCursors.click,
        child: InkWell(
          key: const ValueKey('balance-chip'),
          borderRadius: BorderRadius.circular(4),
          onTap: () => showDialog<void>(context: context, builder: (_) => BalanceDialog(pageContext: context)),
          child: Padding(
            padding: const EdgeInsets.symmetric(vertical: 2, horizontal: 2),
            child: Text(
              suggestedMovesLabel(n),
              style: TextStyle(fontSize: 11, color: n > 0 ? C.accent : C.dim),
            ),
          ),
        ),
      ),
    );
  }
}
