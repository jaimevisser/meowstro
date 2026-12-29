import 'dart:async';
import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/ui/common/agent_cat.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/center/chat/attachment_image.dart';
import 'package:meowstro/ui/center/chat/feed_card.dart';
import 'package:meowstro/ui/center/feed/feed_menu.dart';
import 'package:meowstro/ui/center/work/queue_this_dialog.dart';

/// Main-pane feed: Hairballs (things that need the user) or Purrs (progress updates from Purrvisors).
class FeedPage extends ConsumerWidget {
  final bool purrs;
  const FeedPage({super.key, required this.purrs});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final sel = ref.watch(selectionProvider);
    final items = (purrs ? ref.watch(purrsProvider) : ref.watch(feedProvider)).value ?? const <FeedItem>[];
    final readLocally = ref.watch(purrsReadLocallyProvider);
    final unread = items.where((f) => f.state == 'open' && !readLocally.contains(f.id)).toList();
    return PageFrame(
      title: purrs ? 'Purrs' : 'Hairballs',
      actions: [
        if (purrs && unread.isNotEmpty)
          TextButton(
              onPressed: () async {
                await guarded(context, () => markPurrsRead(ref, unread.map((f) => f.id), silent: false).then((_) {}));
                if (context.mounted) ref.invalidate(purrsProvider);
              },
              child: const Text('Mark all read')),
      ],
      child: items.isEmpty
          ? Center(
              child: Text(purrs ? 'No updates yet. Purrvisors post progress here.' : 'No hairballs. Nothing needs you right now.', style: const TextStyle(color: C.dim)),
            )
          : purrs
              ? _PurrList(items)
              : ListView(padding: const EdgeInsets.all(16), children: [
                  Center(
                    child: ConstrainedBox(
                      constraints: const BoxConstraints(maxWidth: 720),
                      child: Column(children: [
                        for (final f in items) FeedCard(f, highlighted: sel.feedId == f.id, showAgent: true),
                      ]),
                    ),
                  ),
                ]),
    );
  }
}

/// The Purrs list. A purr counts as read once its row has been on screen (at least half visible in the list) for
/// about 1.5 s while the window is focused. Those ids are dismissed on the server in one batch per tick.
class _PurrList extends ConsumerStatefulWidget {
  final List<FeedItem> items;
  const _PurrList(this.items);
  @override
  ConsumerState<_PurrList> createState() => _PurrListState();
}

class _PurrListState extends ConsumerState<_PurrList> with WidgetsBindingObserver {
  static const _tick = Duration(milliseconds: 250);
  static const _ticksToSee = 6; // 6 × 250 ms = 1.5 s

