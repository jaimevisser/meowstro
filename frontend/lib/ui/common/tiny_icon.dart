
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

class TinyIcon extends StatelessWidget {
  final IconData icon;
  final String tooltip;
  final VoidCallback? onTap; // null = disabled
  final double size;
  final Color? color;
  const TinyIcon(this.icon, this.tooltip, this.onTap, {super.key, this.size = 16, this.color});
  @override
  Widget build(BuildContext context) => IconButton(
        icon: Icon(icon, size: size, color: onTap == null ? C.line : (color ?? C.dim)),
        tooltip: tooltip,
        onPressed: onTap,
        visualDensity: VisualDensity.compact,
        padding: EdgeInsets.zero,
        constraints: const BoxConstraints(minWidth: 26, minHeight: 26),
      );
}
