import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/cat_filter.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/center/project_shell.dart';
import 'package:meowstro/ui/left/cat_menu.dart';
import 'package:meowstro/ui/left/project_menu.dart';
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
    final filter = ref.watch(filterCatsProvider) ? catFilterFor(view: sel.view, selectedId: sel.id, agents: agents, projects: projects) : null;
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
              ? _SearchResults(agents: agents, projects: projects)
              : ListView(padding: const EdgeInsets.only(bottom: 8), children: [
                  _Row(
                    leading: Icon(Icons.warning_amber_rounded, size: 20, color: feed.isEmpty ? C.dim : C.accent),
                    title: 'Hairballs',
                    sub: feed.isEmpty ? 'Nothing needs you' : '${feed.length} need${feed.length == 1 ? 's' : ''} you',
                    selected: sel.view == AppView.hairballs,
                    onTap: () => nav.go(AppView.hairballs),
                    trailing: feed.isEmpty ? null : _Badge(feed.length),
                  ),
                  _Row(
                    leading: Icon(Icons.favorite_border, size: 20, color: unreadPurrs == 0 ? C.dim : C.accent),
                    title: 'Purrs',
                    sub: unreadPurrs == 0 ? 'Progress updates' : '$unreadPurrs new',
                    selected: sel.view == AppView.purrs,
                    onTap: () => nav.go(AppView.purrs),
                    trailing: unreadPurrs == 0 ? null : _Badge(unreadPurrs),
                  ),
                  _Row(
                    leading: Icon(Icons.pets, size: 20, color: C.dim),
                    title: 'Boops',
                    sub: activeBoops == 0 ? 'Automations' : '$activeBoops active',
                    selected: sel.view == AppView.boops,
                    onTap: () => nav.go(AppView.boops),
                  ),
                  _SectionHeader('Projects', section: sectionProjects, collapsed: collapsed.contains(sectionProjects), onToggle: toggle, trailing: TinyIcon(Icons.add, 'Add project', () => nav.go(AppView.addProject))),
                  for (final p in collapsed.contains(sectionProjects) ? const <Project>[] : projects)
                    _Row(
                      leading: const Icon(Icons.folder_outlined, size: 20, color: C.dim),
                      title: p.name,
                      sub: '${p.upstreamKind == 'github' ? 'github' : p.upstreamKind == 'none' ? 'mesh (no upstream)' : p.upstreamKind} · ${p.agentCount} agent${p.agentCount == 1 ? '' : 's'}',
                      selected: isProjectView(sel.view) && sel.id == p.id,
                      onTap: () => nav.go(AppView.project, id: p.id),
                      onMenu: (at) => showProjectMenu(context, ref, p, at),
                    ),
                  _SectionHeader('Purrvisors', section: sectionPurrvisors, collapsed: collapsed.contains(sectionPurrvisors), onToggle: toggle, filterTooltip: purrFilter?.label, trailing: TinyIcon(Icons.add, 'New Purrvisor', () => nav.go(AppView.newPurrvisor))),
                  for (final a in collapsed.contains(sectionPurrvisors) ? const <Agent>[] : purrsShown)
                    _Row(
                      leading: CatAvatar(a.avatarSeed, size: 26, bowtie: true),
                      title: a.name,
                      sub: [
                        (a.projectIds.isEmpty ? [a.projectId] : a.projectIds).map((id) => pmap[id]?.name ?? '').where((s) => s.isNotEmpty).join(', '),
                        a.status
                      ].where((s) => s.isNotEmpty).join(' · '),
                      status: a.status,
                      tasksRunning: a.tasksRunning,
                      contextTokens: a.contextTokens,
                      contextWindow: a.contextWindow,
                      selected: sel.view == AppView.agent && sel.id == a.id,
                      onTap: () => nav.go(AppView.agent, id: a.id),
                      onMenu: (at) => showCatMenu(context, ref, a, at),
                    ),
                  _SectionHeader('Kittens', section: sectionKittens, collapsed: collapsed.contains(sectionKittens), onToggle: toggle, filterTooltip: workerFilter?.label, trailing: TinyIcon(Icons.add, 'Spawn kitten', () => nav.go(AppView.spawn))),
                  for (final a in collapsed.contains(sectionKittens) ? const <Agent>[] : workersShown)
                    _Row(
                      leading: CatAvatar(a.avatarSeed, size: 26),
                      title: a.name,
                      sub: agentSub(a, pmap, agents),
                      indent: parentLabel(a, agents).isNotEmpty,
                      tooltip: [if (a.branch.isNotEmpty) 'branch ${a.branch}', if (a.worktreePath.isNotEmpty) 'worktree ${a.worktreePath}'].join('\n'),
                      status: a.status,
                      tasksRunning: a.tasksRunning,
                      contextTokens: a.contextTokens,
                      contextWindow: a.contextWindow,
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

/// A left pane section header: the title (and a chevron) toggles the section; [trailing] (the ＋) stays separate.
/// [filterTooltip] set = the section is narrowed by the selection; the icon's tooltip says how.
class _SectionHeader extends StatelessWidget {
  final String title, section;
  final bool collapsed;
  final void Function(String section) onToggle;
  final String? filterTooltip;
  final Widget trailing;
  const _SectionHeader(this.title, {required this.section, required this.collapsed, required this.onToggle, required this.trailing, this.filterTooltip});
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.fromLTRB(12, 14, 8, 4),
        child: Row(children: [
          Expanded(
            child: InkWell(
              key: ValueKey('section-$section'),
              onTap: () => onToggle(section),
              child: Row(children: [
                Icon(collapsed ? Icons.chevron_right : Icons.expand_more, size: 16, color: C.dim),
                const SizedBox(width: 2),
                Flexible(child: Text(title.toUpperCase(), style: const TextStyle(fontSize: 10.5, letterSpacing: .8, color: C.dim), overflow: TextOverflow.ellipsis)),
                if (filterTooltip != null) ...[
                  const SizedBox(width: 6),
                  Tooltip(message: filterTooltip!, child: Icon(Icons.filter_alt_outlined, key: ValueKey('section-filter-$section'), size: 13, color: C.dim)),
                ],
              ]),
            ),
          ),
          trailing,
        ]),
      );
}

class _Badge extends StatelessWidget {
  final int n;
  const _Badge(this.n);
  @override
  Widget build(BuildContext context) => Container(
      padding: const EdgeInsets.symmetric(horizontal: 6),
      decoration: BoxDecoration(color: C.accent, borderRadius: BorderRadius.circular(9)),
      child: Text('$n', style: const TextStyle(color: Colors.black, fontSize: 11, fontWeight: FontWeight.w600)));
}

class _Row extends StatefulWidget {
  final Widget leading;
  final String title, sub;
  final String? status;
  final int tasksRunning, contextTokens, contextWindow;
  final bool selected;
  final VoidCallback onTap;
  /// Opens the row's menu at a global position (secondary tap or long-press).
  final void Function(Offset at)? onMenu;
  final Widget? trailing;
  final bool indent; // a kitten grouped under its parent
  final String tooltip;
  const _Row({required this.leading, required this.title, required this.sub, this.status, this.tasksRunning = 0, this.contextTokens = 0, this.contextWindow = 0, required this.selected, required this.onTap, this.onMenu, this.trailing, this.indent = false, this.tooltip = ''});
  @override
  State<_Row> createState() => _RowState();
}

class _RowState extends State<_Row> {
  bool hover = false;
  @override
  Widget build(BuildContext context) {
    final row = _row();
    return widget.tooltip.isEmpty ? row : Tooltip(message: widget.tooltip, waitDuration: const Duration(milliseconds: 600), child: row);
  }

  Widget _row() => MouseRegion(
        onEnter: (_) => setState(() => hover = true),
        onExit: (_) => setState(() => hover = false),
        child: GestureDetector(
          onSecondaryTapUp: widget.onMenu == null ? null : (d) => widget.onMenu!(d.globalPosition),
          onLongPressStart: widget.onMenu == null ? null : (d) => widget.onMenu!(d.globalPosition),
          child: InkWell(
            onTap: widget.onTap,
            child: Container(
              padding: const EdgeInsets.fromLTRB(9, 6, 8, 6),
              decoration: BoxDecoration(
                color: widget.selected || hover ? C.panel2 : null,
                // a kitten under its parent keeps the avatar edge of the other rows; a faint guide in the border slot marks the group
                border: Border(left: BorderSide(color: widget.selected ? C.accent : (widget.indent ? C.line : Colors.transparent), width: 3)),
              ),
              child: Row(children: [
                SizedBox(width: 28, child: Center(child: widget.leading)),
                const SizedBox(width: 8),
                Expanded(
                    child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(widget.title, style: const TextStyle(fontSize: 13), overflow: TextOverflow.ellipsis),
                  if (widget.sub.isNotEmpty) Text(widget.sub, style: const TextStyle(color: C.dim, fontSize: 11), overflow: TextOverflow.ellipsis),
                ])),
                if (widget.trailing != null) Padding(padding: const EdgeInsets.only(left: 4), child: widget.trailing),
                if (widget.status != null) Padding(padding: const EdgeInsets.only(left: 4), child: StatusDot(widget.status!, tasksRunning: widget.tasksRunning, contextTokens: widget.contextTokens, contextWindow: widget.contextWindow)),
              ]),
            ),
          ),
        ),
      );
}

