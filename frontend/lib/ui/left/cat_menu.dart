import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/purrvisor_form.dart';
import 'package:meowstro/ui/theme.dart';

/// Actions of a cat's row menu (right-click or long-press in the left pane).
enum CatAction { clear, compact, settings, remove }

/// The menu entries for a cat. Clear and Compact are greyed out while the cat is working.
List<PopupMenuEntry<CatAction>> catMenuItems(Agent a) {
  final busy = a.status == 'working' || a.replica;
  PopupMenuItem<CatAction> item(CatAction v, IconData icon, String label, {bool enabled = true, Color color = C.text}) => PopupMenuItem(
        value: v,
        enabled: enabled,
        child: Row(children: [
          Icon(icon, size: 18, color: enabled ? color : C.dim),
          const SizedBox(width: 10),
          Text(label, style: TextStyle(color: enabled ? color : C.dim)),
        ]),
      );
  return [
    item(CatAction.clear, Icons.cleaning_services_outlined, 'Clear context', enabled: !busy),
    item(CatAction.compact, Icons.compress, 'Compact context', enabled: !busy),
    const PopupMenuDivider(),
    item(CatAction.settings, Icons.settings_outlined, 'Settings'),
    item(CatAction.remove, Icons.logout, 'Retire', enabled: !a.replica, color: C.bad),
  ];
}

/// Opens the menu of [a] at [at] (global position) and runs the chosen action.
Future<void> showCatMenu(BuildContext context, WidgetRef ref, Agent a, Offset at) async {
  final size = MediaQuery.sizeOf(context);
  final choice = await showMenu<CatAction>(
    context: context,
    position: RelativeRect.fromLTRB(at.dx, at.dy, size.width - at.dx, size.height - at.dy),
    items: catMenuItems(a),
  );
  if (choice != null && context.mounted) await runCatAction(context, ref, a, choice);
}

Future<void> runCatAction(BuildContext context, WidgetRef ref, Agent a, CatAction action) async {
  switch (action) {
    case CatAction.clear:
      await guarded(context, () => ref.read(apiProvider).sendMessage(a.id, '/new'), ok: '${a.name}: context cleared');
    case CatAction.compact:
      await guarded(context, () => ref.read(apiProvider).sendMessage(a.id, '/compact'), ok: '${a.name}: compacting context');
    case CatAction.settings:
      ref.read(agentTabProvider.notifier).set(a.id, AgentTab.settings);
      ref.read(selectionProvider.notifier).go(AppView.agent, id: a.id);
    case CatAction.remove:
      await retireAgent(context, ref, a);
  }
}
