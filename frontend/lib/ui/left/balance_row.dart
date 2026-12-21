import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/balance_logic.dart';
import 'package:meowstro/ui/common/relative_time.dart';
import 'package:meowstro/ui/theme.dart';

/// One suggested move: the cat, from and to account, the reason, the percentages, the model change when there is one,
/// and Move. Move is disabled while the cat is not idle (it started work since the list was fetched).
class BalanceRow extends StatelessWidget {
  final BalanceSuggestion s;
  final Agent? agent;
  final String fromLabel, toLabel;
  final void Function(Agent agent) onMove;
  const BalanceRow(this.s, {super.key, required this.agent, required this.fromLabel, required this.toLabel, required this.onMove});

  @override
  Widget build(BuildContext context) {
    final canMove = canMoveCat(agent);
    final change = agent == null ? null : modelChange(agent!.model, s.toModel);
    final resets = s.resetsAt != null && s.resetsAt! > 0 ? resetsIn(s.resetsAt!) : '';
    final moveButton = TextButton(
      key: ValueKey('balance-move-${s.agentId}-${s.toAccountId}'),
      onPressed: canMove ? () => onMove(agent!) : null,
      child: const Text('Move'),
    );
    return Container(
      key: ValueKey('balance-row-${s.agentId}-${s.toAccountId}'),
      padding: const EdgeInsets.symmetric(vertical: 10),
      decoration: const BoxDecoration(border: Border(top: BorderSide(color: C.line))),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
            Text(s.agentName, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
            const SizedBox(height: 2),
            Text('$fromLabel → $toLabel', style: const TextStyle(fontSize: 12)),
            const SizedBox(height: 2),
            Text(s.reason, style: const TextStyle(color: C.dim, fontSize: 11.5)),
            const SizedBox(height: 2),
            Text(
              'from ${s.fromPercent.toStringAsFixed(0)}% → to ${s.toPercent.toStringAsFixed(0)}%${resets.isEmpty ? '' : ' · resets in $resets'}',
              style: const TextStyle(color: C.dim, fontSize: 11),
            ),
            if (change != null) Text(change, key: ValueKey('balance-model-${s.agentId}'), style: const TextStyle(color: C.warn, fontSize: 11.5)),
          ]),
        ),
        const SizedBox(width: 8),
        if (canMove) moveButton else Tooltip(message: 'Only idle cats can move. ${agent?.name ?? 'This cat'} is not idle.', child: moveButton),
      ]),
    );
  }
}
