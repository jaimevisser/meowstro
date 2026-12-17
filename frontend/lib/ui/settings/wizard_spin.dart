
import 'package:material_ui/material_ui.dart';


class WizardSpin extends StatelessWidget {
  final String text;
  const WizardSpin(this.text, {super.key});
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.symmetric(vertical: 16),
        child: Row(children: [const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2)), const SizedBox(width: 12), Expanded(child: Text(text))]),
      );
}
