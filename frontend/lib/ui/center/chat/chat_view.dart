import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/ui/common/agent_cat.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/center/chat/account_switch.dart';
import 'package:meowstro/ui/center/agent/agent_toys.dart';
import 'package:meowstro/ui/center/chat/composer.dart';
import 'package:meowstro/ui/center/chat/working_indicator.dart';
import 'package:meowstro/ui/right/diff_pane.dart' show nothingToReview, nothingToReviewText;
import 'package:meowstro/ui/center/feed/feed_menu.dart';

class ChatView extends ConsumerStatefulWidget {
  final String agentId;
  /// The agent screen draws the header itself, above its tabs.
  final bool showHeader;
  const ChatView(this.agentId, {super.key, this.showHeader = true});
  @override
  ConsumerState<ChatView> createState() => _ChatViewState();
}

class _ChatViewState extends ConsumerState<ChatView> {
  // The list is reversed: offset 0 is the newest message and older pages are added at the far end, so the
  // messages on screen keep their place without any measuring.
  final _scroll = ScrollController();
  final List<String> localNotes = [];

  @override
  void initState() {
    super.initState();
    _scroll.addListener(_onScroll);
  }

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  /// Near the oldest loaded message: ask for the page before it (when the server says there is one).
  void _onScroll() {
    final p = _scroll.hasClients ? _scroll.position : null;
    if (p == null || p.maxScrollExtent - p.pixels > 300) return;
    final st = ref.read(messagesProvider(widget.agentId)).value;
    if (st == null || !st.hasMoreBefore || st.loadingEarlier) return;
    ref.read(messagesProvider(widget.agentId).notifier).loadEarlier();
  }

  /// Back to the newest message.
  void _toNewest() {
    if (_scroll.hasClients) _scroll.jumpTo(0);
  }

  @override
  Widget build(BuildContext context) {
    final id = widget.agentId;
    final agent = ref.watch(agentsProvider).value?.where((a) => a.id == id).firstOrNull;
    final msgs = ref.watch(messagesProvider(id));
    ref.listen(messagesProvider(id), (prev, next) {
      final p = prev?.value, n = next.value;
      if (p != null && n != null) {
        // older messages added at the far end (same newest message): nothing on screen moves
        final prepended = n.messages.length > p.messages.length && p.messages.isNotEmpty && n.messages.last.id == p.messages.last.id && n.streaming == p.streaming;
        if (prepended) return;
        // only the "loading earlier" flag changed
        if (p.loadingEarlier != n.loadingEarlier && n.messages.length == p.messages.length) return;
      }
      _toNewest();
    });
    final feed = (ref.watch(feedProvider).value ?? const <FeedItem>[]).where((f) => f.agentId == id).toList();
    final sel = ref.watch(selectionProvider);
    final hideCatMessages = ref.watch(hideCatMessagesProvider);

    if (agent == null) return const Center(child: Text('Agent not found', style: TextStyle(color: C.dim)));
    return Column(children: [
      if (widget.showHeader) AgentHeader(agent),
      Expanded(
        child: msgs.when(
          loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
          error: (e, _) => Center(child: Text('$e', style: const TextStyle(color: C.bad))),
          data: (st) {
            // in source order, oldest first; the reversed list draws it bottom-up
            final items = <Widget>[
              ..._bubbles([for (final m in st.messages) if (!hiddenInChat(m, id, hideCatMessages: hideCatMessages)) m], agent),
              if (st.streaming.isNotEmpty)
                MessageBubble(Message(id: 'stream', role: 'assistant', content: [ContentPart(type: 'text', text: st.streaming)]), agent, streaming: true),
              for (final n in localNotes) Padding(padding: const EdgeInsets.symmetric(vertical: 6), child: Text(n, style: const TextStyle(color: C.dim, fontSize: 12))),
              for (final f in feed.where((f) => f.state == 'open')) FeedCard(f, highlighted: sel.feedId == f.id),
            ];
            return Stack(fit: StackFit.expand, children: [
              ListView(
                controller: _scroll,
                reverse: true,
                padding: const EdgeInsets.all(16),
                children: items.reversed.toList(),
              ),
              // an overlay, not a list row: showing it must not move the messages
              if (st.loadingEarlier) const Positioned(top: 8, left: 0, right: 0, child: _LoadingEarlier()),
            ]);
          },
        ),
      ),
      if (agent.status == 'working') WorkingIndicator(key: ValueKey('working-${agent.id}')),
      Composer(agent: agent, onLocalNote: (t) => setState(() => localNotes.add(t))),
    ]);
  }
}

