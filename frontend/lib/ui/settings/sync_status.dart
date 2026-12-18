import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/sync_logic.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/theme.dart';

/// A peer's memory sync line on its Cat Trees card ("memory synced 12 s ago", errors, syncing spinner).
class SyncPeerLine extends StatelessWidget {
  const SyncPeerLine(this.peer, {super.key});
  final SyncPeer peer;
  @override
  Widget build(BuildContext context) {
    final line = syncLineFor(peer, DateTime.now().millisecondsSinceEpoch);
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
          if (line.tone == SyncTone.syncing) ...[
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
              key: ValueKey('sync-line-${peer.nodeId}'),
              style: TextStyle(color: color, fontSize: 12),
            ),
          ),
        ],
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
