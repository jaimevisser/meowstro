

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/common/format.dart';

/// The cat that spawned [a]: `parent_name` if the backend sent one (works for archived parents), else a lookup by `parent_id` in [all]; '' if none.
String parentLabel(Agent a, Iterable<Agent> all) {
  if (a.parentName.isNotEmpty) return a.parentName;
  if (a.parentId.isEmpty) return '';
  return all.where((p) => p.id == a.parentId).firstOrNull?.name ?? '';
}

/// Sidebar subtitle of a kitten: project and parent (the branch and worktree live in the row tooltip, chat header and kitten settings).
String agentSub(Agent a, Map<String, Project> projects, [Iterable<Agent> all = const []]) {
  final p = projects[a.projectId]?.name ?? '';
  final par = parentLabel(a, all);
  return [p, if (par.isNotEmpty) '↳ $par', if (a.weightedTokens > 0) '${formatTokens(a.weightedTokens)} wtk'].where((s) => s.isNotEmpty).join(' · ');
}
