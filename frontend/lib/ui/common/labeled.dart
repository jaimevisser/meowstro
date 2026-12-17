
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

class Labeled extends StatelessWidget {
  final String label;
  final Widget child;
  const Labeled(this.label, this.child, {super.key});
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.only(bottom: 12),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(label, style: const TextStyle(color: C.dim, fontSize: 11.5)),
          const SizedBox(height: 4),
          child,
        ]),
      );
}
