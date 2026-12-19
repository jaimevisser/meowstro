import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/git_kind_icon.dart';
import 'package:meowstro/ui/common/pill.dart';
import 'package:meowstro/ui/common/tiny_icon.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/settings/repo_credential_dialog.dart';
import 'package:meowstro/ui/theme.dart';

/// Settings → Accounts → "Repo credentials": the GitHub and GitLab tokens Meowstro clones, fetches and opens PRs with.
class RepoCredentialsSection extends ConsumerWidget {
  const RepoCredentialsSection({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final creds = ref.watch(gitCredentialsProvider);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(children: [
          const Expanded(child: Text('Repo credentials', style: TextStyle(fontWeight: FontWeight.w600))),
          FilledButton.icon(
            key: const ValueKey('repo-cred-add'),
            onPressed: () => showDialog<void>(context: context, builder: (_) => const RepoCredentialDialog()),
            icon: const Icon(Icons.add, size: 16),
            label: const Text('Add credential'),
          ),
        ]),
        const SizedBox(height: 4),
        const Text(
          'Personal access tokens for GitHub and GitLab. Projects clone, fetch and open pull requests with them. Without one, Meowstro uses this machine\'s gh login.',
          style: TextStyle(color: C.dim, fontSize: 12),
        ),
        const SizedBox(height: 12),
        creds.when(
          loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
          error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
          data: (list) => list.isEmpty
              ? const Text('No repo credentials yet.', style: TextStyle(color: C.dim))
              : Column(children: [for (final c in list) RepoCredentialCard(c)]),
        ),
      ],
    );
  }
}

class RepoCredentialCard extends ConsumerWidget {
  final GitCredential c;
  const RepoCredentialCard(this.c, {super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) => Card(
        child: ListTile(
          key: ValueKey('repo-cred-${c.id}'),
          leading: GitKindIcon(c.kind, size: 18),
          title: Text(c.label),
          subtitle: Wrap(spacing: 6, runSpacing: 4, crossAxisAlignment: WrapCrossAlignment.center, children: [
            Pill(c.kind == 'gitlab' ? 'GitLab' : 'GitHub'),
            Text('${c.username.isEmpty ? '' : '@${c.username} · '}${c.host}', style: const TextStyle(color: C.dim, fontSize: 11.5)),
          ]),
          trailing: Row(mainAxisSize: MainAxisSize.min, children: [
            TinyIcon(Icons.edit_outlined, 'Edit', () => showDialog<void>(context: context, builder: (_) => RepoCredentialDialog(existing: c))),
            TinyIcon(Icons.delete_outline, 'Delete', () => _delete(context, ref)),
          ]),
        ),
      );

  Future<void> _delete(BuildContext context, WidgetRef ref) async {
    final go = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text('Delete ${c.label}?'),
        content: const Text('Projects that used it go back to automatic matching. Running cats keep their access until their next turn.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Delete')),
        ],
      ),
    );
    if (go != true || !context.mounted) return;
    await guarded(context, () => ref.read(apiProvider).deleteGitCredential(c.id), ok: 'Deleted ${c.label}');
    ref.invalidate(gitCredentialsProvider);
    ref.invalidate(projectsProvider);
  }
}
