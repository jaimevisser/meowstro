
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

class WizardErrorBox extends StatelessWidget {
  final String text;
  const WizardErrorBox(this.text, {super.key});
  @override
  Widget build(BuildContext context) => Row(crossAxisAlignment: CrossAxisAlignment.start, children: [const Icon(Icons.error_outline, color: C.bad, size: 18), const SizedBox(width: 8), Expanded(child: SelectableText(text, style: const TextStyle(color: C.bad)))]);
}