class AgentHeader extends ConsumerWidget {
  final Agent a;
  const AgentHeader(this.a, {super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final all = ref.watch(agentsProvider).value ?? const <Agent>[];
    final parent = parentLabel(a, all);
    final parentAgent = a.parentId.isEmpty ? null : all.where((p) => p.id == a.parentId).firstOrNull;
    final projectName = (ref.watch(projectsProvider).value ?? const <Project>[]).where((p) => p.id == a.projectId).firstOrNull?.name ?? '';
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
      decoration: const BoxDecoration(color: C.panel, border: Border(bottom: BorderSide(color: C.line))),
      child: Row(children: [
        CatAvatar(a.avatarSeed, size: 32, bowtie: a.isPurrvisor),
        const SizedBox(width: 10),
        Text(a.name, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 14)),
        const SizedBox(width: 8),
        StatusDot(a.status, tasksRunning: a.tasksRunning, contextTokens: a.contextTokens, contextWindow: a.contextWindow),
        const SizedBox(width: 4),
        // Status text is laid out first at its natural width (capped); chips get the rest.
        ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 320),
          child: Text(a.statusText.isEmpty ? a.status : a.statusText, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim, fontSize: 11.5)),
        ),
        const SizedBox(width: 12),
        Expanded(
          child: Wrap(spacing: 6, runSpacing: 4, alignment: WrapAlignment.end, crossAxisAlignment: WrapCrossAlignment.center, children: [
            if (a.accountLabel.isNotEmpty || a.accountId.isNotEmpty) AccountSwitcher(a),
            if (a.nodeName.isNotEmpty) Pill(a.nodeName, icon: Icons.dns_outlined),
            _SettingChips(a),
            ToysChip(a),
            if (a.isScratch) _ProjectSwitcher(a),
            if (!a.isScratch && !a.isPurrvisor && projectName.isNotEmpty) Pill(projectName, icon: Icons.folder_outlined),
            if (parent.isNotEmpty)
              Tooltip(
                message: 'Spawned by $parent. Open it.',
                child: InkWell(
                  key: const ValueKey('parent-link'),
                  borderRadius: BorderRadius.circular(10),
                  onTap: a.parentId.isEmpty && parentAgent == null ? null : () => ref.read(selectionProvider.notifier).go(AppView.agent, id: parentAgent?.id ?? a.parentId),
                  child: Pill('↳ $parent'),
                ),
              ),
            // the branch and worktree stay reachable here for debugging
            if (a.branch.isNotEmpty) Tooltip(message: a.worktreePath.isEmpty ? a.branch : 'worktree ${a.worktreePath}', child: Pill(a.branch, icon: Icons.call_split)),
            if (a.status == 'working') TinyIcon(Icons.stop_circle_outlined, 'Interrupt', () => guarded(context, () => ref.read(apiProvider).cancel(a.id))),
            if (a.changes.files > 0)
              TextButton(
                  onPressed: () => ref.read(selectionProvider.notifier).go(AppView.agent, id: a.id, forceDiff: true),
                  child: Text('${a.changes.files} files +${a.changes.added} -${a.changes.removed}', style: const TextStyle(fontSize: 11.5))),
          ]),
        ),
      ]),
    );
  }
}

/// The command of a built-in shell call (Claude's Bash), if this message is one.
String? _shellCommand(Message m) {
  if (m.content.length != 1) return null;
  final c = m.content.first;
  if (c.type != 'tool_use' || (c.name != 'Bash' && c.name != 'bash')) return null;
  final cmd = c.input['command'];
  return cmd is String && cmd.isNotEmpty ? cmd : null;
}

