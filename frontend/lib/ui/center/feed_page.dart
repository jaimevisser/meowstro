import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../common/agent_cat.dart';
import '../common/markdown_text.dart';
import '../../models/models.dart';
import '../../state/connection.dart';
import '../../state/providers.dart';
import '../common/widgets.dart';
import '../theme.dart';
import 'chat_view.dart';

/// Main-pane feed: Hairballs (things that need the user) or Purrs (progress updates from Purrvisors).
class FeedPage extends ConsumerWidget {
  final bool purrs;
  const FeedPage({super.key, required this.purrs});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final sel = ref.watch(selectionProvider);
    final items = (purrs ? ref.watch(purrsProvider) : ref.watch(feedProvider)).value ?? const <FeedItem>[];
    final unread = items.where((f) => f.state == 'open').toList();
    return PageFrame(
      title: purrs ? 'Purrs' : 'Hairballs',
      actions: [
        if (purrs && unread.isNotEmpty)
          TextButton(
              onPressed: () async {
                final api = ref.read(apiProvider);
                await guarded(context, () async {
                  for (final f in unread) {
                    await api.dismissFeed(f.id);
                  }
                });
                ref.invalidate(purrsProvider);
              },
              child: const Text('Mark all read')),
      ],
      child: items.isEmpty
          ? Center(
              child: Text(purrs ? 'No updates yet. Purrvisors post progress here.' : 'No hairballs. Nothing needs you right now.', style: const TextStyle(color: C.dim)),
            )
          : ListView(padding: const EdgeInsets.all(16), children: [
              Center(
                child: ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 720),
                  child: Column(children: [
                    for (final f in items) purrs ? _PurrCard(f) : FeedCard(f, highlighted: sel.feedId == f.id, showAgent: true),
                  ]),
                ),
              ),
            ]),
    );
  }
}

class _PurrCard extends ConsumerWidget {
  final FeedItem f;
  const _PurrCard(this.f);
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final unread = f.state == 'open';
    return Container(
      margin: const EdgeInsets.symmetric(vertical: 6),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(color: C.panel, border: Border.all(color: unread ? C.accent : C.line), borderRadius: BorderRadius.circular(10)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Row(children: [
          AgentCat(agentId: f.agentId, seed: f.avatarSeed, size: 26),
          const SizedBox(width: 8),
          Expanded(child: Text(f.title, style: const TextStyle(fontWeight: FontWeight.w600))),
          Text('${f.agentName} · ${relTime(f.createdAt)}', style: const TextStyle(color: C.dim, fontSize: 11)),
          if (unread) TinyIcon(Icons.check, 'Mark read', () async {
            await guarded(context, () => ref.read(apiProvider).dismissFeed(f.id));
            ref.invalidate(purrsProvider);
          }),
        ]),
        if (f.body.isNotEmpty && f.body != f.title) Padding(padding: const EdgeInsets.only(top: 6), child: MarkdownText(f.body, fontSize: 13.5)),
        for (final a in f.attachments) Padding(padding: const EdgeInsets.only(top: 8), child: AttachmentImage(a, width: 360)),
      ]),
    );
  }
}
