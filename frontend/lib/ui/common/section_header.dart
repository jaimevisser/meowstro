
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

class SectionHeader extends StatelessWidget {
  final String title;
  final Widget? trailing;
  const SectionHeader(this.title, {super.key, this.trailing});
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.fromLTRB(12, 14, 8, 4),
        child: Row(children: [
          Expanded(child: Text(title.toUpperCase(), style: const TextStyle(fontSize: 10.5, letterSpacing: .8, color: C.dim))),
          ?trailing,
        ]),
      );
}