bool _resultOnly(Message m) => m.content.isNotEmpty && m.content.every((c) => c.type == 'tool_result');

/// Message widgets; a built-in shell call and its result are shown together as a terminal block.
List<Widget> _bubbles(List<Message> msgs, Agent agent) {
  final out = <Widget>[];
  for (var i = 0; i < msgs.length; i++) {
    final cmd = _shellCommand(msgs[i]);
    if (cmd != null) {
      String? res;
      if (i + 1 < msgs.length && _resultOnly(msgs[i + 1])) res = msgs[++i].plainText;
      out.add(ShellBlock(cmd, res));
    } else {
      out.add(MessageBubble(msgs[i], agent));
    }
  }
  return out;
}

class _LoadingEarlier extends StatelessWidget {
  const _LoadingEarlier();
  @override
  Widget build(BuildContext context) => Center(
        child: Container(
          key: const ValueKey('loading-earlier'),
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
          decoration: BoxDecoration(color: C.panel, borderRadius: BorderRadius.circular(12), border: Border.all(color: C.line)),
          child: const Text('Loading earlier messages', style: TextStyle(color: C.dim, fontSize: 12)),
        ),
      );
}

/// What the agent ran in its built-in shell, rendered like a terminal: `$ command` and its output.
class ShellBlock extends StatefulWidget {
  final String command;
  final String? output; // null while the command is still running
  const ShellBlock(this.command, this.output, {super.key});
  @override
  State<ShellBlock> createState() => _ShellBlockState();
}

class _ShellBlockState extends State<ShellBlock> {
  bool open = false;
  @override
  Widget build(BuildContext context) {
    final out = (widget.output ?? '').trimRight();
    final lines = out.isEmpty ? const <String>[] : out.split('\n');
    final long = lines.length > 8;
    final shown = open || !long ? lines : lines.take(8).toList();
    return Padding(
      padding: const EdgeInsets.only(left: 36, bottom: 6, top: 2),
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.all(8),
        decoration: BoxDecoration(color: C.code, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(6)),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          SelectableText.rich(TextSpan(children: [const TextSpan(text: r'$ ', style: TextStyle(color: C.accent)), TextSpan(text: widget.command, style: const TextStyle(color: C.text))]), style: mono.copyWith(fontSize: 12)),
          if (widget.output == null) Text('running…', style: mono.copyWith(fontSize: 11.5, color: C.dim)),
          if (shown.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 4), child: SelectableText(shown.join('\n'), style: mono.copyWith(fontSize: 11.5, color: const Color(0xFFB7F0C8)))),
          if (long) InkWell(onTap: () => setState(() => open = !open), child: Padding(padding: const EdgeInsets.only(top: 4), child: Text(open ? 'show less' : '… ${lines.length - 8} more lines', style: const TextStyle(color: C.dim, fontSize: 11)))),
        ]),
      ),
    );
  }
}

