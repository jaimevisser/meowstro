import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/purrvisor_form.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/center/agent/cat_stats_tab.dart';
import 'package:meowstro/ui/center/chat/agent_header.dart';
import 'package:meowstro/ui/center/chat/chat_view.dart';
import 'package:meowstro/ui/center/context/context_tab.dart';
import 'package:meowstro/ui/center/tasks/task_view.dart';

/// A cat's screen: the header, then the tabs Chat, Messages (cat-to-cat traffic), Tasks (background tasks), Stats, Context and Settings.
/// The tab is remembered per cat while the app runs; the cat's ⚙ opens Settings.
class AgentShell extends ConsumerWidget {
  final String agentId;
  const AgentShell(this.agentId, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final agent = ref.watch(agentsProvider).value?.where((a) => a.id == agentId).firstOrNull;
    final tab = ref.watch(agentTabProvider)[agentId] ?? AgentTab.chat;
    if (agent == null) return ChatView(agentId);
    final tabs = ref.read(agentTabProvider.notifier);
    return Column(children: [
      AgentHeader(agent),
      Container(
        height: 40,
        padding: const EdgeInsets.symmetric(horizontal: 12),
        decoration: const BoxDecoration(color: C.panel, border: Border(bottom: BorderSide(color: C.line))),
        child: Row(children: [
          ShellTab(icon: Icons.chat_bubble_outline, label: 'Chat', selected: tab == AgentTab.chat, onTap: () => tabs.set(agentId, AgentTab.chat)),
          ShellTab(icon: Icons.forum_outlined, label: 'Messages', selected: tab == AgentTab.messages, onTap: () => tabs.set(agentId, AgentTab.messages)),
          ShellTab(icon: Icons.terminal, label: 'Tasks', badge: agent.tasksRunning, selected: tab == AgentTab.tasks, onTap: () => tabs.set(agentId, AgentTab.tasks)),
          ShellTab(icon: Icons.bar_chart_outlined, label: 'Stats', selected: tab == AgentTab.stats, onTap: () => tabs.set(agentId, AgentTab.stats)),
          ShellTab(icon: Icons.layers_outlined, label: 'Context', selected: tab == AgentTab.context, onTap: () => tabs.set(agentId, AgentTab.context)),
          ShellTab(icon: Icons.settings_outlined, label: 'Settings', selected: tab == AgentTab.settings, onTap: () => tabs.set(agentId, AgentTab.settings)),
        ]),
      ),
      Expanded(
        child: switch (tab) {
          AgentTab.messages => MessagesTab(agent, key: ValueKey('messages-$agentId')),
          AgentTab.tasks => TasksTab(agent, key: ValueKey('tasks-$agentId')),
          AgentTab.stats => CatStatsTab(agent, key: ValueKey('stats-$agentId')),
          AgentTab.context => ContextTab(agent, key: ValueKey('context-$agentId')),
          AgentTab.settings => PurrvisorFormScreen(agentId: agentId, embedded: true, key: ValueKey('settings-$agentId')),
          AgentTab.chat => ChatView(agentId, showHeader: false, key: ValueKey('chat-body-$agentId')),
        },
      ),
    ]);
  }
}

/// The cat's background tasks (task_start): each one expands into its output, with Kill while it runs and input for a running task.
class TasksTab extends ConsumerStatefulWidget {
  final Agent agent;
  const TasksTab(this.agent, {super.key});
  @override
  ConsumerState<TasksTab> createState() => _TasksTabState();
}

class _TasksTabState extends ConsumerState<TasksTab> {
  String? _open;
  @override
  Widget build(BuildContext context) {
    final tasks = ref.watch(tasksProvider(widget.agent.id)).value ?? const <TaskInfo>[];
    if (tasks.isEmpty) {
      return const Center(
        child: Padding(
          padding: EdgeInsets.all(24),
          child: Text('No background tasks. When this cat starts a long command with task_start, it shows here while it runs and keeps its output after it exits.', textAlign: TextAlign.center, style: TextStyle(color: C.dim, height: 1.5)),
        ),
      );
    }
    // newest first: the latest task is on top, so a new one needs no scrolling
    return ListView(padding: const EdgeInsets.all(16), children: [
      Center(
        child: ConstrainedBox(constraints: const BoxConstraints(maxWidth: 760), child: Column(children: [for (final t in tasks.reversed) _taskCard(t)])),
      ),
    ]);
  }

