import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/models.dart';
import '../state/connection.dart';
import '../state/providers.dart';
import 'center/canvas_view.dart';
import 'center/chat_view.dart';
import 'center/boops_page.dart';
import 'center/feed_page.dart';
import 'common/cat_painter.dart';
import 'common/split_pane.dart';
import 'common/widgets.dart';
import 'left/left_pane.dart';
import 'right/diff_pane.dart';
import 'settings/forms.dart';
import 'settings/settings_screen.dart';
import 'theme.dart';

/// Invalidates cached data when WS events arrive.
class LiveSync extends ConsumerStatefulWidget {
  final Widget child;
  const LiveSync({super.key, required this.child});
  @override
  ConsumerState<LiveSync> createState() => _LiveSyncState();
}

class _LiveSyncState extends ConsumerState<LiveSync> {
  @override
  void initState() {
    super.initState();
    ref.read(eventBusProvider).stream.listen(_on);
    ref.read(eventBusProvider).statusStream.listen((up) {
      if (up) _refreshAll();
    });
  }

  void _refreshAll() {
    for (final p in [projectsProvider, agentsProvider, feedProvider, purrsProvider, boopsProvider, usageProvider, nodesProvider]) {
      ref.invalidate(p);
    }
  }

  void _on(ApiEvent e) {
    if (!mounted) return;
    final t = e.type;
    if (t.startsWith('agent.')) {
      ref.invalidate(agentsProvider);
      ref.invalidate(projectsProvider);
      if (e.agentId.isNotEmpty) {
        ref.invalidate(changesProvider(e.agentId));
        ref.invalidate(diffProvider);
      }
    } else if (t.startsWith('feed.')) {
      ref.invalidate(feedProvider);
      ref.invalidate(purrsProvider);
    } else if (t.startsWith('boop.')) {
      ref.invalidate(boopsProvider);
    } else if (t == 'node.status') {
      ref.invalidate(nodesProvider);
    } else if (t == 'usage.updated' || t == 'account.updated') {
      ref.invalidate(usageProvider);
      if (t == 'account.updated') ref.invalidate(accountsProvider);
    } else if (t.startsWith('task.') && e.agentId.isNotEmpty) {
      ref.invalidate(tasksProvider(e.agentId));
    } else if (t == 'message.created' && e.agentId.isNotEmpty) {
      ref.invalidate(agentsProvider); // status/changes may have moved
    }
  }

  @override
  Widget build(BuildContext context) => widget.child;
}

class Home extends ConsumerWidget {
  const Home({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final rightAgent = ref.watch(rightPaneAgentProvider);
    return LiveSync(
      child: CallbackShortcuts(
        bindings: {
          const SingleActivator(LogicalKeyboardKey.keyK, meta: true): () => ref.read(searchFocusProvider).requestFocus(),
          const SingleActivator(LogicalKeyboardKey.keyK, control: true): () => ref.read(searchFocusProvider).requestFocus(),
        },
        child: Focus(
          autofocus: true,
          child: Scaffold(
            body: LayoutBuilder(builder: (context, c) {
              if (c.maxWidth < 820) return _Narrow(rightAgent: rightAgent);
              return Column(children: [
                const _TitleBar(),
                Expanded(child: SplitPane(left: const LeftPane(), center: const CenterPane(), right: rightAgent == null ? null : DiffPane(rightAgent))),
              ]);
            }),
          ),
        ),
      ),
    );
  }
}

/// Phone/narrow layout: drawer for the left pane, diff pushed as a route.
class _Narrow extends ConsumerWidget {
  final String? rightAgent;
  const _Narrow({required this.rightAgent});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    ref.listen(selectionProvider, (_, _) => Navigator.maybeOf(context)?.popUntil((r) => r.isFirst));
    return Scaffold(
      drawer: Drawer(child: SafeArea(child: Consumer(builder: (context, ref, _) {
        ref.listen(selectionProvider, (_, _) => Scaffold.maybeOf(context)?.closeDrawer());
        return const LeftPane();
      }))),
      appBar: AppBar(
        backgroundColor: C.panel,
        title: const Text('🐾 Meowstro', style: TextStyle(fontSize: 16)),
        actions: [
          if (rightAgent != null)
            IconButton(icon: const Icon(Icons.difference_outlined), onPressed: () => Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => Scaffold(appBar: AppBar(title: const Text('Changes')), body: DiffPane(rightAgent!))))),
        ],
      ),
      body: const SafeArea(child: CenterPane()),
    );
  }
}

