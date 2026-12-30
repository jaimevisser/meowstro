import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/project_settings.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/center/backlog/backlog_tab.dart';
import 'package:meowstro/ui/center/canvas/canvas_view.dart';
import 'package:meowstro/ui/center/files/files_tab.dart';
import 'package:meowstro/ui/center/git/git_tab.dart';
import 'package:meowstro/ui/center/knowledge/logs_view.dart';

/// The views that belong to one project; they share the tab bar of [ProjectShell].
bool isProjectView(AppView v) => const {AppView.project, AppView.projectFiles, AppView.projectGit, AppView.projectLogs, AppView.projectBacklog, AppView.projectSettings}.contains(v);

/// Tabs above a project: Canvas, Files, Git, Logs, Backlog, Settings. The tab is part of the selection, so it is remembered and the
/// project cog in the left panel can open straight on Settings.
class ProjectShell extends ConsumerWidget {
  final String projectId;
  final AppView tab;
  const ProjectShell(this.projectId, this.tab, {super.key});

  static const _tabs = [
    (AppView.project, Icons.dashboard_outlined, 'Canvas'),
    (AppView.projectFiles, Icons.folder_open_outlined, 'Files'),
    (AppView.projectGit, Icons.account_tree_outlined, 'Git'),
    (AppView.projectLogs, Icons.notes_outlined, 'Logs'),
    (AppView.projectBacklog, Icons.checklist_outlined, 'Backlog'),
    (AppView.projectSettings, Icons.settings_outlined, 'Settings'),
  ];

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final nav = ref.read(selectionProvider.notifier);
    final proj = ref.watch(projectsProvider).value?.where((p) => p.id == projectId).firstOrNull;
    return Column(children: [
      Container(
        height: 40,
        padding: const EdgeInsets.symmetric(horizontal: 12),
        decoration: const BoxDecoration(color: C.panel, border: Border(bottom: BorderSide(color: C.line))),
        child: Row(children: [
          Text(proj?.name ?? 'Project', style: const TextStyle(fontWeight: FontWeight.w600)),
          const SizedBox(width: 16),
          for (final t in _tabs)
            ShellTab(icon: t.$2, label: t.$3, selected: t.$1 == tab, onTap: () => nav.go(t.$1, id: projectId)),
        ]),
      ),
      Expanded(
        child: switch (tab) {
          AppView.projectFiles => FilesTab(projectId, key: ValueKey('files-$projectId')),
          AppView.projectGit => GitTab(projectId, key: ValueKey('git-$projectId')),
          AppView.projectLogs => LogsView(project: projectId, key: ValueKey('logs-$projectId')),
          AppView.projectBacklog => BacklogTab(projectId, key: ValueKey('backlog-$projectId')),
          AppView.projectSettings => ProjectSettingsScreen(projectId, key: ValueKey('ps-$projectId')),
          _ => CanvasView(projectId, key: ValueKey('canvas-$projectId')),
        },
      ),
    ]);
  }
}
