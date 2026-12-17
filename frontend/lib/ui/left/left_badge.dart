import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

class LeftBadge extends StatelessWidget {
  final int n;
  const LeftBadge(this.n, {super.key});
  @override
  Widget build(BuildContext context) => Container(
      padding: const EdgeInsets.symmetric(horizontal: 6),
      decoration: BoxDecoration(color: C.accent, borderRadius: BorderRadius.circular(9)),
      child: Text('$n', style: const TextStyle(color: Colors.black, fontSize: 11, fontWeight: FontWeight.w600)));
}
