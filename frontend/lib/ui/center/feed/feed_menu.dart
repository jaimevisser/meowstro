import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Actions of a purr's or hairball's menu (right-click or long-press in the feed).
enum FeedAction { markRead, notify }

/// Purrs get Mark as read (greyed out once read); hairballs have no read state, so only the notify toggle.
/// The toggle's text follows its switch: "Notify on purrs" while it is off, "Don't notify on purrs" while on.
List<PopupMenuEntry<FeedAction>> feedMenuItems({
  required bool purr,
  required bool unread,
  required bool notifying,
}) {
  final kind = purr ? 'purrs' : 'hairballs';
  PopupMenuItem<FeedAction> item(
    FeedAction v,
    IconData icon,
    String label, {
    bool enabled = true,
  }) => PopupMenuItem(
    value: v,
    enabled: enabled,
    child: Row(
      children: [
        Icon(icon, size: 18, color: enabled ? C.text : C.dim),
        const SizedBox(width: 10),
        Flexible(child: Text(label, overflow: TextOverflow.ellipsis, style: TextStyle(color: enabled ? C.text : C.dim))),
      ],
    ),
  );
  return [
    if (purr)
      item(
        FeedAction.markRead,
        Icons.done_all,
        'Mark as read',
        enabled: unread,
      ),
    if (purr) const PopupMenuDivider(),
    item(
      FeedAction.notify,
      notifying
          ? Icons.notifications_off_outlined
          : Icons.notifications_active_outlined,
      notifying ? "Don't notify on $kind" : 'Notify on $kind',
    ),
  ];
}

/// Opens the menu of [f] at [at] (global position) and runs the chosen action.
Future<void> showFeedMenu(
  BuildContext context,
  WidgetRef ref,
  FeedItem f,
  Offset at, {
  required bool unread,
}) async {
  final purr = f.kind == 'purr';
  final notifying = purr
      ? ref.read(notifyPurrsProvider)
      : ref.read(notifyHairballsProvider);
  final size = MediaQuery.sizeOf(context);
  final choice = await showMenu<FeedAction>(
    context: context,
    position: RelativeRect.fromLTRB(
      at.dx,
      at.dy,
      size.width - at.dx,
      size.height - at.dy,
    ),
    items: feedMenuItems(purr: purr, unread: unread, notifying: notifying),
  );
  if (choice != null && context.mounted) {
    await runFeedAction(context, ref, f, choice);
  }
}

Future<void> runFeedAction(
  BuildContext context,
  WidgetRef ref,
  FeedItem f,
  FeedAction action,
) async {
  final purr = f.kind == 'purr';
  switch (action) {
    case FeedAction.markRead:
      await guarded(
        context,
        () => markPurrsRead(ref, [f.id], silent: false).then((_) {}),
      );
      if (context.mounted) ref.invalidate(purrsProvider);
    case FeedAction.notify:
      final on = !(purr
          ? ref.read(notifyPurrsProvider)
          : ref.read(notifyHairballsProvider));
      final kind = purr ? 'purrs' : 'hairballs';
      await guarded(
        context,
        () => purr
            ? ref.read(notifyPurrsProvider.notifier).set(on)
            : ref.read(notifyHairballsProvider.notifier).set(on),
        ok: on ? 'Notifying on new $kind' : 'Not notifying on new $kind',
      );
  }
}