class MessageBubble extends ConsumerWidget {
  final Message m;
  final Agent agent;
  final bool streaming;
  const MessageBubble(this.m, this.agent, {super.key, this.streaming = false});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (m.role == 'usage') return m.usage == null ? const SizedBox.shrink() : UsageLine(m.usage!);
    final from = m.from;
    if (from != null) {
      final text = stripMessageId(m.content.where((c) => c.type == 'text').map((c) => c.text).join('\n'));
      if (text.isEmpty) return const SizedBox.shrink();
      return CatBubble(from, text);
    }
    if (m.role == 'system') {
      if (m.plainText.isEmpty) return const SizedBox.shrink();
      return Padding(padding: const EdgeInsets.only(left: 36, bottom: 4), child: SystemEventBlock(m.plainText));
    }
    final isUser = m.role == 'user';
    final parts = <Widget>[];
    for (final c in m.content) {
      switch (c.type) {
        case 'text':
          if (c.text.isNotEmpty) parts.add(isUser ? SelectableText(c.text, style: const TextStyle(height: 1.45)) : MarkdownText(c.text));
        case 'tool_use':
          parts.add(ToolChip(c));
        case 'tool_result':
          parts.add(ToolChip(ContentPart(type: 'tool_result', name: 'result', text: c.text), result: true));
        case 'image':
          // the user's own images are thumbnails (tap to enlarge)
          parts.add(AttachmentImage(c.attachmentId, width: isUser ? 200 : 320));
      }
    }
    if (parts.isEmpty) return const SizedBox.shrink();
    final body = Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      for (var i = 0; i < parts.length; i++) Padding(padding: EdgeInsets.only(top: i == 0 ? 0 : 6), child: parts[i]),
    ]);
    final onlyTools = m.content.isNotEmpty && m.content.every((c) => c.type == 'tool_use' || c.type == 'tool_result');
    if (onlyTools) return Padding(padding: const EdgeInsets.only(left: 36, bottom: 4), child: body);
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 6),
      child: Row(mainAxisAlignment: isUser ? MainAxisAlignment.end : MainAxisAlignment.start, crossAxisAlignment: CrossAxisAlignment.start, children: [
        if (!isUser) Padding(padding: const EdgeInsets.only(right: 8), child: CatAvatar(agent.avatarSeed, size: 28, bowtie: agent.isPurrvisor)),
        Flexible(
          child: Container(
            constraints: const BoxConstraints(maxWidth: 680),
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
            decoration: BoxDecoration(
              color: isUser ? const Color(0xFF2B2A24) : C.panel2,
              border: Border.all(color: streaming ? C.accent.withValues(alpha: .5) : C.line),
              borderRadius: BorderRadius.circular(12),
            ),
            child: body,
          ),
        ),
      ]),
    );
  }
}

class ToolChip extends StatefulWidget {
  final ContentPart part;
  final bool result;
  const ToolChip(this.part, {super.key, this.result = false});
  @override
  State<ToolChip> createState() => _ToolChipState();
}

class _ToolChipState extends State<ToolChip> {
  bool open = false;
  @override
  Widget build(BuildContext context) {
    final p = widget.part;
    final spawn = p.name.contains('spawn');
    final summary = widget.result ? p.text.split('\n').first : jsonEncode(p.input);
    final full = widget.result ? p.text : const JsonEncoder.withIndent('  ').convert(p.input);
    return InkWell(
      onTap: () => setState(() => open = !open),
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        decoration: BoxDecoration(color: C.code, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(6)),
        child: Text(
          widget.result ? '↳ ${open ? full : summary}' : '⚙ ${p.name}  ${open ? '\n$full' : summary}',
          maxLines: open ? null : 1,
          overflow: open ? null : TextOverflow.ellipsis,
          style: mono.copyWith(fontSize: 11.5, color: spawn ? C.accent : C.dim),
        ),
      ),
    );
  }
}

/// The header line of a system note: "Boop · name" for a boop, "Task tests · exited 1 · 4m12s" for a task's exit, otherwise its first line.
String systemEventHeader(String text) {
  final first = text.split('\n').first.trim();
  final boop = RegExp(r'^Boop! "([^"]*)"').firstMatch(first);
  if (boop != null) return 'Boop · ${boop.group(1)}';
  final task = RegExp(r'^Background task "([^"]*)" \([^)]*\) finished with exit code (-?\d+)(?: after ([^.]+))?').firstMatch(first);
  if (task != null) {
    final took = task.group(3);
    return 'Task ${task.group(1)} · exited ${task.group(2)}${took == null ? '' : ' · $took'}';
  }
  return first;
}

/// The rest of a system note, below its header line (the output of a task, the prompt of a boop).
String systemEventBody(String text) {
  final i = text.indexOf('\n');
  return i < 0 ? '' : text.substring(i + 1).trim();
}

/// A system note in the transcript (a boop, a task's exit, a notice), laid out like a tool call: one header line, and the rest in the fixed font when opened.
class SystemEventBlock extends StatefulWidget {
  final String text;
  const SystemEventBlock(this.text, {super.key});
  @override
  State<SystemEventBlock> createState() => _SystemEventBlockState();
}