class _TitleBar extends ConsumerWidget {
  const _TitleBar();
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final nodes = ref.watch(nodesProvider).value ?? const <MNode>[];
    final ws = ref.watch(wsConnectedProvider).value ?? false;
    return Container(
      height: 38,
      padding: const EdgeInsets.symmetric(horizontal: 12),
      decoration: const BoxDecoration(color: C.panel, border: Border(bottom: BorderSide(color: C.line))),
      child: Row(children: [
        const Text('🐾 Meowstro', style: TextStyle(fontWeight: FontWeight.w600)),
        const Spacer(),
        Flexible(
          child: Wrap(spacing: 6, children: [
            for (final n in nodes) Pill('${n.name}${n.isSelf ? ' (local)' : ''}${n.online ? (n.caps.dockerMode != 'none' ? ' · docker: ${n.caps.dockerMode}' : '') : ' · offline'}', dot: n.online ? C.ok : C.bad),
            if (!ws) const Pill('reconnecting…', dot: C.warn),
          ]),
        ),
      ]),
    );
  }
}

class CenterPane extends ConsumerWidget {
  const CenterPane({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final sel = ref.watch(selectionProvider);
    return Container(
      color: C.bg,
      child: switch (sel.view) {
        AppView.project => CanvasView(sel.id, key: ValueKey('canvas-${sel.id}')),
        AppView.agent => ChatView(sel.id, key: ValueKey('chat-${sel.id}')),
        AppView.hairballs => const FeedPage(purrs: false),
        AppView.purrs => const FeedPage(purrs: true),
        AppView.boops => const BoopsPage(),
        AppView.settings => const SettingsScreen(),
        AppView.projectSettings => ProjectSettingsScreen(sel.id, key: ValueKey('ps-${sel.id}')),
        AppView.purrvisorSettings => PurrvisorFormScreen(agentId: sel.id, key: ValueKey('pv-${sel.id}')),
        AppView.newPurrvisor => const PurrvisorFormScreen(key: ValueKey('pv-new')),
        AppView.addProject => const AddProjectScreen(),
        AppView.spawn => const SpawnScreen(),
        AppView.empty => const _EmptyState(),
      },
    );
  }
}

class _EmptyState extends ConsumerWidget {
  const _EmptyState();
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final accts = ref.watch(accountsProvider).value;
    final projects = ref.watch(projectsProvider).value;
    final agents = ref.watch(agentsProvider).value;
    final nav = ref.read(selectionProvider.notifier);
    Widget step(bool done, String t, VoidCallback onTap) => ListTile(
        dense: true,
        leading: Icon(done ? Icons.check_circle : Icons.radio_button_unchecked, color: done ? C.ok : C.dim),
        title: Text(t),
        onTap: onTap);
    return Center(
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 380),
        child: Column(mainAxisSize: MainAxisSize.min, children: [
          const CatAvatar('meowstro', size: 96),
          const SizedBox(height: 12),
          const Text('Welcome to Meowstro', style: TextStyle(fontSize: 18, fontWeight: FontWeight.w600)),
          const SizedBox(height: 12),
          step(accts?.isNotEmpty ?? false, '1. Add a provider account', () => nav.go(AppView.settings)),
          step(projects?.isNotEmpty ?? false, '2. Add a project', () => nav.go(AppView.addProject)),
          step(agents?.any((a) => a.isPurrvisor) ?? false, '3. Create your first Purrvisor', () => nav.go(AppView.newPurrvisor)),
        ]),
      ),
    );
  }
}