class _SearchResults extends ConsumerWidget {
  final List<Agent> agents;
  final List<Project> projects;
  const _SearchResults({required this.agents, required this.projects});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final res = ref.watch(searchResultsProvider);
    return res.when(
      loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
      error: (e, _) => Padding(padding: const EdgeInsets.all(12), child: Text('$e', style: const TextStyle(color: C.bad))),
      data: (hits) => hits.isEmpty
          ? const Padding(padding: EdgeInsets.all(12), child: Text('No results', style: TextStyle(color: C.dim)))
          : ListView(children: [
              for (final h in hits)
                ListTile(
                  dense: true,
                  title: Text(h.title, maxLines: 1, overflow: TextOverflow.ellipsis),
                  subtitle: Text('${h.kind} · ${h.snippet}', maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim, fontSize: 11)),
                  onTap: () {
                    final nav = ref.read(selectionProvider.notifier);
                    if (h.kind == 'project') {
                      nav.go(AppView.project, id: h.refId);
                    } else if (h.kind == 'feed') {
                      nav.go(AppView.hairballs);
                    } else if (agents.any((a) => a.id == h.refId)) {
                      nav.go(AppView.agent, id: h.refId);
                    } else if (projects.any((p) => p.id == h.refId)) {
                      nav.go(AppView.project, id: h.refId);
                    }
                  },
                ),
            ]),
    );
  }
}

