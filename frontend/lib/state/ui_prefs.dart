import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/system_notifier.dart';

// UI preferences, remembered across restarts in SharedPreferences (like the last view in selection.dart).
// Each one is read once at start; until that read finishes the default is shown, and a change made before it
// finishes wins over the stored value.

const hideCatMessagesKey = 'ui_hide_cat_messages';
const filterCatsKey = 'ui_filter_cats_by_selection';
const collapsedSectionsKey = 'ui_collapsed_sections';
const notifyPurrsKey = 'ui_notify_purrs';
const notifyHairballsKey = 'ui_notify_hairballs';
const bounceDockKey = 'ui_bounce_dock';

/// Settings > UI and the purr/hairball menus: a system notification when a new purr (resp. hairball) arrives.
/// Turning one on asks the OS for permission (macOS asks once).
abstract class _NotifyNotifier extends _BoolPrefNotifier {
  @override
  Future<void> set(bool v) {
    if (v) ref.read(systemNotifierProvider).requestPermission();
    return super.set(v);
  }
}

class NotifyPurrsNotifier extends _NotifyNotifier {
  @override
  String get key => notifyPurrsKey;
}

final notifyPurrsProvider = NotifierProvider<NotifyPurrsNotifier, bool>(
  NotifyPurrsNotifier.new,
);

class NotifyHairballsNotifier extends _NotifyNotifier {
  @override
  String get key => notifyHairballsKey;
}

final notifyHairballsProvider = NotifierProvider<NotifyHairballsNotifier, bool>(
  NotifyHairballsNotifier.new,
);

/// Settings > UI: bounce the Dock icon when a new hairball arrives while Meowstro is in the background. On by default.
class BounceDockNotifier extends _BoolPrefNotifier {
  @override
  String get key => bounceDockKey;
  @override
  bool get defaultValue => true;
}

final bounceDockProvider = NotifierProvider<BounceDockNotifier, bool>(
  BounceDockNotifier.new,
);

/// The left pane's collapsible sections.
const sectionProjects = 'projects',
    sectionPurrvisors = 'purrvisors',
    sectionKittens = 'kittens';

abstract class _BoolPrefNotifier extends Notifier<bool> {
  String get key;
  bool get defaultValue => false;
  bool _changed = false;

  @override
  bool build() {
    _load();
    return defaultValue;
  }

  Future<void> _load() async {
    final prefs = await SharedPreferences.getInstance();
    if (!ref.mounted || _changed) return;
    state = prefs.getBool(key) ?? defaultValue;
  }

  Future<void> set(bool v) async {
    _changed = true;
    state = v;
    final prefs = await SharedPreferences.getInstance();
    await prefs.setBool(key, v);
  }
}

/// Settings > UI: keep messages from other cats out of the chat tab (they stay on the Messages tab).
class HideCatMessagesNotifier extends _BoolPrefNotifier {
  @override
  String get key => hideCatMessagesKey;
}

final hideCatMessagesProvider = NotifierProvider<HideCatMessagesNotifier, bool>(
  HideCatMessagesNotifier.new,
);

/// Settings > UI: the left pane lists only the cats related to the selected project or cat.
class FilterCatsNotifier extends _BoolPrefNotifier {
  @override
  String get key => filterCatsKey;
}

final filterCatsProvider = NotifierProvider<FilterCatsNotifier, bool>(
  FilterCatsNotifier.new,
);

/// The project or Purrvisor the user pinned as the left pane's filter (double-click), '' when none. It lasts for the
/// session and replaces the automatic "filter by selection".
class PinnedFilterNotifier extends Notifier<String> {
  @override
  String build() => '';

  /// Pins [id], or unpins it when it is already pinned.
  void toggle(String id) => state = state == id ? '' : id;
}

final pinnedFilterProvider = NotifierProvider<PinnedFilterNotifier, String>(
  PinnedFilterNotifier.new,
);

/// Ids of the left pane sections the user has collapsed (see [sectionProjects] and friends).
class CollapsedSectionsNotifier extends Notifier<Set<String>> {
  bool _changed = false;

  @override
  Set<String> build() {
    _load();
    return const {};
  }

  Future<void> _load() async {
    final prefs = await SharedPreferences.getInstance();
    if (!ref.mounted || _changed) return;
    state = {
      ...(prefs.getStringList(collapsedSectionsKey) ?? const <String>[]),
    };
  }

  void toggle(String section) {
    _changed = true;
    state = state.contains(section)
        ? state.difference({section})
        : {...state, section};
    _save();
  }

  Future<void> _save() async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setStringList(collapsedSectionsKey, state.toList()..sort());
  }
}

final collapsedSectionsProvider =
    NotifierProvider<CollapsedSectionsNotifier, Set<String>>(
      CollapsedSectionsNotifier.new,
    );

/// Whether the chat tab of [agentId] hides [m] because another cat sent it. Only cat-to-cat messages are hidden:
/// the user's messages and the cat's own messages stay. Hidden messages still show on the Messages tab.
bool hiddenInChat(Message m, String agentId, {required bool hideCatMessages}) {
  if (!hideCatMessages) return false;
  final from = m.from;
  return from != null && from.id != agentId;
}
