import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/ui_prefs.dart';
import 'package:meowstro/ui/theme.dart';

/// Settings > UI: how the app shows cats. Remembered on this device.
class UiTab extends ConsumerWidget {
  const UiTab({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final hideCat = ref.watch(hideCatMessagesProvider);
    final filterCats = ref.watch(filterCatsProvider);
    final notifyPurrs = ref.watch(notifyPurrsProvider);
    final notifyHairballs = ref.watch(notifyHairballsProvider);
    final bounceDock = ref.watch(bounceDockProvider);
    return ListView(padding: const EdgeInsets.all(16), children: [
      const Text('UI', style: TextStyle(fontWeight: FontWeight.w600)),
      const SizedBox(height: 8),
      SwitchListTile(
        key: const ValueKey('ui-hide-cat-messages'),
        value: hideCat,
        onChanged: (v) => ref.read(hideCatMessagesProvider.notifier).set(v),
        title: const Text('Hide cat-to-cat messages in the chat'),
        subtitle: const Text('The chat tab shows only your messages and the cat\'s own. Cat-to-cat messages stay on the Messages tab.', style: TextStyle(color: C.dim, fontSize: 12)),
        contentPadding: EdgeInsets.zero,
      ),
      SwitchListTile(
        key: const ValueKey('ui-filter-cats'),
        value: filterCats,
        onChanged: (v) => ref.read(filterCatsProvider.notifier).set(v),
        title: const Text('Filter cats by selection'),
        subtitle: const Text('The Purrvisors and Kittens lists show only the cats of the selected project, or of the selected cat\'s Purrvisor (for a kitten: its parent and siblings).', style: TextStyle(color: C.dim, fontSize: 12)),
        contentPadding: EdgeInsets.zero,
      ),
      SwitchListTile(
        key: const ValueKey('ui-notify-purrs'),
        value: notifyPurrs,
        onChanged: (v) => ref.read(notifyPurrsProvider.notifier).set(v),
        title: const Text('Notify on new purrs'),
        subtitle: const Text('Show a system notification when a purr arrives. Clicking it opens the purr.', style: TextStyle(color: C.dim, fontSize: 12)),
        contentPadding: EdgeInsets.zero,
      ),
      SwitchListTile(
        key: const ValueKey('ui-notify-hairballs'),
        value: notifyHairballs,
        onChanged: (v) => ref.read(notifyHairballsProvider.notifier).set(v),
        title: const Text('Notify on new hairballs'),
        subtitle: const Text('Show a system notification when a hairball arrives (a question, an approval or a diff). Clicking it opens the hairball.', style: TextStyle(color: C.dim, fontSize: 12)),
        contentPadding: EdgeInsets.zero,
      ),
      SwitchListTile(
        key: const ValueKey('ui-bounce-dock'),
        value: bounceDock,
        onChanged: (v) => ref.read(bounceDockProvider.notifier).set(v),
        title: const Text('Bounce the Dock icon for new hairballs'),
        subtitle: const Text('When Meowstro is in the background and a hairball needs you, the Dock icon bounces until you open the app.', style: TextStyle(color: C.dim, fontSize: 12)),
        contentPadding: EdgeInsets.zero,
      ),
    ]);
  }
}
