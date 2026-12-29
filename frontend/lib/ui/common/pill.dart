
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

class Pill extends StatelessWidget {
  final String text;
  final Color? dot;
  final IconData? icon;
  final Widget? leading;
  const Pill(this.text, {super.key, this.dot, this.icon, this.leading});
  @override
  Widget build(BuildContext context) => Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
        decoration: BoxDecoration(color: C.panel2, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
        child: Row(mainAxisSize: MainAxisSize.min, children: [
          if (dot != null) Padding(padding: const EdgeInsets.only(right: 4), child: Icon(Icons.circle, size: 8, color: dot)),
          if (icon != null) Padding(padding: const EdgeInsets.only(right: 4), child: Icon(icon, size: 12, color: C.dim)),
          if (leading != null) Padding(padding: const EdgeInsets.only(right: 4), child: leading),
          Flexible(child: Text(text, overflow: TextOverflow.ellipsis, style: const TextStyle(fontSize: 11, color: C.dim))), // never overflows a narrow row
        ]),
      );
}
