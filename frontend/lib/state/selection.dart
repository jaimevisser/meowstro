import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/changes_logic.dart';

// ---- selection ---------------------------------------------------------

enum AppView { empty, hairballs, purrs, boops, knowledge, project, projectFiles, projectGit, projectLogs, projectBacklog, agent, settings, projectSettings, newPurrvisor, addProject, spawn }

class Selection {
  final AppView view;
  final String id; // project / agent id
  final String feedId; // feed item that triggered the selection (for diff)
  final String diffPath;
  final String diffLayer; // all (net, the default) | uncommitted | committed: the group a file was clicked in
  final bool forceDiff; // e.g. /diff typed in the composer
  const Selection(this.view, {this.id = '', this.feedId = '', this.diffPath = '', this.diffLayer = 'all', this.forceDiff = false});
}

/// Views that are remembered across restarts; forms and one-off screens (new Purrvisor, add project, spawn) are not.
const _restorable = {AppView.hairballs, AppView.purrs, AppView.boops, AppView.knowledge, AppView.project, AppView.projectFiles, AppView.projectGit, AppView.projectLogs, AppView.projectBacklog, AppView.agent, AppView.settings, AppView.projectSettings};
const _lastViewKey = 'last_view', _lastIdKey = 'last_id';

/// The tabs of a project page; each project remembers the last one open in it.
const projectTabViews = {AppView.project, AppView.projectFiles, AppView.projectGit, AppView.projectLogs, AppView.projectBacklog, AppView.projectSettings};
String _tabKey(String projectId) => 'project_tab_$projectId';

class SelectionNotifier extends Notifier<Selection> {
  bool _navigated = false;
  final Map<String, AppView> _projectTabs = {}; // project id -> last open tab, for this session

  @override
  Selection build() {
    listenSelf((_, next) {
      if (projectTabViews.contains(next.view) && next.id.isNotEmpty) {
        _projectTabs[next.id] = next.view;
        _saveTab(next.id, next.view);
      }
      if (_restorable.contains(next.view)) _save(next);
    });
    _restore();
    return const Selection(AppView.empty);
  }

  Future<void> _saveTab(String projectId, AppView v) async {
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.setString(_tabKey(projectId), v.name);
    } catch (_) {}
  }

  /// The tab last open in [projectId]: this session's, else the saved one, else the Canvas (also when the saved name is unknown).
  Future<AppView> _lastTab(String projectId) async {
    final mem = _projectTabs[projectId];
    if (mem != null) return mem;
    try {
      final prefs = await SharedPreferences.getInstance();
      final saved = prefs.getString(_tabKey(projectId));
      return projectTabViews.where((v) => v.name == saved).firstOrNull ?? AppView.project;
    } catch (_) {
      return AppView.project;
    }
  }

  /// Opens a project on the tab that was last open in it (Canvas the first time).
  Future<void> openProject(String id) async {
    final mem = _projectTabs[id];
    if (mem != null) return go(mem, id: id);
    _navigated = true;
    final v = await _lastTab(id);
    if (!ref.mounted) return;
    go(v, id: id);
  }

  Future<void> _save(Selection s) async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(_lastViewKey, s.view.name);
    await prefs.setString(_lastIdKey, s.id);
  }

  /// Reopens where the user left off, once the first-run steps (account, project, Purrvisor) are done and the remembered
  /// project/agent still exists. Never overrides a choice the user has already made.
  Future<void> _restore() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final view = AppView.values.where((v) => v.name == prefs.getString(_lastViewKey)).firstOrNull;
      final id = prefs.getString(_lastIdKey) ?? '';
      if (view == null || !_restorable.contains(view)) return;
      final accounts = await ref.read(accountsProvider.future);
      final projects = await ref.read(projectsProvider.future);
      final agents = await ref.read(agentsProvider.future);
      if (accounts.isEmpty || projects.isEmpty || !agents.any((a) => a.isPurrvisor)) return;
      final exists = switch (view) {
        AppView.project || AppView.projectFiles || AppView.projectGit || AppView.projectLogs || AppView.projectBacklog || AppView.projectSettings => projects.any((p) => p.id == id),
        AppView.agent => agents.any((a) => a.id == id),
        _ => true,
      };
      if (!exists || _navigated || !ref.mounted) return;
      state = Selection(view, id: id);
    } catch (_) {
      // Remembering the last view is a convenience; the empty state is the fallback.
    }
  }

  void go(AppView v, {String id = '', String feedId = '', String diffPath = '', bool forceDiff = false}) {
    _navigated = true;
    state = Selection(v, id: id, feedId: feedId, diffPath: diffPath, forceDiff: forceDiff);
  }

  /// Picks a file (or, with an empty [p], the whole net diff). [layer] is the group the file was clicked in.
  void setDiffPath(String p, {String layer = 'all'}) =>
      state = Selection(state.view, id: state.id, feedId: state.feedId, diffPath: p, diffLayer: p.isEmpty ? 'all' : layer, forceDiff: state.forceDiff);
}

final selectionProvider = NotifierProvider<SelectionNotifier, Selection>(SelectionNotifier.new);

/// Drops a removed project from the app: the project and cat lists refetch, and if the project was open the
/// selection moves to another project (the first left) or to the empty state.
void forgetProject(WidgetRef ref, String id) {
  final sel = ref.read(selectionProvider);
  final remaining = (ref.read(projectsProvider).value ?? const <Project>[]).where((p) => p.id != id);
  ref.invalidate(projectsProvider);
  ref.invalidate(agentsProvider);
  final inProject = sel.view == AppView.project || sel.view == AppView.projectFiles || sel.view == AppView.projectGit || sel.view == AppView.projectLogs || sel.view == AppView.projectBacklog || sel.view == AppView.projectSettings;
  if (sel.id != id || !inProject) return;
  final nav = ref.read(selectionProvider.notifier);
  if (remaining.isEmpty) {
    nav.go(AppView.empty);
  } else {
    nav.go(AppView.project, id: remaining.first.id);
  }
}

/// Agent id whose diff the right pane should show, or null (pane hidden).
final rightPaneAgentProvider = Provider<String?>((ref) {
  final sel = ref.watch(selectionProvider);
  final agents = ref.watch(agentsProvider).value ?? const <Agent>[];
  final feed = ref.watch(feedProvider).value ?? const <FeedItem>[];
  if (sel.feedId.isNotEmpty) {
    for (final f in feed) {
      if (f.id == sel.feedId && f.diffRef.isNotEmpty) return f.agentId;
    }
  }
  if (sel.view == AppView.agent && sel.forceDiff) return sel.id;
  if (sel.view == AppView.agent) {
    // layer-aware: a cat whose net diff is empty can still have uncommitted or committed changes (A→B, then B→A).
    // Until the change set loads, the agent's net summary decides.
    final cs = ref.watch(changesProvider(sel.id)).value;
    if (cs != null) return nothingToReviewSet(cs) ? null : sel.id;
    for (final a in agents) {
      if (a.id == sel.id && a.changes.files > 0) return a.id;
    }
  }
  return null;
});
