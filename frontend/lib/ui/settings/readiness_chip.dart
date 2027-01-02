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
class ReadinessChip extends StatelessWidget {
  final AccountNode node;
  const ReadinessChip(this.node, {super.key});
  @override
  Widget build(BuildContext context) => Tooltip(
        message: readinessTooltip(node),
        child: Pill('${node.nodeName}: ${readinessText(node.readiness)}', dot: readinessColor(node.readiness)),
      );
}