  final _keys = <String, GlobalKey>{};
  final _seenTicks = <String, int>{};
  // Failed dismisses wait until the row leaves the screen and comes back, instead of retrying every tick.
  final _failed = <String>{};
  late bool _focused;
  Timer? _timer;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    final state = WidgetsBinding.instance.lifecycleState;
    _focused = state == null || state == AppLifecycleState.resumed;
    _timer = Timer.periodic(_tick, (_) => _check());
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _timer?.cancel();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _focused = state == AppLifecycleState.resumed;
    if (!_focused) _seenTicks.clear();
  }

  bool _isVisible(String id) {
    final rowContext = _keys[id]?.currentContext;
    if (rowContext == null) return false;
    final row = rowContext.findRenderObject();
    final viewport = Scrollable.maybeOf(rowContext)?.context.findRenderObject();
    if (row is! RenderBox || viewport is! RenderBox || !row.hasSize || !viewport.hasSize) return false;
    final top = row.localToGlobal(Offset.zero, ancestor: viewport).dy;
    final shown = math.min(top + row.size.height, viewport.size.height) - math.max(top, 0.0);
    return shown > 0 && shown >= math.min(row.size.height, viewport.size.height) / 2;
  }

  void _check() {
    if (!mounted) return;
    final readLocally = ref.read(purrsReadLocallyProvider);
    final ready = <String>[];
    for (final f in widget.items) {
      if (f.state != 'open' || readLocally.contains(f.id)) continue;
      if (!_isVisible(f.id)) {
        _seenTicks.remove(f.id);
        _failed.remove(f.id);
        continue;
      }
      if (!_focused || _failed.contains(f.id)) {
        _seenTicks.remove(f.id);
        continue;
      }
      final n = (_seenTicks[f.id] ?? 0) + 1;
      _seenTicks[f.id] = n;
      if (n >= _ticksToSee) ready.add(f.id);
    }
    if (ready.isEmpty) return;
    _seenTicks.removeWhere((id, _) => ready.contains(id));
    _flush(ready);
  }

  Future<void> _flush(List<String> ids) async {
    final failed = await markPurrsRead(ref, ids);
    _failed.addAll(failed);
    if (mounted) ref.invalidate(purrsProvider);
  }

  @override
  Widget build(BuildContext context) {
    final readLocally = ref.watch(purrsReadLocallyProvider);
    final sel = ref.watch(selectionProvider);
    return ListView(padding: const EdgeInsets.all(16), children: [
      Center(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 720),
          child: Column(children: [
            for (final f in widget.items)
              _PurrCard(
                key: _keys.putIfAbsent(f.id, GlobalKey.new),
                f,
                unread: f.state == 'open' && !readLocally.contains(f.id),
                highlighted: sel.feedId == f.id,
              ),
          ]),
        ),
      ),
    ]);
  }
}

class _PurrCard extends ConsumerWidget {
  final FeedItem f;
  final bool unread, highlighted;
  const _PurrCard(this.f, {super.key, required this.unread, this.highlighted = false});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return GestureDetector(
      onSecondaryTapUp: (d) => showFeedMenu(context, ref, f, d.globalPosition, unread: unread),
      onLongPressStart: (d) => showFeedMenu(context, ref, f, d.globalPosition, unread: unread),
      child: AnimatedContainer(
        duration: const Duration(milliseconds: 300),
        margin: const EdgeInsets.symmetric(vertical: 6),
        padding: const EdgeInsets.all(12),
        decoration: BoxDecoration(
          color: C.panel,
          border: Border.all(color: unread || highlighted ? C.accent : C.line, width: highlighted ? 1.5 : 1),
          borderRadius: BorderRadius.circular(10),
        ),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Row(children: [
            AgentCat(agentId: f.agentId, seed: f.avatarSeed, size: 26),
            const SizedBox(width: 8),
            AnimatedOpacity(
              opacity: unread ? 1 : 0,
              duration: const Duration(milliseconds: 300),
              child: Container(key: const ValueKey('unread-dot'), margin: const EdgeInsets.only(right: 6), width: 7, height: 7, decoration: const BoxDecoration(color: C.accent, shape: BoxShape.circle)),
            ),
            Expanded(child: Text(f.title, style: const TextStyle(fontWeight: FontWeight.w600))),
            Text('${f.agentName} · ${relTime(f.createdAt)}', style: const TextStyle(color: C.dim, fontSize: 11)),
            TinyIcon(Icons.playlist_add, 'Queue this', () => showQueueThisDialog(context, text: f.body.isEmpty || f.body == f.title ? f.title : '${f.title}\n${f.body}', sourceKind: 'purr', sourceId: f.id, fromAgentId: f.agentId)),
            if (unread) TinyIcon(Icons.check, 'Mark read', () => guarded(context, () => markPurrsRead(ref, [f.id], silent: false).then((_) {}))),
          ]),
          if (f.body.isNotEmpty && f.body != f.title) Padding(padding: const EdgeInsets.only(top: 6), child: MarkdownText(f.body, fontSize: 13.5)),
          for (final a in f.attachments) Padding(padding: const EdgeInsets.only(top: 8), child: AttachmentImage(a, width: 360)),
        ]),
      ),
    );
  }
}

