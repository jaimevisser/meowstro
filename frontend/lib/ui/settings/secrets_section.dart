import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/secret_logic.dart';
import 'package:meowstro/ui/settings/secret_dialog.dart';
import 'package:meowstro/ui/settings/secret_row.dart';
import 'package:meowstro/ui/theme.dart';

/// The vault secrets of one scope: Settings → Secrets ('' = global) or a project's Secrets section ([projectId]).
/// Refreshed by `secrets.changed` (ui/home.dart).
class SecretsSection extends ConsumerWidget {
  final String projectId;
  const SecretsSection({this.projectId = '', super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final secrets = ref.watch(secretsProvider(projectId));
    return Column(
      key: ValueKey('secrets-${projectId.isEmpty ? 'global' : projectId}'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            const Expanded(
              child: Text(
                'Secrets',
                style: TextStyle(fontWeight: FontWeight.w600),
              ),
            ),
            FilledButton.icon(
              key: const ValueKey('secret-add'),
              onPressed: () => showDialog<void>(
                context: context,
                builder: (_) => SecretDialog(projectId: projectId),
              ),
              icon: const Icon(Icons.add, size: 16),
              label: const Text('Add secret'),
            ),
          ],
        ),
        const SizedBox(height: 4),
        const Text(vaultNote, style: TextStyle(color: C.dim, fontSize: 12)),
        const SizedBox(height: 12),
        secrets.when(
          loading: () =>
              const Center(child: CircularProgressIndicator(strokeWidth: 2)),
          error: (e, _) => Text(
            '$e',
            key: const ValueKey('secrets-error'),
            style: const TextStyle(color: C.bad),
          ),
          data: (list) => list.isEmpty
              ? Text(
                  projectId.isEmpty
                      ? 'No global secrets yet.'
                      : 'No secrets for this project yet.',
                  style: const TextStyle(color: C.dim),
                )
              : Column(
                  children: [for (final s in list) SecretRow(projectId, s)],
                ),
        ),
      ],
    );
  }
}