class _SystemEventBlockState extends State<SystemEventBlock> {
  bool open = false;
  @override
  Widget build(BuildContext context) {
    final body = systemEventBody(widget.text);
    return InkWell(
      onTap: body.isEmpty ? null : () => setState(() => open = !open),
      child: Container(
        key: const ValueKey('system-event'),
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        decoration: BoxDecoration(color: C.code, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(6)),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(systemEventHeader(widget.text), maxLines: 1, overflow: TextOverflow.ellipsis, style: mono.copyWith(fontSize: 11.5, color: C.dim)),
          if (open) Padding(padding: const EdgeInsets.only(top: 4), child: SelectableText(body, style: mono.copyWith(fontSize: 11.5, color: C.dim))),
        ]),
      ),
    );
  }
}

/// What a finished cat turn used: tokens, as for every provider. Credits (Copilot) are the label only when the turn has no tokens, and a hint in the tooltip otherwise. A turn with neither shows nothing.
class UsageLine extends StatelessWidget {
  final TurnUsage usage;
  const UsageLine(this.usage, {super.key});
  @override
  Widget build(BuildContext context) {
    final u = usage;
    final credits = u.credits;
    if (!u.hasTokens && credits == null) return const SizedBox.shrink();
    final label = u.hasTokens ? '${formatTokens(u.billed)} tk' : '${formatCredits(credits!)} credits';
    final breakdown = 'in ${formatTokens(u.input)} · out ${formatTokens(u.output)} · cache read ${formatTokens(u.cacheRead)} · cache write ${formatTokens(u.cacheWrite)} · context ${formatTokens(u.context)}';
    final tip = !u.hasTokens ? 'AI credits of this turn' : (credits == null ? breakdown : '$breakdown · ${formatCredits(credits)} credits');
    return Padding(
      padding: const EdgeInsets.only(left: 44, bottom: 6),
      child: Tooltip(
        message: tip,
        child: Text(label, key: const ValueKey('turn-usage'), style: const TextStyle(color: C.dim, fontSize: 11)),
      ),
    );
  }
}

class AttachmentImage extends ConsumerWidget {
  final String id;
  final double? width;
  final double? height;
  const AttachmentImage(this.id, {super.key, this.width, this.height});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (id.isEmpty) return const SizedBox.shrink();
    final r = ref.watch(attachmentProvider(id));
    final dpr = MediaQuery.maybeDevicePixelRatioOf(context) ?? 1.0;
    // one dimension only: giving both would stretch the decoded image before BoxFit.cover crops it
    final cw = width == null ? null : (width! * dpr).round();
    final ch = width == null && height != null ? (height! * dpr).round() : null;
    return r.when(
      loading: () => SizedBox(width: width ?? 120, height: height ?? 80, child: const Center(child: CircularProgressIndicator(strokeWidth: 2))),
      error: (e, _) => Container(width: width ?? 120, height: 60, alignment: Alignment.center, color: C.code, child: Text('image unavailable', style: const TextStyle(color: C.dim, fontSize: 11))),
      data: (bytes) => ClipRRect(
        borderRadius: BorderRadius.circular(8),
        child: GestureDetector(
          onTap: () => showDialog<void>(context: context, builder: (_) => Dialog(child: InteractiveViewer(child: Image.memory(bytes)))),
          // decode at display size, not the full screenshot: a 2000 px image shown at 200 px stays small in memory
          child: Image.memory(
            bytes,
            width: width,
            height: height,
            fit: BoxFit.cover,
            cacheWidth: cw,
            cacheHeight: ch,
            errorBuilder: (_, _, _) => const Text('bad image'),
          ),
        ),
      ),
    );
  }
}

