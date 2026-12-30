import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/accounts_tab.dart';
import 'package:meowstro/ui/settings/connection_tab.dart';
import 'package:meowstro/ui/settings/mcp_servers_tab.dart';
import 'package:meowstro/ui/settings/nodes_tab.dart';
import 'package:meowstro/ui/settings/secrets_tab.dart';
import 'package:meowstro/ui/settings/storage_tab.dart';
import 'package:meowstro/ui/settings/toys.dart';
import 'package:meowstro/ui/settings/ui_tab.dart';
import 'package:meowstro/ui/theme.dart';

class SettingsScreen extends ConsumerStatefulWidget {
  const SettingsScreen({super.key});
  @override
  ConsumerState<SettingsScreen> createState() => _SettingsScreenState();
}

const _tabCount = 8;

class _SettingsScreenState extends ConsumerState<SettingsScreen> with SingleTickerProviderStateMixin {
  late final TabController _tabs = TabController(length: _tabCount, vsync: this, initialIndex: ref.read(settingsTabProvider).clamp(0, _tabCount - 1));

  @override
  void dispose() {
    _tabs.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    ref.listen(settingsTabProvider, (_, i) => _tabs.animateTo(i.clamp(0, _tabCount - 1)));
    return DefaultTabController(
      length: _tabCount,
      child: PageFrame(
        title: 'Settings',
        child: Column(children: [
          Align(
            alignment: Alignment.centerLeft,
            child: TabBar(controller: _tabs, onTap: (i) => ref.read(settingsTabProvider.notifier).set(i), isScrollable: true, tabAlignment: TabAlignment.start, indicatorColor: C.accent, tabs: [Tab(text: 'Accounts'), Tab(text: 'Toybox'), Tab(text: 'Cat Trees'), Tab(text: 'Storage'), Tab(text: 'Connection'), Tab(text: 'UI'), Tab(text: 'MCP servers'), Tab(text: 'Secrets')]),
          ),
          Expanded(child: TabBarView(controller: _tabs, children: [const AccountsTab(), const ToyboxTab(), const NodesTab(), const StorageTab(), const ConnectionTab(), const UiTab(), const McpServersTab(), const SecretsTab()])),
        ]),
      ),
    );
  }
}
