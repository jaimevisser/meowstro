import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/secret_logic.dart';
import 'package:meowstro/ui/common/pill.dart';
import 'package:meowstro/ui/common/relative_time.dart';
import 'package:meowstro/ui/common/tiny_icon.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/settings/secret_dialog.dart';
import 'package:meowstro/ui/theme.dart';

/// One vault secret: name, description, masked value, scope, mode, the expose switch and its access log. The value
/// itself is never shown.
class SecretRow extends ConsumerWidget {
  /// '' = global list, else the project id (the scope of the list this row is in).
  final String scope;
  final VaultSecret s;
  const SecretRow(this.scope, this.s, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) => Card(
    child: ListTile(
      key: ValueKey('secret-${s.name}'),
      title: Text(s.name, style: mono),
      subtitle: Wrap(
        spacing: 6,
        runSpacing: 4,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          if (s.description.isNotEmpty)
            Text(s.description, style: const TextStyle(fontSize: 12)),
          Pill(scopeText(s.projectId)),
          Pill(
            maskedValue(s.hasValue),
            key: ValueKey('secret-value-${s.name}'),
          ),
          Pill(
            modeLabel(s.mode),
            key: ValueKey('secret-mode-${s.name}'),
            icon: s.mode == 'ask'
                ? Icons.front_hand_outlined
                : s.mode == 'auto'
                ? Icons.bolt_outlined
                : Icons.key_outlined,
          ),
          if (!s.kittens)
            Pill('no kittens', key: ValueKey('secret-kittens-${s.name}')),
          Text(
            s.expose ? 'exposed to cats' : 'not exposed',
            style: const TextStyle(color: C.dim, fontSize: 11.5),
          ),
        ],
      ),
      trailing: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Switch(
            key: ValueKey('secret-expose-${s.name}'),
            value: s.expose,
            onChanged: (v) => _setExpose(context, ref, v),
          ),
          TextButton(
            key: ValueKey('secret-replace-${s.name}'),
            onPressed: () => showDialog<void>(
              context: context,
              builder: (_) =>
                  SecretDialog(projectId: scope, existing: s, focusValue: true),
            ),
            child: const Text('Replace value'),
          ),
          TinyIcon(
            Icons.history,
            'Access log',
            () => showDialog<void>(
              context: context,
              builder: (_) => SecretAccessDialog(s),
            ),
          ),
          TinyIcon(
            Icons.edit_outlined,
            'Edit',
            () => showDialog<void>(
              context: context,
              builder: (_) => SecretDialog(projectId: scope, existing: s),
            ),
          ),
          TinyIcon(Icons.delete_outline, 'Delete', () => _delete(context, ref)),
        ],
      ),
    ),
  );

  Future<void> _setExpose(BuildContext context, WidgetRef ref, bool v) async {
    await guarded(
      context,
      () => ref.read(apiProvider).updateSecret(s.id, {'expose': v}),
    );
    if (context.mounted) ref.invalidate(secretsProvider(scope));
  }

  Future<void> _delete(BuildContext context, WidgetRef ref) async {
    final go = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text('Delete ${s.name}?'),
        content: const Text(
          'Cats lose it from their next turn, task or terminal. Every node drops its copy as the delete syncs.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: ValueKey('secret-delete-confirm-${s.name}'),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Delete'),
          ),
        ],
      ),
    );
    if (go != true || !context.mounted) return;
    final ok = await guarded(
      context,
      () => ref.read(apiProvider).deleteSecret(s.id),
      ok: 'Deleted ${s.name}',
    );
    if (ok && context.mounted) ref.invalidate(secretsProvider(scope));
  }
}

/// The newest fetches of one secret by cats on this node (granted, denied, asked), newest first. Never a value.
class SecretAccessDialog extends ConsumerWidget {
  final VaultSecret s;
  const SecretAccessDialog(this.s, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final log = ref.watch(secretAccessProvider(s.id));
    return AlertDialog(
      key: ValueKey('secret-access-${s.name}'),
      title: Text('${s.name}: access log'),
      content: SizedBox(
        width: 480,
        child: log.when(
          loading: () => const Padding(
            padding: EdgeInsets.all(16),
            child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
          ),
          error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
          data: (list) => list.isEmpty
              ? Text(
                  s.mode == 'auto'
                      ? 'No fetches yet. Auto secrets are in the cat\'s environment from the start, so only fetches with `meowstro secret` show here.'
                      : 'No cat has asked for it yet.',
                  key: const ValueKey('secret-access-empty'),
                  style: const TextStyle(color: C.dim),
                )
              : ConstrainedBox(
                  constraints: const BoxConstraints(maxHeight: 360),
                  child: ListView(
                    shrinkWrap: true,
                    children: [
                      for (final a in list)
                        ListTile(
                          key: ValueKey('secret-access-row-${a.id}'),
                          dense: true,
                          contentPadding: EdgeInsets.zero,
                          leading: Icon(
                            a.granted
                                ? Icons.check_circle_outline
                                : Icons.block,
                            size: 16,
                            color: a.granted ? C.ok : C.bad,
                          ),
                          title: Text(
                            accessLine(a),
                            style: const TextStyle(fontSize: 12.5),
                          ),
                          trailing: Text(
                            relTime(a.at),
                            style: const TextStyle(color: C.dim, fontSize: 11),
                          ),
                        ),
                    ],
                  ),
                ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Close'),
        ),
      ],
    );
  }
}