class UsageWidget extends ConsumerWidget {
  const UsageWidget({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final usage = ref.watch(usageProvider).value ?? const <Usage>[];
    return Container(
      decoration: const BoxDecoration(color: C.panel, border: Border(top: BorderSide(color: C.line))),
      padding: const EdgeInsets.fromLTRB(12, 8, 12, 10),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
        const _NodeChips(),
        const Text('LITTER BOX', style: TextStyle(fontSize: 10.5, letterSpacing: .8, color: C.dim)),
        const SizedBox(height: 6),
        if (usage.isEmpty) const Text('No accounts', style: TextStyle(color: C.dim, fontSize: 11)),
        if (usage.isNotEmpty)
          // one table: the account column and the period-label column take the width they need (shared by all rows, so
          // the bars line up); the bars take the rest
          Table(
            columnWidths: const {0: IntrinsicColumnWidth(), 1: IntrinsicColumnWidth(), 2: FlexColumnWidth()},
            defaultVerticalAlignment: TableCellVerticalAlignment.top,
            children: [for (final u in usage) _accountRow(ref, u)],
          ),
      ]),
    );
  }

  // every cell of the row opens the provider in Settings; the meter tooltips inside keep working
  TableRow _accountRow(WidgetRef ref, Usage u) {
    Widget tap(Widget child, {Key? key, bool tooltip = false}) {
      final region = MouseRegion(
        cursor: SystemMouseCursors.click,
        child: InkWell(key: key, onTap: () => _openProviders(ref), child: child),
      );
      return tooltip ? Tooltip(message: 'Open providers settings', waitDuration: const Duration(milliseconds: 600), child: region) : region;
    }
    const rowHeight = 14.0;
    return TableRow(children: [
      tap(
        Padding(
          padding: const EdgeInsets.only(bottom: 6, right: 8),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
            AccountTag(u.accountId, fallback: u.label, style: const TextStyle(fontSize: 11.5), iconSize: 13),
            if (u.error.isNotEmpty && u.windows.isEmpty) Tooltip(message: u.error, child: const Text('meter unavailable · hover for why', style: TextStyle(fontSize: 9.5, color: C.warn))),
          ]),
        ),
        key: ValueKey('litter-account-${u.accountId}'),
        tooltip: true,
      ),
      tap(
        Padding(
          padding: const EdgeInsets.only(bottom: 6, right: 8),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
            for (final w in u.windows) SizedBox(height: rowHeight, child: Align(alignment: Alignment.centerLeft, child: Text(w.window, style: const TextStyle(fontSize: 9.5, color: C.dim)))),
          ]),
        ),
      ),
      tap(
        Padding(
          padding: const EdgeInsets.only(bottom: 6),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
            for (final w in u.windows)
              Tooltip(
                message: w.quota > 0
                    ? '${w.window}: ${w.percent.toStringAsFixed(0)}%${periodElapsed(w.window, w.resetsAt) != null ? ' · ${(periodElapsed(w.window, w.resetsAt)! * 100).round()}% of the period elapsed' : ''}${w.resetsAt > 0 ? ' · resets in ${resetsIn(w.resetsAt)}' : ''}'
                    : '${w.window}: \$${w.used.toStringAsFixed(2)} spent (no quota set)${w.resetsAt > 0 ? ' · window resets in ${resetsIn(w.resetsAt)}' : ''}',
                child: SizedBox(
                  height: rowHeight,
                  child: Align(
                    alignment: Alignment.centerLeft,
                    child: w.quota > 0
                        ? _PacedBar(percent: w.percent, elapsed: periodElapsed(w.window, w.resetsAt))
                        : Text('\$${w.used.toStringAsFixed(2)} spent', style: const TextStyle(fontSize: 9.5, color: C.dim)),
                  ),
                ),
              ),
          ]),
        ),
      ),
    ]);
  }
}

