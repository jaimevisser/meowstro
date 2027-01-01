import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/sync_logic.dart';
import 'package:meowstro/state/task_logic.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/add_node_dialog.dart';
import 'package:meowstro/ui/settings/general_instructions.dart';
import 'package:meowstro/ui/settings/keep_awake_switch.dart';
import 'package:meowstro/ui/settings/pairing_key_card.dart';
import 'package:meowstro/ui/settings/sync_status.dart';
import 'package:meowstro/ui/theme.dart';

class NodesTab extends ConsumerWidget {
  const NodesTab({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final nodes = ref.watch(nodesProvider);
    final sync = ref.watch(syncStatusProvider).value;
    return ListView(padding: const EdgeInsets.all(16), children: [
      Row(children: [
        const Expanded(child: Text('Cat Trees', style: TextStyle(fontWeight: FontWeight.w600))),
        if (sync != null && sync.peers.isNotEmpty) ...[const SyncNowButton(), const SizedBox(width: 8)],
        FilledButton.icon(onPressed: () => showDialog<void>(context: context, builder: (_) => const AddNodeDialog()), icon: const Icon(Icons.add, size: 16), label: const Text('Add cat tree')),
      ]),
      const SizedBox(height: 12),
      if (sync != null && sync.parked.isNotEmpty) ParkedChangesLine(sync.parked),
      if (sync != null) ReplicaSyncLines(sync),
      if (sync != null && sync.secretsMissing > 0) const SecretsPendingLine(),
      const PairingKeyCard(),
      const KeepAwakeSwitch(),
      nodes.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (list) => Column(children: [
          for (final n in list)
            Card(
              child: ListTile(
                leading: Icon(Icons.circle, size: 12, color: n.online ? C.ok : C.bad),
                title: Text('${n.name}${n.isSelf ? ' (this device)' : ''}'),
                trailing: Row(mainAxisSize: MainAxisSize.min, children: [
                  TinyIcon(Icons.edit_outlined, 'Rename', () => _renameNode(context, ref, n)),
                  if (!n.isSelf) TinyIcon(Icons.link_off, 'Remove (unpair)', () => _removeNode(context, ref, n)),
                ]),
                subtitle: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
                  Wrap(spacing: 6, runSpacing: 4, children: [
                    Pill(n.url.isEmpty ? 'local' : n.url),
                    Pill('docker: ${n.caps.dockerMode}'),
                    if (n.caps.os.isNotEmpty) Pill('${n.caps.os}/${n.caps.arch}'),
                    if (n.caps.inContainer) const Pill('container'),
                    if (n.caps.gh) const Pill('gh'),
                    if (n.caps.browser) const Pill('browser'),
                    if (n.caps.worker?.enabled ?? false) Pill('worker · ${workerSlotsText(n.caps.worker!)}', key: ValueKey('worker-${n.id}')),
                    if (!n.online && n.lastSeenAt > 0) Pill('seen ${relTime(n.lastSeenAt)}'),
                    if (n.fingerprint.isNotEmpty) Tooltip(message: 'Compare with the same cat tree\'s card out of band', child: Pill('fingerprint ${n.fingerprint}', key: ValueKey('fingerprint-${n.id}'))),
                  ]),
                  if (n.keyChanged || (sync?.peer(n.id)?.keyChanged ?? false))
                    Padding(padding: const EdgeInsets.only(top: 4), child: Text(keyChangedText, key: ValueKey('key-changed-${n.id}'), style: const TextStyle(color: C.bad, fontSize: 12))),
                  if (sync?.peer(n.id) case final peer?) SyncPeerLine(peer),
                ]),
              ),
            ),
        ]),
      ),
      const GeneralInstructionsCard(),
    ]);
  }
}

Future<void> _removeNode(BuildContext context, WidgetRef ref, MNode n) async {
  final ok = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: Text('Remove ${n.name}?'),
      content: Text(unpairWarning(n.name)),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
        FilledButton(style: FilledButton.styleFrom(backgroundColor: C.bad), onPressed: () => Navigator.pop(ctx, true), child: const Text('Remove')),
      ],
    ),
  );
  if (ok != true || !context.mounted) return;
  await guarded(context, () => ref.read(apiProvider).removeNode(n.id), ok: '${n.name} removed');
  ref.invalidate(nodesProvider);
  ref.invalidate(nodeClientProvider(n.id)); // its pairing key is gone
  ref.invalidate(syncStatusProvider);
  ref.invalidate(agentsProvider);
  ref.invalidate(projectsProvider);
}

Future<void> _renameNode(BuildContext context, WidgetRef ref, MNode n) async {
  final ctl = TextEditingController(text: n.name);
  final name = await showDialog<String>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: const Text('Rename cat tree'),
      content: TextField(controller: ctl, autofocus: true, decoration: const InputDecoration(labelText: 'Name'), onSubmitted: (v) => Navigator.pop(ctx, v)),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Cancel')),
        FilledButton(onPressed: () => Navigator.pop(ctx, ctl.text), child: const Text('Save')),
      ],
    ),
  );
  final v = name?.trim();
  if (v == null || v.isEmpty || v == n.name || !context.mounted) return;
  await guarded(context, () => ref.read(apiProvider).renameNode(n.id, v), ok: 'Renamed');
  ref.invalidate(nodesProvider);
  ref.invalidate(agentsProvider);
  ref.invalidate(accountsProvider);
  ref.invalidate(projectsProvider);
}
