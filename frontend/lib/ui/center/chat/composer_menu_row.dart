
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

class ComposerMenuRow extends StatelessWidget {
  final bool selected;
  final String title, sub;
  final String? tag;
  final VoidCallback onTap;
  const ComposerMenuRow({super.key, required this.selected, required this.title, required this.sub, this.tag, required this.onTap});
  @override
  Widget build(BuildContext context) => InkWell(
        onTap: onTap,
        canRequestFocus: false, // clicking a suggestion must not pull focus from the text field
        child: Container(
          color: selected ? C.panel : null,
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
          child: Row(children: [
            Text(title, style: mono.copyWith(color: C.accent)),
            const SizedBox(width: 12),
            Expanded(child: Text(sub, style: const TextStyle(color: C.dim, fontSize: 12), overflow: TextOverflow.ellipsis)),
            if (tag != null) Pill(tag!),
          ]),
        ),
      );
}
