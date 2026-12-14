import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../state/providers.dart';
import '../settings/project_settings.dart';
import '../theme.dart';
import 'canvas_view.dart';
import 'files_tab.dart';
import 'git_tab.dart';

/// The views that belong to one project; they share the tab bar of [ProjectShell].
bool isProjectView(AppView v) => const {AppView.project, AppView.projectFiles, AppView.projectGit, AppView.projectSettings}.contains(v);

/// Tabs above a project: Canvas, Files, Git, Settings. The tab is part of the selection, so it is remembered and the
/// project cog in the left panel can open straight on Settings.
class ProjectShell extends ConsumerWidget {
  final String projectId;
  final AppView tab;
  const ProjectShell(this.projectId, this.tab, {super.key});

  static const _tabs = [
    (AppView.project, Icons.dashboard_outlined, 'Canvas'),
    (AppView.projectFiles, Icons.folder_open_outlined, 'Files'),
    (AppView.projectGit, Icons.account_tree_outlined, 'Git'),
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
            _Tab(icon: t.$2, label: t.$3, selected: t.$1 == tab, onTap: () => nav.go(t.$1, id: projectId)),
        ]),
      ),
      Expanded(
        child: switch (tab) {
          AppView.projectFiles => FilesTab(projectId, key: ValueKey('files-$projectId')),
          AppView.projectGit => GitTab(projectId, key: ValueKey('git-$projectId')),
          AppView.projectSettings => ProjectSettingsScreen(projectId, key: ValueKey('ps-$projectId')),
          _ => CanvasView(projectId, key: ValueKey('canvas-$projectId')),
        },
      ),
    ]);
  }
}

class _Tab extends StatelessWidget {
  final IconData icon;
  final String label;
  final bool selected;
  final VoidCallback onTap;
  const _Tab({required this.icon, required this.label, required this.selected, required this.onTap});
  @override
  Widget build(BuildContext context) => InkWell(
        onTap: onTap,
        canRequestFocus: false,
        child: Container(
          height: 40,
          padding: const EdgeInsets.symmetric(horizontal: 12),
          decoration: BoxDecoration(border: Border(bottom: BorderSide(color: selected ? C.accent : Colors.transparent, width: 2))),
          child: Row(children: [
            Icon(icon, size: 16, color: selected ? C.accent : C.dim),
            const SizedBox(width: 6),
            Text(label, style: TextStyle(fontSize: 13, color: selected ? C.text : C.dim)),
          ]),
        ),
      );
}
