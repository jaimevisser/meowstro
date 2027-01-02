import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/login_node_logic.dart';
import 'package:meowstro/ui/common/pill.dart';
import 'package:meowstro/ui/theme.dart';

/// The dot colour of a readiness value: green ready, amber needs sign-in, grey token pending (it arrives on its own
/// once a holder is online), red CLI missing.
Color readinessColor(String readiness) => switch (readiness) {
  'ready' => C.ok,
  'needs_sign_in' => C.warn,
  'cli_missing' => C.bad,
  _ => C.dim,
};

/// One node's readiness for an account: "`node`: `readiness`", colour-coded, with the install hint or reason as tooltip.
/// [meter] marks the account's meter node ("· meter"). With [action] the chip is a button ("Sign in on `node`", or
/// "Use `node` as the usage meter") that calls [onTap].
class ReadinessChip extends StatelessWidget {
  final AccountNode node;
  final bool meter;
  final ChipAction? action;
  final VoidCallback? onTap;
  const ReadinessChip(this.node, {super.key, this.meter = false, this.action, this.onTap});
  @override
  Widget build(BuildContext context) {
    final text = '${node.nodeName}: ${readinessText(node.readiness)}${meter ? ' · meter' : ''}';
    final a = action;
    final tip = [readinessTooltip(node), if (meter) 'Usage meter: this node\'s browser login reads the meter for every node.', if (a != null) chipActionText(a, node.nodeName)].join('\n');
    final pill = Pill(text, dot: readinessColor(node.readiness), icon: a == ChipAction.signIn ? Icons.login : null);
    return Tooltip(
      message: tip,
      child: a == null || onTap == null ? pill : InkWell(key: ValueKey('chip-action-${node.nodeId}'), borderRadius: BorderRadius.circular(10), onTap: onTap, child: pill),
    );
  }
}
