import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Nodes (and connection state) as chips, just above the Litter box.
class NodeChips extends ConsumerWidget {
  const NodeChips({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final nodes = ref.watch(nodesProvider).value ?? const <MNode>[];
    final ws = ref.watch(wsConnectedProvider).value ?? false;
    void open() {
      ref.read(settingsTabProvider.notifier).set(catTreesTab);
      ref.read(selectionProvider.notifier).go(AppView.settings);
    }

    return Padding(
      padding: const EdgeInsets.only(bottom: 10),
      child: Wrap(spacing: 6, runSpacing: 6, children: [
        for (final n in nodes)
          InkWell(
            borderRadius: BorderRadius.circular(10),
            onTap: open,
            child: Tooltip(message: 'Open Cat Trees settings', child: Pill('${n.name}${n.isSelf ? ' (local)' : ''}${n.online ? (n.caps.dockerMode != 'none' ? ' · docker: ${n.caps.dockerMode}' : '') : ' · offline'}', dot: n.online ? C.ok : C.bad)),
          ),
        if (!ws) const Pill('reconnecting…', dot: C.warn),
      ]),
    );
  }
}
