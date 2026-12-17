
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

/// A tab of a shell (project or cat page). A badge shows a blue count, e.g. running tasks.
class ShellTab extends StatelessWidget {
  final IconData icon;
  final String label;
  final bool selected;
  final VoidCallback onTap;
  final int badge;
  const ShellTab({super.key, required this.icon, required this.label, required this.selected, required this.onTap, this.badge = 0});
  @override
  Widget build(BuildContext context) => InkWell(
        onTap: onTap,
        canRequestFocus: false,
        child: Container(
          height: 40,
          padding: const EdgeInsets.symmetric(horizontal: 12),
          decoration: BoxDecoration(border: Border(bottom: BorderSide(color: selected ? C.accent : Colors.transparent, width: 2))),
          child: Row(children: [
            Icon(icon, size: 16, color: selected ? C.accent : C.dim),
            const SizedBox(width: 6),
            Text(label, style: TextStyle(fontSize: 13, color: selected ? C.text : C.dim)),
            if (badge > 0) ...[
              const SizedBox(width: 6),
              Container(
                key: const ValueKey('tab-badge'),
                padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
                decoration: BoxDecoration(color: C.blue, borderRadius: BorderRadius.circular(8)),
                child: Text('$badge', style: const TextStyle(fontSize: 10.5, color: C.bg, fontWeight: FontWeight.w600)),
              ),
            ],
          ]),
        ),
      );
}
