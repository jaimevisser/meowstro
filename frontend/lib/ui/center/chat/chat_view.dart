
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/source_focus.dart';
import 'package:meowstro/state/source_logic.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:meowstro/ui/common/reveal.dart';
import 'package:meowstro/ui/center/chat/agent_header.dart';
import 'package:meowstro/ui/center/chat/composer.dart';
import 'package:meowstro/ui/center/chat/feed_card.dart';
import 'package:meowstro/ui/center/chat/message_bubble.dart';
import 'package:meowstro/ui/center/chat/shell_block.dart';
import 'package:meowstro/ui/center/chat/working_indicator.dart';
import 'package:meowstro/ui/theme.dart';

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
  final _keys = <String, GlobalKey>{}; // one per message, to scroll a work item's source into view

  @override
  void initState() {
    super.initState();
    _scroll.addListener(_onScroll);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _revealSource(ref.read(sourceFocusProvider));
    });
  }

  /// Scrolls to the message a work item was captured from ("Open the source"). Only moves the view. A message that is
  /// loaded but not drawn (hidden by the cat-message filter) or that the list never builds says so in a toast.
  Future<void> _revealSource(SourceFocus? f) async {
    if (f == null || f.kind != 'message' || f.agentId != widget.agentId || !mounted) return; // another cat's chat: not ours
    final msgs = ref.read(messagesProvider(widget.agentId)).value?.messages;
    final key = _keys[f.id];
    final i = msgs?.indexWhere((m) => m.id == f.id) ?? -1;
    if (msgs == null || i < 0) return _sourceToast(sourceNotLoadedText);
    if (key == null) return _sourceToast(sourceHiddenText);
    // reversed list: offset 0 is the newest message
    final ok = await revealKey(_scroll, key, msgs.length < 2 ? 0 : (msgs.length - 1 - i) / (msgs.length - 1));
    if (!ok && mounted) _sourceToast(sourceNotShownText);
  }

  void _sourceToast(String text) {
    if (!mounted) return;
    ScaffoldMessenger.maybeOf(context)?.showSnackBar(SnackBar(key: const ValueKey('source-reveal-note'), content: Text(text)));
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
    ref.listen(sourceFocusProvider, (_, f) => WidgetsBinding.instance.addPostFrameCallback((_) => _revealSource(f)));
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
              ..._bubbles([for (final m in st.messages) if (!hiddenInChat(m, id, hideCatMessages: hideCatMessages)) m], agent, _keys),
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
List<Widget> _bubbles(List<Message> msgs, Agent agent, Map<String, GlobalKey> keys) {
  final out = <Widget>[];
  for (var i = 0; i < msgs.length; i++) {
    final cmd = _shellCommand(msgs[i]);
    if (cmd != null) {
      String? res;
      if (i + 1 < msgs.length && _resultOnly(msgs[i + 1])) res = msgs[++i].plainText;
      out.add(ShellBlock(cmd, res));
    } else {
      out.add(KeyedSubtree(key: keys.putIfAbsent(msgs[i].id, GlobalKey.new), child: MessageBubble(msgs[i], agent)));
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
