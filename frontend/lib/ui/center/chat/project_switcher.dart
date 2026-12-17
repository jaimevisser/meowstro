
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';

// Used by composer to resolve seeds in tests / widgets.

/// Lets an agent that started without a project attach to (or leave) a project.
class ProjectSwitcher extends ConsumerWidget {
  final Agent a;
  const ProjectSwitcher(this.a, {super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final projects = ref.watch(projectsProvider).value ?? const <Project>[];
    final current = projects.where((p) => p.id == a.projectId).firstOrNull;
    return PopupMenuButton<String>(
      tooltip: 'Attach this agent to a project',
      onSelected: (id) async {
        await guarded(context, () => ref.read(apiProvider).setAgentProject(a.id, id), ok: id.isEmpty ? 'Detached from project' : 'Attached');
        ref.invalidate(agentsProvider);
      },
      itemBuilder: (_) => [
        const PopupMenuItem(value: '', child: Text('No project')),
        for (final p in projects) PopupMenuItem(value: p.id, child: Text(p.name)),
      ],
      child: Pill(current?.name ?? 'No project', icon: Icons.folder_outlined),
    );
  }
}
