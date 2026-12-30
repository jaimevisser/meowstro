import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/settings/secrets_section.dart';

/// Settings → Secrets: the global vault (the project's own secrets sit in its settings).
class SecretsTab extends StatelessWidget {
  const SecretsTab({super.key});
  @override
  Widget build(BuildContext context) => ListView(
    padding: const EdgeInsets.all(16),
    children: const [SecretsSection()],
  );
}