class FeedCard extends ConsumerWidget {
  final FeedItem f;
  final bool highlighted;
  final bool showAgent;
  const FeedCard(this.f, {super.key, this.highlighted = false, this.showAgent = false});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final api = ref.read(apiProvider);
    // a review whose work is all merged has nothing to approve or look at
    final agent = ref.watch(agentsProvider).value?.where((a) => a.id == f.agentId).firstOrNull;
    final emptyReview = f.diffRef.isNotEmpty && nothingToReview(agent);
    final opts = emptyReview ? <String>[] : (f.options.isNotEmpty ? f.options : (f.kind == 'approval' ? ['Approve', 'Deny'] : <String>[]));
    final card = Container(
      margin: const EdgeInsets.symmetric(vertical: 8),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(color: C.panel, border: Border.all(color: highlighted ? C.accent : C.line, width: highlighted ? 1.5 : 1), borderRadius: BorderRadius.circular(10)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Row(children: [
          if (showAgent) ...[AgentCat(agentId: f.agentId, seed: f.avatarSeed, size: 22), const SizedBox(width: 6), Text('${f.agentName}  ', style: const TextStyle(color: C.dim, fontSize: 12))] else ...[
            const Icon(Icons.notifications_active_outlined, size: 15, color: C.accent),
            const SizedBox(width: 6),
          ],
          Expanded(child: Text(f.title, style: const TextStyle(fontWeight: FontWeight.w600))),
          Text(relTime(f.createdAt), style: const TextStyle(color: C.dim, fontSize: 11)),
        ]),
        if (f.body.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 6), child: MarkdownText(f.body, fontSize: 13.5)),
        for (final a in f.attachments) Padding(padding: const EdgeInsets.only(top: 8), child: AttachmentImage(a, width: 360)),
        const SizedBox(height: 10),
        if (emptyReview) const Padding(padding: EdgeInsets.only(bottom: 8), child: Text(nothingToReviewText, key: ValueKey('nothing-to-review'), style: TextStyle(color: C.dim, fontSize: 12.5))),
        if (f.kind == 'question' && opts.isEmpty && !emptyReview) _ReplyField(f),
        Wrap(spacing: 8, runSpacing: 6, children: [
          for (var i = 0; i < opts.length; i++)
            i == 0
                ? FilledButton(onPressed: () => guarded(context, () => api.answerFeed(f.id, opts[i])), child: Text(opts[i]))
                : OutlinedButton(onPressed: () => guarded(context, () => api.answerFeed(f.id, opts[i])), child: Text(opts[i])),
          if (f.diffRef.isNotEmpty && !emptyReview) OutlinedButton(onPressed: () => ref.read(selectionProvider.notifier).go(AppView.agent, id: f.agentId, feedId: f.id), child: const Text('View diff')),
          TextButton(onPressed: () => guarded(context, () => api.dismissFeed(f.id)), child: const Text('Dismiss')),
        ]),
      ]),
    );
    return GestureDetector(
      onSecondaryTapUp: (d) => showFeedMenu(context, ref, f, d.globalPosition, unread: false),
      onLongPressStart: (d) => showFeedMenu(context, ref, f, d.globalPosition, unread: false),
      child: card,
    );
  }
}

class _ReplyField extends ConsumerStatefulWidget {
  final FeedItem f;
  const _ReplyField(this.f);
  @override
  ConsumerState<_ReplyField> createState() => _ReplyFieldState();
}

class _ReplyFieldState extends ConsumerState<_ReplyField> {
  final _c = TextEditingController();
  @override
  void dispose() {
    _c.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.only(bottom: 8),
        child: TextField(
          controller: _c,
          decoration: InputDecoration(hintText: 'Type an answer…', isDense: true, suffixIcon: IconButton(icon: const Icon(Icons.send, size: 16), onPressed: _send)),
          onSubmitted: (_) => _send(),
        ),
      );

  void _send() {
    final t = _c.text.trim();
    if (t.isEmpty) return;
    guarded(context, () => ref.read(apiProvider).answerFeed(widget.f.id, t));
  }
}

// Used by composer to resolve seeds in tests / widgets.

/// Lets an agent that started without a project attach to (or leave) a project.
class _ProjectSwitcher extends ConsumerWidget {
  final Agent a;
  const _ProjectSwitcher(this.a);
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

/// Dropdown chips for model, effort and context size; only shown for what the agent's provider supports.
class _SettingChips extends ConsumerWidget {
  final Agent a;
  const _SettingChips(this.a);

