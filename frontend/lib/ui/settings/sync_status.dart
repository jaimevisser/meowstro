import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/sync_logic.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/theme.dart';

/// A peer's sync lines on its Cat Trees card: the memory line ("memory synced 12 s ago", errors, syncing spinner)
/// and the shared-table lines ("projects & canvas synced 3 min ago", changes behind, errors, needs resync).
class SyncPeerLine extends StatelessWidget {
  const SyncPeerLine(this.peer, {super.key});
  final SyncPeer peer;
  @override
  Widget build(BuildContext context) {
    final now = DateTime.now().millisecondsSinceEpoch;
    final memory = syncLineFor(peer, now);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        _SyncText(
          memory,
          'sync-line-${peer.nodeId}',
          spinner: memory.tone == SyncTone.syncing,
        ),
        for (final (i, l) in opsLinesFor(peer, now).indexed)
          _SyncText(l, 'ops-line-${peer.nodeId}-$i'),
        for (final (i, l) in peerKeyLines(peer).indexed)
          _SyncText(l, 'key-line-${peer.nodeId}-$i'),
      ],
    );
  }
}

class _SyncText extends StatelessWidget {
  const _SyncText(this.line, this.keyName, {this.spinner = false});
  final SyncLine line;
  final String keyName;
  final bool spinner;
  @override
  Widget build(BuildContext context) {
    final color = line.dim
        ? C.dim
        : switch (line.tone) {
            SyncTone.failed => C.bad,
            SyncTone.ok => C.ok,
            _ => C.dim,
          };
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (spinner) ...[
            const SizedBox(
              width: 10,
              height: 10,
              child: CircularProgressIndicator(strokeWidth: 1.5),
            ),
            const SizedBox(width: 6),
          ],
          Flexible(
            child: Text(
              line.text,
              key: ValueKey(keyName),
              style: TextStyle(color: color, fontSize: 12),
            ),
          ),
        ],
      ),
    );
  }
}

/// The Cat Trees card's global secrets line: secrets that wait for a node holding them to come online.
class SecretsPendingLine extends StatelessWidget {
  const SecretsPendingLine({super.key});
  @override
  Widget build(BuildContext context) => _SyncText(const SyncLine(secretsPendingText, SyncTone.syncing), 'secrets-pending');
}

/// The Cat Trees card's replica lines: images waiting for bytes, repos that failed or diverged. Nothing when all is well.
class ReplicaSyncLines extends StatelessWidget {
  const ReplicaSyncLines(this.status, {super.key});
  final SyncStatus status;
  @override
  Widget build(BuildContext context) {
    final lines = replicaSyncLines(status);
    if (lines.isEmpty) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
        for (final (i, l) in lines.indexed) _SyncText(l, 'replica-line-$i'),
      ]),
    );
  }
}

/// "N changes could not be applied": tap to list them (table, row, error, from which node).
class ParkedChangesLine extends ConsumerWidget {
  const ParkedChangesLine(this.parked, {super.key});
  final List<ParkedChange> parked;
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final names = {
      for (final n in ref.watch(nodesProvider).value ?? const <MNode>[])
        n.id: n.name,
    };
    return Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: InkWell(
        key: const ValueKey('parked-changes'),
        onTap: () => showDialog<void>(
          context: context,
          builder: (ctx) => AlertDialog(
            title: Text(parkedText(parked.length)),
            content: SizedBox(
              width: 480,
              child: ListView(
                shrinkWrap: true,
                children: [
                  for (final c in parked)
                    ListTile(
                      dense: true,
                      isThreeLine: true,
                      title: Text('${c.table} · ${c.pk}'),
                      subtitle: Text(
                        '${c.error}\nfrom ${names[c.origin] ?? c.origin} · seq ${c.seq}',
                      ),
                    ),
                ],
              ),
            ),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(ctx),
                child: const Text('Close'),
              ),
            ],
          ),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            const Icon(Icons.warning_amber_outlined, size: 16, color: C.bad),
            const SizedBox(width: 6),
            Text(
              parkedText(parked.length),
              style: const TextStyle(color: C.bad, fontSize: 12),
            ),
          ],
        ),
      ),
    );
  }
}

/// "Sync now": one memory pull against every reachable peer. Disabled while it runs.
class SyncNowButton extends ConsumerStatefulWidget {
  const SyncNowButton({super.key});
  @override
  ConsumerState<SyncNowButton> createState() => _SyncNowButtonState();
}

class _SyncNowButtonState extends ConsumerState<SyncNowButton> {
  bool _running = false;

  Future<void> _run() async {
    setState(() => _running = true);
    await guarded(context, () async => ref.read(apiProvider).syncRun());
    if (!mounted) return;
    setState(() => _running = false);
    ref.invalidate(syncStatusProvider);
  }

  @override
  Widget build(BuildContext context) {
    return OutlinedButton.icon(
      key: const ValueKey('sync-now'),
      onPressed: _running ? null : _run,
      icon: _running
          ? const SizedBox(
              width: 14,
              height: 14,
              child: CircularProgressIndicator(strokeWidth: 1.5),
            )
          : const Icon(Icons.sync, size: 16),
      label: const Text('Sync now'),
    );
  }
}