  Widget _taskCard(TaskInfo t) {
    final open = _open == t.id;
    final (icon, color) = t.running ? (Icons.circle, C.blue) : t.exitCode == 0 ? (Icons.check, C.ok) : (Icons.close, C.bad);
    return Container(
      key: ValueKey('task-${t.id}'),
      margin: const EdgeInsets.symmetric(vertical: 6),
      decoration: BoxDecoration(color: C.panel, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        InkWell(
          borderRadius: BorderRadius.circular(10),
          onTap: () => setState(() => _open = open ? null : t.id),
          child: Padding(
            padding: const EdgeInsets.all(12),
            child: Row(children: [
              Icon(icon, size: 10, color: color),
              const SizedBox(width: 10),
              Expanded(
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(t.name.isEmpty ? t.command : t.name, style: const TextStyle(fontWeight: FontWeight.w600)),
                  if (t.name.isNotEmpty) Text(t.command, maxLines: 1, overflow: TextOverflow.ellipsis, style: mono.copyWith(fontSize: 11, color: C.dim)),
                ]),
              ),
              Text(t.running ? 'running' : 'exited ${t.exitCode ?? ''}', style: const TextStyle(color: C.dim, fontSize: 12)),
              if (t.running)
                Padding(
                  padding: const EdgeInsets.only(left: 8),
                  child: OutlinedButton(onPressed: () => guarded(context, () => ref.read(apiProvider).taskStop(t.id), ok: 'Stop requested'), child: const Text('Kill')),
                ),
              Icon(open ? Icons.expand_less : Icons.expand_more, size: 18, color: C.dim),
            ]),
          ),
        ),
        if (open) SizedBox(height: 360, child: TaskOutputView(t.id, allowInput: t.running)),
      ]),
    );
  }
}

const catMessageKinds = ['prompt', 'answer', 'question', 'report', 'review', 'note'];

/// Read-only list of every cat-to-cat message to and from [agent], oldest at the top, grouped by day. The user answers in Chat.
class MessagesTab extends ConsumerStatefulWidget {
  final Agent agent;
  const MessagesTab(this.agent, {super.key});
  @override
  ConsumerState<MessagesTab> createState() => _MessagesTabState();
}

