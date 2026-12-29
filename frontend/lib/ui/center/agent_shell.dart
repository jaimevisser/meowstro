import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/agent/cat_stats_tab.dart';
import 'package:meowstro/ui/center/agent/assignment_tab.dart';
import 'package:meowstro/ui/center/agent/messages_tab.dart';
import 'package:meowstro/ui/center/chat/agent_header.dart';
import 'package:meowstro/ui/center/chat/chat_view.dart';
import 'package:meowstro/ui/center/context/context_tab.dart';
import 'package:meowstro/ui/center/tasks/tasks_tab.dart';
import 'package:meowstro/ui/center/work/work_tab.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/purrvisor_form.dart';
import 'package:meowstro/ui/theme.dart';

/// A cat's screen: the header, then the tabs Chat, Messages (cat-to-cat traffic), Tasks (background tasks), Stats, Context and Settings.
/// The tab is remembered per cat while the app runs; the cat's ⚙ opens Settings.
class AgentShell extends ConsumerWidget {
  final String agentId;
  const AgentShell(this.agentId, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final agent = ref.watch(agentsProvider).value?.where((a) => a.id == agentId).firstOrNull;
    var tab = ref.watch(agentTabProvider)[agentId] ?? AgentTab.chat;
    if (agent == null) return ChatView(agentId);
    if (tab == AgentTab.work && !agent.isPurrvisor) tab = AgentTab.chat; // only Purrvisors have a queue
    final pending = agent.isPurrvisor ? pendingWorkCount(ref.watch(workQueueProvider(agentId)).value) : 0;
    final tabs = ref.read(agentTabProvider.notifier);
    return Column(children: [
      AgentHeader(agent),
      Container(
        height: 40,
        padding: const EdgeInsets.symmetric(horizontal: 12),
        decoration: const BoxDecoration(color: C.panel, border: Border(bottom: BorderSide(color: C.line))),
        // scrolls sideways when the tabs do not fit (phone width, long labels)
        child: SingleChildScrollView(scrollDirection: Axis.horizontal, child: Row(children: [
          ShellTab(icon: Icons.chat_bubble_outline, label: 'Chat', selected: tab == AgentTab.chat, onTap: () => tabs.set(agentId, AgentTab.chat)),
          if (agent.isPurrvisor) ShellTab(icon: Icons.checklist, label: 'Work', badge: pending, selected: tab == AgentTab.work, onTap: () => tabs.set(agentId, AgentTab.work)),
          ShellTab(icon: Icons.forum_outlined, label: 'Messages', selected: tab == AgentTab.messages, onTap: () => tabs.set(agentId, AgentTab.messages)),
          ShellTab(icon: Icons.terminal, label: 'Tasks', badge: agent.tasksRunning, selected: tab == AgentTab.tasks, onTap: () => tabs.set(agentId, AgentTab.tasks)),
          ShellTab(icon: Icons.assignment_outlined, label: 'Assignment', selected: tab == AgentTab.assignment, onTap: () => tabs.set(agentId, AgentTab.assignment)),
          ShellTab(icon: Icons.bar_chart_outlined, label: 'Stats', selected: tab == AgentTab.stats, onTap: () => tabs.set(agentId, AgentTab.stats)),
          ShellTab(icon: Icons.layers_outlined, label: 'Context', selected: tab == AgentTab.context, onTap: () => tabs.set(agentId, AgentTab.context)),
          ShellTab(icon: Icons.settings_outlined, label: 'Settings', selected: tab == AgentTab.settings, onTap: () => tabs.set(agentId, AgentTab.settings)),
        ])),
      ),
      Expanded(
        child: switch (tab) {
          AgentTab.work => WorkTab(agent, key: ValueKey('work-$agentId')),
          AgentTab.messages => MessagesTab(agent, key: ValueKey('messages-$agentId')),
          AgentTab.tasks => TasksTab(agent, key: ValueKey('tasks-$agentId')),
          AgentTab.assignment => AssignmentTab(agent, key: ValueKey('assignment-$agentId')),
          AgentTab.stats => CatStatsTab(agent, key: ValueKey('stats-$agentId')),
          AgentTab.context => ContextTab(agent, key: ValueKey('context-$agentId')),
          AgentTab.settings => PurrvisorFormScreen(agentId: agentId, embedded: true, key: ValueKey('settings-$agentId')),
          AgentTab.chat => ChatView(agentId, showHeader: false, key: ValueKey('chat-body-$agentId')),
        },
      ),
    ]);
  }
}
