
import 'package:flutter_riverpod/flutter_riverpod.dart';


/// Settings tab to show (index into the Settings tab bar); chips elsewhere set it before navigating.
class SettingsTabNotifier extends Notifier<int> {
  @override
  int build() => 0;
  void set(int v) => state = v;
}

final settingsTabProvider = NotifierProvider<SettingsTabNotifier, int>(SettingsTabNotifier.new);
const accountsTab = 0;
const catTreesTab = 2;

/// The ref (branch, tag or commit id) the Files tab of a project shows; '' = the default branch. Lives in a provider so it
/// survives switching tabs and lets the Git tab open the files at a commit.
class FilesRefNotifier extends Notifier<String> {
  FilesRefNotifier(this.projectId);
  final String projectId;
  @override
  String build() => '';
  void set(String ref) => state = ref;
}

final filesRefProvider = NotifierProvider.family<FilesRefNotifier, String, String>(FilesRefNotifier.new);

enum AgentTab { chat, work, messages, tasks, assignment, stats, context, settings }

/// The selected tab of each cat screen, remembered while the app runs.
class AgentTabsNotifier extends Notifier<Map<String, AgentTab>> {
  @override
  Map<String, AgentTab> build() => const {};
  void set(String agentId, AgentTab t) => state = {...state, agentId: t};
}

final agentTabProvider = NotifierProvider<AgentTabsNotifier, Map<String, AgentTab>>(AgentTabsNotifier.new);
