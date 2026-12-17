import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/agent/message_rows.dart';
import 'package:meowstro/ui/theme.dart';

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
                children.add(DayHeader(d));
              }
              children.add(MessageRow(m, id));
            }
            return ListView(controller: _scroll, padding: const EdgeInsets.all(16), children: children);
          },
        ),
      ),
    ]);
  }
}
