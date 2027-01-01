import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';

/// The cats the left pane keeps when "Filter cats by selection" is on.
class CatFilter {
  /// Ids of the cats (Purrvisors and kittens) that stay listed.
  final Set<String> ids;

  /// What the filter is, for the tooltip of the section headers.
  final String label;

  /// Which lists the filter narrows; a list it does not narrow is shown whole.
  final bool purrvisors, kittens;
  const CatFilter(this.ids, this.label, {this.purrvisors = true, this.kittens = true});
}

/// The filter for the current selection, or null when nothing narrows the lists (no project or cat selected), in
/// which case every cat is listed.
///
/// - A **project** (project view, its files, git or settings): the cats whose projects include it (`project_ids`,
///   or `project_id` when that list is empty).
/// - A **Purrvisor** (its chat or settings): the kittens below it (`parent_id`, also kittens spawned by kittens). The
///   Purrvisors list is not narrowed.
/// - A **kitten**: its parent, and its siblings (kittens with the same parent), and itself. A kitten without a parent
///   lists only itself.
CatFilter? catFilterFor({
  required AppView view,
  required String selectedId,
  required List<Agent> agents,
  required List<Project> projects,
}) {
  if (selectedId.isEmpty) return null;
  if (view == AppView.project ||
      view == AppView.projectFiles ||
      view == AppView.projectGit ||
      view == AppView.projectLogs ||
      view == AppView.projectBacklog ||
      view == AppView.projectSettings) {
    return _projectFilter(selectedId, agents, projects);
  }
  if (view == AppView.agent) {
    return _catFilter(selectedId, agents);
  }
  return null;
}

CatFilter? _projectFilter(
  String projectId,
  List<Agent> agents,
  List<Project> projects,
) {
  final project = projects.where((p) => p.id == projectId).firstOrNull;
  if (project == null) return null;
  final ids = {
    for (final a in agents)
      if ((a.projectIds.isEmpty ? [a.projectId] : a.projectIds).contains(
        projectId,
      ))
        a.id,
  };
  return CatFilter(ids, 'Only cats in project ${project.name}');
}

CatFilter? _catFilter(String catId, List<Agent> agents) {
  final cat = agents.where((a) => a.id == catId).firstOrNull;
  if (cat == null) return null;
  if (cat.isPurrvisor) {
    return CatFilter({
      cat.id,
      ..._descendants(cat.id, agents),
    }, 'Only the kittens of ${cat.name}', purrvisors: false);
  }
  if (cat.parentId.isEmpty) return CatFilter({cat.id}, 'Only ${cat.name}');
  final parent = agents.where((a) => a.id == cat.parentId).firstOrNull;
  final parentName = parent?.name ?? cat.parentName;
  return CatFilter(
    {
      cat.id,
      cat.parentId,
      ...agents.where((a) => a.parentId == cat.parentId).map((a) => a.id),
    },
    'Only ${cat.name}, ${parentName.isEmpty ? 'its parent' : parentName} and siblings',
  );
}

/// Ids of everything below [rootId] in the parent tree (children, grandchildren, ...). Cycles are cut.
List<String> _descendants(String rootId, List<Agent> agents) {
  final out = <String>[];
  final seen = <String>{rootId};
  var frontier = [rootId];
  while (frontier.isNotEmpty) {
    final next = <String>[];
    for (final a in agents) {
      if (a.parentId.isNotEmpty &&
          frontier.contains(a.parentId) &&
          seen.add(a.id)) {
        out.add(a.id);
        next.add(a.id);
      }
    }
    frontier = next;
  }
  return out;
}

/// The agents a list keeps under [filter]; all of them when there is no filter.
List<Agent> applyCatFilter(List<Agent> agents, CatFilter? filter) =>
    filter == null
    ? agents
    : agents.where((a) => filter.ids.contains(a.id)).toList();

/// The filter pinned on [pinnedId] (a project or a Purrvisor), or null when nothing is pinned or the pinned project or
/// Purrvisor is gone. A pinned filter replaces the automatic one.
CatFilter? pinnedCatFilter({
  required String pinnedId,
  required List<Agent> agents,
  required List<Project> projects,
}) {
  if (pinnedId.isEmpty) return null;
  if (projects.any((p) => p.id == pinnedId)) return _projectFilter(pinnedId, agents, projects);
  final cat = agents.where((a) => a.id == pinnedId && a.isPurrvisor).firstOrNull;
  return cat == null ? null : _catFilter(cat.id, agents);
}
