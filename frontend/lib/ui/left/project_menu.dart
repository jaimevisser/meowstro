import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Actions of a project's row menu (right-click or long-press in the left pane).
enum ProjectAction { settings, remove }

List<PopupMenuEntry<ProjectAction>> projectMenuItems() {
  PopupMenuItem<ProjectAction> item(ProjectAction v, IconData icon, String label, {Color color = C.text}) => PopupMenuItem(
    value: v,
    child: Row(
      children: [
        Icon(icon, size: 18, color: color),
        const SizedBox(width: 10),
        Text(label, style: TextStyle(color: color)),
      ],
    ),
  );
  return [item(ProjectAction.settings, Icons.settings_outlined, 'Settings'), item(ProjectAction.remove, Icons.delete_outline, 'Remove', color: C.bad)];
}

/// Opens the menu of [p] at [at] (global position) and runs the chosen action.
Future<void> showProjectMenu(BuildContext context, WidgetRef ref, Project p, Offset at) async {
  final size = MediaQuery.sizeOf(context);
  final choice = await showMenu<ProjectAction>(context: context, position: RelativeRect.fromLTRB(at.dx, at.dy, size.width - at.dx, size.height - at.dy), items: projectMenuItems());
  if (choice != null && context.mounted) {
    await runProjectAction(context, ref, p, choice);
  }
}

Future<void> runProjectAction(BuildContext context, WidgetRef ref, Project p, ProjectAction action) async {
  switch (action) {
    case ProjectAction.settings:
      ref.read(selectionProvider.notifier).go(AppView.projectSettings, id: p.id);
    case ProjectAction.remove:
      await removeProject(context, ref, p);
  }
}

/// Asks for confirmation, then removes the project completely on this node. The upstream repository is never touched.
Future<void> removeProject(BuildContext context, WidgetRef ref, Project p) async {
  final ok = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: Text('Remove ${p.name}?'),
      content: Text(
        'This removes ${p.name} completely: its cats, canvas, tasks and the local copy of the repository on this node. '
        '${p.upstreamKind == 'github' || p.upstreamKind == 'gitlab' ? 'The ${p.upstreamKind == 'gitlab' ? 'GitLab' : 'GitHub'} repository is not touched.' : 'Nothing upstream is touched.'}',
      ),
      actions: [
        TextButton(autofocus: true, onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
        FilledButton(
          style: FilledButton.styleFrom(backgroundColor: C.bad),
          onPressed: () => Navigator.pop(ctx, true),
          child: const Text('Remove project'),
        ),
      ],
    ),
  );
  if (ok != true || !context.mounted) return;
  final done = await guarded(context, () => ref.read(apiProvider).deleteProject(p.id), ok: '${p.name} removed');
  if (done) forgetProject(ref, p.id);
}
