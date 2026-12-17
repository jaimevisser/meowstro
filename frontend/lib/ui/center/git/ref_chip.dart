import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/theme.dart';

class RefChip extends StatelessWidget {
  final GitRef ref;
  final bool emphasised;
  const RefChip(this.ref, {super.key, required this.emphasised});
  @override
  Widget build(BuildContext context) {
    final tag = ref.type == 'tag';
    final color = tag ? C.warn : (emphasised ? C.accent : C.dim);
    return Container(
      margin: const EdgeInsets.only(right: 6),
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
      decoration: BoxDecoration(
        color: emphasised && !tag ? color.withValues(alpha: 0.18) : null,
        border: Border.all(color: color.withValues(alpha: 0.7)),
        borderRadius: BorderRadius.circular(tag ? 3 : 9),
      ),
      child: Row(mainAxisSize: MainAxisSize.min, children: [
        Icon(tag ? Icons.sell_outlined : Icons.call_split, size: 10, color: color),
        const SizedBox(width: 3),
        Text(ref.name, style: TextStyle(fontSize: 10.5, color: color, fontWeight: emphasised ? FontWeight.w600 : FontWeight.w400)),
      ]),
    );
  }
}