class _MessagesTabState extends ConsumerState<MessagesTab> {
  final _scroll = ScrollController();
  String _with = '', _kind = '';
  bool _loadingOlder = false;

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  void _toBottom([int frames = 3]) => WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted || !_scroll.hasClients) return;
        _scroll.jumpTo(_scroll.position.maxScrollExtent);
        if (frames > 1) _toBottom(frames - 1);
      });

  Future<void> _older(CatMsgQuery q) async {
    setState(() => _loadingOlder = true);
    final pos = _scroll.hasClients ? _scroll.position : null;
    final before = pos == null ? 0.0 : pos.maxScrollExtent - pos.pixels;
    try {
      await ref.read(catMessagesProvider(q).notifier).loadOlder();
    } catch (_) {}
    if (!mounted) return;
    setState(() => _loadingOlder = false);
    // keep what the user was looking at in place
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && _scroll.hasClients) _scroll.jumpTo((_scroll.position.maxScrollExtent - before).clamp(0.0, _scroll.position.maxScrollExtent));
    });
  }

  @override
  Widget build(BuildContext context) {
    final id = widget.agent.id;
    final q = CatMsgQuery(id, counterpart: _with, kind: _kind);
    final all = ref.watch(catMessagesProvider(CatMsgQuery(id))).value?.items ?? const <CatMessage>[];
    final res = ref.watch(catMessagesProvider(q));
    ref.listen(catMessagesProvider(q), (prev, next) {
      final a = prev?.value?.items, b = next.value?.items;
      if (a == null || (b != null && b.isNotEmpty && (a.isEmpty || a.first.id != b.first.id))) _toBottom();
    });
    // counterparts that appear in this cat's traffic
    final cats = <String, CatRef>{for (final m in all) for (final c in m.others(id)) c.id: c};
    if (_with.isNotEmpty && !cats.containsKey(_with)) cats[_with] = CatRef(id: _with, name: 'this cat');
    return Column(children: [
      Container(
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 6),
        decoration: const BoxDecoration(border: Border(bottom: BorderSide(color: C.line))),
        child: Row(children: [
          const Text('Cat', style: TextStyle(color: C.dim, fontSize: 12)),
          const SizedBox(width: 6),
          DropdownButton<String>(
            key: const ValueKey('filter-cat'),
            value: _with,
            isDense: true,
            underline: const SizedBox.shrink(),
            items: [
              const DropdownMenuItem(value: '', child: Text('All cats', style: TextStyle(fontSize: 12.5))),
              for (final c in cats.values) DropdownMenuItem(value: c.id, child: Text(c.name, style: const TextStyle(fontSize: 12.5))),
            ],
            onChanged: (v) => setState(() => _with = v ?? ''),
          ),
          const SizedBox(width: 18),
          const Text('Kind', style: TextStyle(color: C.dim, fontSize: 12)),
          const SizedBox(width: 6),
          DropdownButton<String>(
            key: const ValueKey('filter-kind'),
            value: _kind,
            isDense: true,
            underline: const SizedBox.shrink(),
            items: [
              const DropdownMenuItem(value: '', child: Text('All kinds', style: TextStyle(fontSize: 12.5))),
              for (final k in catMessageKinds) DropdownMenuItem(value: k, child: Text(k, style: const TextStyle(fontSize: 12.5))),
            ],
            onChanged: (v) => setState(() => _kind = v ?? ''),
          ),
        ]),
      ),
      Expanded(
        child: res.when(
          loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
          error: (e, _) => Center(child: Text('$e', style: const TextStyle(color: C.bad))),
          data: (st) {
            if (st.items.isEmpty) {
              return Center(
                  child: Padding(
                padding: const EdgeInsets.all(24),
                child: Text(_with.isNotEmpty || _kind.isNotEmpty ? 'No messages match these filters.' : 'No messages between ${widget.agent.name} and other cats yet.', textAlign: TextAlign.center, style: const TextStyle(color: C.dim)),
              ));
            }
            final asc = st.items.reversed.toList();
            final children = <Widget>[
              if (st.hasMore)
                Center(child: TextButton(key: const ValueKey('load-older'), onPressed: _loadingOlder ? null : () => _older(q), child: Text(_loadingOlder ? 'Loading…' : 'Load older messages'))),
            ];
            String? day;
            for (final m in asc) {
              final d = dayLabel(m.createdAt);
              if (d != day) {
                day = d;
                children.add(_DayHeader(d));
              }
              children.add(_Row(m, id));
            }
            return ListView(controller: _scroll, padding: const EdgeInsets.all(16), children: children);
          },
        ),
      ),
    ]);
  }
}

String dayLabel(int ms, [DateTime? now]) {
  final d = DateTime.fromMillisecondsSinceEpoch(ms), n = now ?? DateTime.now();
  final days = DateTime(n.year, n.month, n.day).difference(DateTime(d.year, d.month, d.day)).inDays;
  if (days == 0) return 'Today';
  if (days == 1) return 'Yesterday';
  return '${d.year}-${d.month.toString().padLeft(2, '0')}-${d.day.toString().padLeft(2, '0')}';
}

String _hm(int ms) {
  final d = DateTime.fromMillisecondsSinceEpoch(ms);
  return '${d.hour.toString().padLeft(2, '0')}:${d.minute.toString().padLeft(2, '0')}';
}

class _DayHeader extends StatelessWidget {
  final String label;
  const _DayHeader(this.label);
  @override
  Widget build(BuildContext context) => Padding(
      key: ValueKey('day-$label'),
      padding: const EdgeInsets.symmetric(vertical: 10),
      child: Row(children: [
        const Expanded(child: Divider(color: C.line)),
        Padding(padding: const EdgeInsets.symmetric(horizontal: 10), child: Text(label, style: const TextStyle(color: C.dim, fontSize: 11.5))),
        const Expanded(child: Divider(color: C.line)),
      ]));
}

