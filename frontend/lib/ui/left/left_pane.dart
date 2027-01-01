import 'package:flutter_svg/flutter_svg.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/cat_filter.dart';
import 'package:meowstro/state/kitten_activity.dart';
import 'package:meowstro/state/project_activity.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/replica_logic.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:meowstro/ui/center/project_shell.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/git_kind_icon.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/left/cat_menu.dart';
import 'package:meowstro/ui/left/left_badge.dart';
import 'package:meowstro/ui/left/left_row.dart';
import 'package:meowstro/ui/left/left_search_results.dart';
import 'package:meowstro/ui/left/left_section_header.dart';
import 'package:meowstro/ui/left/project_menu.dart';
import 'package:meowstro/ui/left/usage_widget.dart';
import 'package:meowstro/ui/theme.dart';

final searchFocusProvider = Provider<FocusNode>((ref) {
  final n = FocusNode();
  ref.onDispose(n.dispose);
  return n;
});

class LeftPane extends ConsumerStatefulWidget {
  const LeftPane({super.key});
  @override
  ConsumerState<LeftPane> createState() => _LeftPaneState();
}

class _LeftPaneState extends ConsumerState<LeftPane> {
  final _search = TextEditingController();
  @override
  void dispose() {
    _search.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final sel = ref.watch(selectionProvider);
    final nav = ref.read(selectionProvider.notifier);
    final projects = ref.watch(projectsProvider).value ?? const <Project>[];
    final agents = ref.watch(agentsProvider).value ?? const <Agent>[];
    final feed = ref.watch(feedProvider).value ?? const <FeedItem>[];
    final activeBoops = (ref.watch(boopsProvider).value ?? const <Boop>[]).where((b) => b.enabled).length;
    final readLocally = ref.watch(purrsReadLocallyProvider);
    final unreadPurrs = (ref.watch(purrsProvider).value ?? const <FeedItem>[]).where((f) => f.state == 'open' && !readLocally.contains(f.id)).length;
    final pmap = {for (final p in projects) p.id: p};
    final nodes = ref.watch(nodesProvider).value ?? const <MNode>[];
    final purrs = agents.where((a) => a.isPurrvisor).toList();
    // kittens grouped under the cat that spawned them (siblings adjacent), those without a parent last
    final workers = agents.where((a) => !a.isPurrvisor).toList()
      ..sort((a, b) {
        final pa = parentLabel(a, agents), pb = parentLabel(b, agents);
        if (pa.isEmpty != pb.isEmpty) return pa.isEmpty ? 1 : -1;
        final c = pa.toLowerCase().compareTo(pb.toLowerCase());
        return c != 0 ? c : a.name.toLowerCase().compareTo(b.name.toLowerCase()); // sort() isn't stable: keep siblings in a fixed order
      });
    final q = ref.watch(searchQueryProvider);
    final searchFocus = ref.watch(searchFocusProvider);
    final collapsed = ref.watch(collapsedSectionsProvider);
    final toggle = ref.read(collapsedSectionsProvider.notifier).toggle;
    // "Filter cats by selection": the Purrvisors and Kittens lists keep only the cats related to the selection
    final pinnedId = ref.watch(pinnedFilterProvider);
    final pinnedFilter = pinnedCatFilter(pinnedId: pinnedId, agents: agents, projects: projects);
    final pinToggle = ref.read(pinnedFilterProvider.notifier).toggle;
    final filter = pinnedFilter ?? (ref.watch(filterCatsProvider) ? catFilterFor(view: sel.view, selectedId: sel.id, agents: agents, projects: projects) : null);
    final purrFilter = filter != null && filter.purrvisors ? filter : null;
    final workerFilter = filter != null && filter.kittens ? filter : null;
    final purrsShown = applyCatFilter(purrs, purrFilter);
    final workersShown = applyCatFilter(workers, workerFilter);

    return Container(
      color: C.panel,
      child: Column(children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(8, 8, 8, 0),
          child: Row(children: [
            TinyIcon(Icons.settings_outlined, 'Settings', () => nav.go(AppView.settings), size: 20),
            const SizedBox(width: 4),
            Expanded(
              child: SizedBox(
                height: 34,
                child: TextField(
                  controller: _search,
                  focusNode: searchFocus,
                  style: const TextStyle(fontSize: 13),
                  onChanged: (v) => ref.read(searchQueryProvider.notifier).set(v),
                  decoration: InputDecoration(
                    hintText: 'Search',
                    hintStyle: const TextStyle(color: C.dim),
                    prefixIcon: const Icon(Icons.search, size: 16, color: C.dim),
                    suffixIcon: q.isEmpty
                        ? const Padding(padding: EdgeInsets.only(right: 10, top: 9), child: Text('⌘K', style: TextStyle(color: C.dim, fontSize: 11)))
                        : IconButton(
                            icon: const Icon(Icons.close, size: 14),
                            onPressed: () {
                              _search.clear();
                              ref.read(searchQueryProvider.notifier).set('');
                            }),
                  ),
                ),
              ),
            ),
          ]),
        ),
        Expanded(
          child: q.trim().isNotEmpty
              ? LeftSearchResults(agents: agents, projects: projects)
              : ListView(padding: const EdgeInsets.only(bottom: 8), children: [
                  LeftRow(
                    leading: Icon(Icons.warning_amber_rounded, size: 20, color: feed.isEmpty ? C.dim : C.accent),
                    title: 'Hairballs',
                    sub: feed.isEmpty ? 'Nothing needs you' : '${feed.length} need${feed.length == 1 ? 's' : ''} you',
                    selected: sel.view == AppView.hairballs,
                    onTap: () => nav.go(AppView.hairballs),
                    trailing: feed.isEmpty ? null : LeftBadge(feed.length),
                  ),
                  LeftRow(
                    leading: Icon(Icons.favorite_border, size: 20, color: unreadPurrs == 0 ? C.dim : C.accent),
                    title: 'Purrs',
                    sub: unreadPurrs == 0 ? 'Progress updates' : '$unreadPurrs new',
                    selected: sel.view == AppView.purrs,
                    onTap: () => nav.go(AppView.purrs),
                    trailing: unreadPurrs == 0 ? null : LeftBadge(unreadPurrs),
                  ),
                  LeftRow(
                    leading: Icon(Icons.pets, size: 20, color: C.dim),
                    title: 'Boops',
                    sub: activeBoops == 0 ? 'Automations' : '$activeBoops active',
                    selected: sel.view == AppView.boops,
                    onTap: () => nav.go(AppView.boops),
                  ),
                  LeftRow(
                    leading: SvgPicture.asset('assets/icons/brain.svg', width: 20, height: 20, colorFilter: const ColorFilter.mode(C.dim, BlendMode.srcIn)),
                    title: 'Knowledge',
                    sub: 'Logs and manuals',
                    selected: sel.view == AppView.knowledge,
                    onTap: () => nav.go(AppView.knowledge),
                  ),
                  LeftSectionHeader('Projects', section: sectionProjects, collapsed: collapsed.contains(sectionProjects), onToggle: toggle, trailing: TinyIcon(Icons.add, 'Add project', () => nav.go(AppView.addProject))),
                  for (final p in collapsed.contains(sectionProjects) ? const <Project>[] : projects)
                    LeftRow(
                      leading: GitKindIcon(p.upstreamKind, size: 20),
                      title: p.name,
                      sub: '${p.upstreamKind == 'github' ? 'github' : p.upstreamKind == 'none' ? 'mesh (no upstream)' : p.upstreamKind} · ${p.agentCount} agent${p.agentCount == 1 ? '' : 's'}',
                      status: projectActivity(p.id, agents).dotStatus,
                      tasksRunning: projectActivity(p.id, agents).showsTasks ? 1 : 0,
                      selected: isProjectView(sel.view) && sel.id == p.id,
                      onTap: () => nav.openProject(p.id),
                      onDoubleTap: () => pinToggle(p.id),
                      pinned: pinnedFilter != null && pinnedId == p.id,
                      onMenu: (at) => showProjectMenu(context, ref, p, at),
                    ),
                  LeftSectionHeader('Purrvisors', section: sectionPurrvisors, collapsed: collapsed.contains(sectionPurrvisors), onToggle: toggle, filterTooltip: purrFilter?.label, trailing: TinyIcon(Icons.add, 'New Purrvisor', () => nav.go(AppView.newPurrvisor))),
                  for (final a in collapsed.contains(sectionPurrvisors) ? const <Agent>[] : purrsShown)
                    LeftRow(
                      leading: CatAvatar(a.avatarSeed, size: 26, bowtie: true),
                      title: a.name,
                      sub: withOwner(a, [
                        (a.projectIds.isEmpty ? [a.projectId] : a.projectIds).map((id) => pmap[id]?.name ?? '').where((s) => s.isNotEmpty).join(', '),
                        a.status
                      ].where((s) => s.isNotEmpty).join(' · ')),
                      dim: ownerOffline(a, nodes),
                      status: a.status,
                      tasksRunning: a.tasksRunning,
                      contextTokens: a.contextTokens,
                      contextWindow: a.contextWindow,
                      compacting: a.statusText == 'compacting',
                      activeKittens: activeKittens(a.id, agents),
                      selected: sel.view == AppView.agent && sel.id == a.id,
                      onTap: () => nav.go(AppView.agent, id: a.id),
                      onDoubleTap: () => pinToggle(a.id),
                      pinned: pinnedFilter != null && pinnedId == a.id,
                      onMenu: (at) => showCatMenu(context, ref, a, at),
                    ),
                  LeftSectionHeader('Kittens', section: sectionKittens, collapsed: collapsed.contains(sectionKittens), onToggle: toggle, filterTooltip: workerFilter?.label, trailing: TinyIcon(Icons.add, 'Spawn kitten', () => nav.go(AppView.spawn))),
                  for (final a in collapsed.contains(sectionKittens) ? const <Agent>[] : workersShown)
                    LeftRow(
                      leading: CatAvatar(a.avatarSeed, size: 26),
                      title: a.name,
                      sub: withOwner(a, agentSub(a, pmap, agents)),
                      dim: ownerOffline(a, nodes),
                      indent: parentLabel(a, agents).isNotEmpty,
                      tooltip: [if (a.branch.isNotEmpty) 'branch ${a.branch}', if (a.worktreePath.isNotEmpty) 'worktree ${a.worktreePath}'].join('\n'),
                      status: a.status,
                      tasksRunning: a.tasksRunning,
                      contextTokens: a.contextTokens,
                      contextWindow: a.contextWindow,
                      compacting: a.statusText == 'compacting',
                      selected: sel.view == AppView.agent && sel.id == a.id,
                      onTap: () => nav.go(AppView.agent, id: a.id),
                      onMenu: (at) => showCatMenu(context, ref, a, at),
                    ),
                  if (projects.isEmpty && agents.isEmpty)
                    const Padding(padding: EdgeInsets.all(16), child: Text('Nothing here yet. Add a provider account (⚙), a project (＋), then a Purrvisor.', style: TextStyle(color: C.dim, fontSize: 12))),
                ]),
        ),
        const UsageWidget(),
      ]),
    );
  }
}