  Widget _chip(BuildContext context, WidgetRef ref, {required String key, required IconData icon, required String tip, required List<ModelOption> options, required String current, bool enabled = true, String? disabledTip}) {
    final shown = options.where((o) => o.id == current).firstOrNull?.name ?? (current.isEmpty ? options.first.name : current);
    final chip = Pill(shown, icon: icon);
    if (!enabled) return Tooltip(message: disabledTip ?? tip, child: Opacity(opacity: .5, child: chip));
    return PopupMenuButton<String>(
      tooltip: tip,
      initialValue: current,
      onSelected: (v) async {
        await guarded(context, () => ref.read(apiProvider).patchAgent(a.id, {'settings': {key: v.isEmpty ? null : v}}), ok: 'Applies from the next message');
        ref.invalidate(agentsProvider);
      },
      itemBuilder: (_) => [for (final o in options) PopupMenuItem(value: o.id, child: Text(o.name))],
      child: chip,
    );
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final accts = ref.watch(accountsProvider).value ?? const <Account>[];
    final infos = ref.watch(providerInfosProvider).value ?? const <ProviderInfo>[];
    final prov = accts.where((x) => x.id == a.accountId).firstOrNull?.provider;
    final info = infos.where((p) => p.id == prov).firstOrNull;
    if (info == null) return const SizedBox.shrink();
    final kind = a.isPurrvisor ? 'purrvisor' : 'agent';
    String eff(String own, String field) => own.isNotEmpty ? own : info.defaultFor(kind, field);
    final model = eff(a.model, 'model'), effort = eff(a.effort, 'effort'), ctx = eff(a.contextSize, 'context_size');
    final efforts = [for (final e in info.efforts) if (e.id != 'max' || model == 'opus') e];
    return Row(mainAxisSize: MainAxisSize.min, children: [
      if (info.models.length > 1) ...[_chip(context, ref, key: 'model', icon: Icons.memory, tip: 'Model', options: info.models, current: model), const SizedBox(width: 6)],
      if (efforts.length > 1) ...[_chip(context, ref, key: 'effort', icon: Icons.psychology_outlined, tip: 'Reasoning effort', options: efforts, current: effort), const SizedBox(width: 6)],
      if (info.contexts.length > 1)
        _chip(context, ref, key: 'context_size', icon: Icons.data_array, tip: 'Context size', options: info.contexts, current: ctx, enabled: model.isNotEmpty && model != 'haiku', disabledTip: 'Pick Opus or Sonnet to change the context size'),
    ]);
  }
}

final _trailingMessageId = RegExp(r'\n*\[message id: [A-Z0-9]+\]\s*$');

/// Delivered cat messages end with "[message id: <id>]" for the model; the bubble does not show it. Only used for cat-attributed text.
String stripMessageId(String text) => text.replaceFirst(_trailingMessageId, '');

/// A message written by another cat (not the user): sender avatar and name above an accent-bordered bubble.
class CatBubble extends StatelessWidget {
  final CatRef from;
  final String text;
  const CatBubble(this.from, this.text, {super.key});
  @override
  Widget build(BuildContext context) => Padding(
        key: const ValueKey('cat-bubble'),
        padding: const EdgeInsets.symmetric(vertical: 6),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Padding(padding: const EdgeInsets.only(right: 8), child: CatAvatar(from.avatarSeed, size: 28, bowtie: from.isPurrvisor)),
          Flexible(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Padding(padding: const EdgeInsets.only(bottom: 3, left: 2), child: Text(from.name.isEmpty ? 'a cat' : from.name, style: const TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: C.accent))),
              Container(
                constraints: const BoxConstraints(maxWidth: 680),
                padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
                decoration: BoxDecoration(color: C.accent.withValues(alpha: .08), border: Border.all(color: C.accent.withValues(alpha: .55)), borderRadius: BorderRadius.circular(12)),
                child: MarkdownText(text),
              ),
            ]),
          ),
        ]),
      );
}