class _Row extends ConsumerWidget {
  final CatMessage m;
  final String agentId;
  const _Row(this.m, this.agentId);
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (m.isCopyFor(agentId)) return _CopyRow(m);
    final other = m.counterpart(agentId), out = m.outgoing(agentId);
    return Container(
      key: ValueKey('cat-msg-${m.id}'),
      margin: const EdgeInsets.only(bottom: 8),
      padding: const EdgeInsets.fromLTRB(10, 8, 10, 8),
      decoration: BoxDecoration(color: out ? C.panel2 : C.accent.withValues(alpha: .06), border: Border.all(color: out ? C.line : C.accent.withValues(alpha: .35)), borderRadius: BorderRadius.circular(10)),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        CatAvatar(other.avatarSeed, size: 28, bowtie: other.isPurrvisor),
        const SizedBox(width: 10),
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Row(children: [
              Icon(out ? Icons.north_east : Icons.south_west, size: 13, color: out ? C.dim : C.accent),
              const SizedBox(width: 4),
              Text(out ? 'to' : 'from', key: ValueKey('dir-${m.id}'), style: const TextStyle(color: C.dim, fontSize: 12)),
              const SizedBox(width: 4),
              InkWell(
                key: ValueKey('counterpart-${m.id}'),
                onTap: other.id.isEmpty ? null : () => ref.read(selectionProvider.notifier).go(AppView.agent, id: other.id),
                child: Text(other.name.isEmpty ? 'a cat' : other.name, style: const TextStyle(fontSize: 13, fontWeight: FontWeight.w600)),
              ),
              const SizedBox(width: 8),
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 1),
                decoration: BoxDecoration(color: C.bg, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(8)),
                child: Text(m.kind, style: const TextStyle(color: C.dim, fontSize: 11)),
              ),
              const Spacer(),
              Text(_hm(m.createdAt), style: const TextStyle(color: C.dim, fontSize: 11)),
            ]),
            const SizedBox(height: 4),
            MarkdownText(m.text, fontSize: 13.5),
            if (m.chatMessageId.isNotEmpty)
              Align(
                alignment: Alignment.centerRight,
                child: TextButton.icon(
                  key: ValueKey('open-chat-${m.id}'),
                  style: TextButton.styleFrom(visualDensity: VisualDensity.compact, padding: const EdgeInsets.symmetric(horizontal: 6)),
                  onPressed: () => ref.read(agentTabProvider.notifier).set(agentId, AgentTab.chat),
                  icon: const Icon(Icons.chat_bubble_outline, size: 13),
                  label: const Text('Open in chat', style: TextStyle(fontSize: 12)),
                ),
              ),
          ]),
        ),
      ]),
    );
  }
}

/// A supervisor's copy of a message between two other cats: "A → B (copy)", quieter than a direct row, nothing to open in chat.
class _CopyRow extends ConsumerWidget {
  final CatMessage m;
  const _CopyRow(this.m);
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    Widget cat(String key, CatRef c) => InkWell(
          key: ValueKey('$key-${m.id}'),
          onTap: c.id.isEmpty ? null : () => ref.read(selectionProvider.notifier).go(AppView.agent, id: c.id),
          child: Row(mainAxisSize: MainAxisSize.min, children: [
            CatAvatar(c.avatarSeed, size: 20, bowtie: c.isPurrvisor),
            const SizedBox(width: 5),
            Text(c.name.isEmpty ? 'a cat' : c.name, style: const TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: C.dim)),
          ]),
        );
    return Container(
      key: ValueKey('cat-msg-${m.id}'),
      margin: const EdgeInsets.only(bottom: 8),
      padding: const EdgeInsets.fromLTRB(10, 6, 10, 6),
      decoration: BoxDecoration(border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Row(children: [
          cat('copy-from', m.from),
          const Padding(padding: EdgeInsets.symmetric(horizontal: 6), child: Icon(Icons.arrow_forward, size: 13, color: C.dim)),
          cat('copy-to', m.to),
          const SizedBox(width: 8),
          Container(
            key: ValueKey('copy-chip-${m.id}'),
            padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 1),
            decoration: BoxDecoration(border: Border.all(color: C.line), borderRadius: BorderRadius.circular(8)),
            child: const Text('copy', style: TextStyle(color: C.dim, fontSize: 11, fontStyle: FontStyle.italic)),
          ),
          const SizedBox(width: 6),
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 1),
            decoration: BoxDecoration(color: C.bg, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(8)),
            child: Text(m.kind, style: const TextStyle(color: C.dim, fontSize: 11)),
          ),
          const Spacer(),
          Text(_hm(m.createdAt), style: const TextStyle(color: C.dim, fontSize: 11)),
        ]),
        const SizedBox(height: 4),
        Opacity(opacity: .75, child: MarkdownText(m.text, fontSize: 13)),
      ]),
    );
  }
}