/// Opens Settings on the providers (accounts) tab.
void _openProviders(WidgetRef ref) {
  ref.read(settingsTabProvider.notifier).set(accountsTab);
  ref.read(selectionProvider.notifier).go(AppView.settings);
}

/// Fraction (0..1) of the usage period that has passed, from the window name and its reset time; null if unknown.
double? periodElapsed(String window, int resetsAtMs) {
  if (resetsAtMs <= 0) return null;
  final reset = DateTime.fromMillisecondsSinceEpoch(resetsAtMs);
  final Duration len = switch (window) {
    '5h' => const Duration(hours: 5),
    'week' => const Duration(days: 7),
    'month' => reset.difference(DateTime(reset.year, reset.month - 1, reset.day, reset.hour, reset.minute)),
    _ => Duration.zero,
  };
  if (len == Duration.zero) return null;
  return (1 - reset.difference(DateTime.now()).inSeconds / len.inSeconds).clamp(0.0, 1.0);
}

/// Whether usage is running ahead of the period: the used share is above the share of the period that has passed.
/// False when the period's elapsed share is unknown.
bool burningFaster(double percent, double? elapsed) => elapsed != null && percent / 100 > elapsed;

/// Usage bar with a tick showing how far through the usage period we are. The bar is accent-coloured while usage runs
/// ahead of the period (see [burningFaster]); otherwise it is green, or red at 90% and above.
class _PacedBar extends StatelessWidget {
  final double percent;
  final double? elapsed;
  const _PacedBar({required this.percent, this.elapsed});
  @override
  Widget build(BuildContext context) {
    final color = burningFaster(percent, elapsed) ? C.accent : (percent >= 90 ? C.bad : C.ok);
    return LayoutBuilder(
        builder: (context, c) => Stack(clipBehavior: Clip.none, children: [
          ClipRRect(
            borderRadius: BorderRadius.circular(3),
            child: LinearProgressIndicator(
              value: (percent / 100).clamp(0.0, 1.0),
              minHeight: 5,
              backgroundColor: C.panel2,
              color: color,
            ),
          ),
          if (elapsed != null) Positioned(left: (c.maxWidth * elapsed!).clamp(0.0, c.maxWidth > 2 ? c.maxWidth - 1 : 1.0) - 1, top: -2, bottom: -2, child: Container(width: 2, decoration: BoxDecoration(color: C.text, borderRadius: BorderRadius.circular(1)))),
        ]),
      );
  }
}


/// Nodes (and connection state) as chips, just above the Litter box.
class _NodeChips extends ConsumerWidget {
  const _NodeChips();
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final nodes = ref.watch(nodesProvider).value ?? const <MNode>[];
    final ws = ref.watch(wsConnectedProvider).value ?? false;
    void open() {
      ref.read(settingsTabProvider.notifier).set(catTreesTab);
      ref.read(selectionProvider.notifier).go(AppView.settings);
    }

    return Padding(
      padding: const EdgeInsets.only(bottom: 10),
      child: Wrap(spacing: 6, runSpacing: 6, children: [
        for (final n in nodes)
          InkWell(
            borderRadius: BorderRadius.circular(10),
            onTap: open,
            child: Tooltip(message: 'Open Cat Trees settings', child: Pill('${n.name}${n.isSelf ? ' (local)' : ''}${n.online ? (n.caps.dockerMode != 'none' ? ' · docker: ${n.caps.dockerMode}' : '') : ' · offline'}', dot: n.online ? C.ok : C.bad)),
          ),
        if (!ws) const Pill('reconnecting…', dot: C.warn),
      ]),
    );
  }
}
