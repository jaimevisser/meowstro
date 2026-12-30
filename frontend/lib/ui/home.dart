import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/assignment_logic.dart';
import 'package:meowstro/state/feed_alerts.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/task_logic.dart';
import 'package:meowstro/ui/center/project_shell.dart';
import 'package:meowstro/ui/center/agent_shell.dart';
import 'package:meowstro/ui/center/boops/boops_page.dart';
import 'package:meowstro/ui/center/feed/feed_page.dart';
import 'package:meowstro/ui/center/knowledge/knowledge_page.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/split_pane.dart';
import 'package:meowstro/ui/left/left_pane.dart';
import 'package:meowstro/ui/right/diff_pane.dart';
import 'package:meowstro/ui/settings/add_project.dart';
import 'package:meowstro/ui/settings/purrvisor_form.dart';
import 'package:meowstro/ui/settings/spawn_screen.dart';
import 'package:meowstro/ui/settings/settings_screen.dart';
import 'package:meowstro/ui/theme.dart';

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
    ref.read(feedAlertsProvider);
    ref.read(eventStreamProvider).listen(_on);
    ref.read(wsStatusProvider).listen((up) {
      if (up) _refreshAll();
    });
    _lifecycle = AppLifecycleListener(onResume: () {
      ref.invalidate(mcpServersProvider);
      ref.invalidate(gitCredentialsProvider);
    });
  }

  late final AppLifecycleListener _lifecycle;

  @override
  void dispose() {
    _lifecycle.dispose();
    super.dispose();
  }

  void _refreshAll() {
    for (final p in [projectsProvider, agentsProvider, feedProvider, purrsProvider, boopsProvider, usageProvider, balanceExplainProvider, nodesProvider, mcpServersProvider, gitCredentialsProvider, nodeTasksProvider, taskSlotsProvider, taskLimitsProvider]) {
      ref.invalidate(p);
    }
    ref.invalidate(workQueueProvider); // every cached queue: events were missed while the connection was down
    ref.invalidate(tasksProvider); // every cat's task list (a family: all instances)
    ref.invalidate(backlogProvider);
    ref.invalidate(issueSyncProvider);
  }

  void _on(ApiEvent e) {
    if (!mounted) return;
    final t = e.type;
    if (affectsAssignments(e)) {
      // the cat's own assignments and verdict, without depending on assignment.updated
      ref.invalidate(assignmentsProvider(e.agentId));
      ref.invalidate(verificationProvider(e.agentId));
      ref.invalidate(assignmentVerificationProvider);
    }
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
    } else if (t == 'knowledge.updated') {
      // every write (a note, a cat's log_note, a manual saved or deleted); the open lists refetch
      // a memory sync pull (kind 'sync') can change manuals and logs at once
      final kind = e.payload['kind'];
      if (kind == 'manual' || kind == 'sync') {
        ref.invalidate(manualsProvider);
        ref.invalidate(manualProvider);
      }
      if (kind != 'manual') {
        final project = (e.payload['project'] ?? e.projectId).toString();
        ref.read(knowledgeEventsProvider.notifier).logWritten(project);
        ref.invalidate(knowledgeCatsProvider);
      }
    } else if (t == 'assignment.updated') {
      // created, closed or acknowledged: the cat's list and verification both change
      ref.invalidate(assignmentsProvider);
      ref.invalidate(verificationProvider);
      ref.invalidate(assignmentVerificationProvider);
    } else if (t == 'work.updated') {
      // the payload is the whole queue of the Purrvisor: replace the cached one, no refetch
      if (e.agentId.isNotEmpty) ref.read(workQueueProvider(e.agentId).notifier).applyEvent(e.payload);
    } else if (t == 'backlog.updated') {
      // the payload is the whole backlog of the project: replace the cached one, no refetch
      final pid = (e.payload['project_id'] ?? e.projectId).toString();
      if (pid.isNotEmpty) ref.read(backlogProvider(pid).notifier).applyEvent(e.payload);
    } else if (t == 'issue_sync.updated') {
      final pid = (e.payload['project_id'] ?? e.projectId).toString();
      if (pid.isNotEmpty) ref.read(issueSyncProvider(pid).notifier).applyEvent(e.payload);
    } else if (t == 'sync.updated') {
      ref.invalidate(syncStatusProvider);
    } else if (t == 'node.status') {
      ref.invalidate(nodesProvider);
      // agents, accounts and projects carry node names, which may just have changed
      ref.invalidate(agentsProvider);
      ref.invalidate(accountsProvider);
      ref.invalidate(projectsProvider);
    } else if (t == 'mcp_servers.changed') {
      // a registry server was added, edited or deleted (from any client); a delete also updates the cats and projects that had it
      ref.invalidate(mcpServersProvider);
      ref.invalidate(agentsProvider);
      ref.invalidate(projectsProvider);
    } else if (t == 'git_credentials.changed') {
      // added, renamed, re-tokened or deleted; a delete also clears the projects that used it
      ref.invalidate(gitCredentialsProvider);
      ref.invalidate(projectsProvider);
    } else if (t == 'secrets.changed') {
      // a secret was added, renamed, re-valued, exposed or deleted (global or a project's): the payload never carries a value.
      // Invalidating the family refreshes every scope; the lists are small.
      ref.invalidate(secretsProvider);
    } else if (t == 'secrets.accessed') {
      // a cat fetched (or was refused) a secret on demand: {id, project_id, outcome}, never a value
      ref.invalidate(secretAccessProvider);
    } else if (t == 'project.deleted') {
      // removed here or by another client: an open project leaves the view and the lists refetch
      final id = e.payload['id']?.toString() ?? e.projectId;
      if (id.isNotEmpty) forgetProject(ref, id);
    } else if (t == 'usage.updated' || t == 'account.updated') {
      ref.invalidate(usageProvider);
      if (t == 'account.updated') ref.invalidate(accountsProvider);
    } else if (t == 'usage.suggestions') {
      // the set of balancing suggestions changed on the node (its payload is only the count)
      ref.invalidate(balanceExplainProvider);
    } else if (affectsTaskQueue(e)) {
      // a task changed state or position (queued, running, exited, cancelled): the cat's list, its dot and the heavy queue view
      if (e.agentId.isNotEmpty) ref.invalidate(tasksProvider(e.agentId));
      ref.invalidate(agentsProvider); // tasks_running on the cat's dot
      ref.invalidate(nodeTasksProvider);
      ref.invalidate(taskSlotsProvider);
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
              return SplitPane(left: const LeftPane(), center: const CenterPane(), right: rightAgent == null ? null : DiffPane(rightAgent));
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

class CenterPane extends ConsumerWidget {
  const CenterPane({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final sel = ref.watch(selectionProvider);
    return Container(
      color: C.bg,
      child: switch (sel.view) {
        AppView.project || AppView.projectFiles || AppView.projectGit || AppView.projectLogs || AppView.projectBacklog || AppView.projectSettings => ProjectShell(sel.id, sel.view, key: ValueKey('project-${sel.id}')),
        AppView.agent => AgentShell(sel.id, key: ValueKey('chat-${sel.id}')),
        AppView.hairballs => const FeedPage(purrs: false),
        AppView.purrs => const FeedPage(purrs: true),
        AppView.boops => const BoopsPage(),
        AppView.knowledge => const KnowledgePage(),
        AppView.settings => const SettingsScreen(),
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
          const CatAvatar('meowstro', size: 96, bowtie: true, bowColor: '#E5484D'),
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
