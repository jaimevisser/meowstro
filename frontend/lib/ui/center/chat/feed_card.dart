
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/replica_logic.dart';
import 'package:meowstro/ui/center/chat/attachment_image.dart';
import 'package:meowstro/ui/center/chat/reply_field.dart';
import 'package:meowstro/ui/center/feed/feed_menu.dart';
import 'package:meowstro/ui/center/work/queue_this_dialog.dart';
import 'package:meowstro/ui/center/work/source_link.dart';
import 'package:meowstro/ui/common/queueable_selection.dart';
import 'package:meowstro/ui/common/secondary_click.dart';
import 'package:meowstro/ui/common/agent_cat.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/state/changes_logic.dart' show nothingToReview, nothingToReviewSet, nothingToReviewText;
import 'package:meowstro/ui/theme.dart';

String _queueText(FeedItem f) => f.body.isEmpty ? f.title : '${f.title}\n${f.body}';

class FeedCard extends ConsumerWidget {
  final FeedItem f;
  final bool highlighted;
  final bool showAgent;
  const FeedCard(this.f, {super.key, this.highlighted = false, this.showAgent = false});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final api = ref.read(apiProvider);
    final agent = ref.watch(agentsProvider).value?.where((a) => a.id == f.agentId).firstOrNull;
    // a replica's feed is read-only here: the owner node answers it
    final readOnly = agent?.replica ?? false;
    // layer-aware: uncommitted and committed changes count as something to look at (the pane shows them), even when
    // the net diff is empty. Approval needs the net list. Until the change set loads, the agent's net summary decides.
    final cs = f.diffRef.isNotEmpty && !readOnly ? ref.watch(changesProvider(f.agentId)).value : null;
    final nothing = f.diffRef.isNotEmpty && (cs != null ? nothingToReviewSet(cs) : nothingToReview(agent));
    final noNet = f.diffRef.isNotEmpty && (cs != null ? cs.files.isEmpty : nothingToReview(agent));
    final opts = noNet ? <String>[] : (f.options.isNotEmpty ? f.options : (f.kind == 'approval' ? ['Approve', 'Deny'] : <String>[]));
    final card = Container(
      margin: const EdgeInsets.symmetric(vertical: 8),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(color: C.panel, border: Border.all(color: highlighted ? C.accent : C.line, width: highlighted ? 1.5 : 1), borderRadius: BorderRadius.circular(10)),
      child: QueueableSelection(
       contextMenu: false,
       onQueue: (sel) => showQueueThisDialog(context, text: _queueText(f), selection: sel, sourceKind: 'hairball', sourceId: f.id, fromAgentId: f.agentId),
       child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        SourceFocusBanner('hairball', f.id),
        Row(children: [
          if (showAgent) ...[AgentCat(agentId: f.agentId, seed: f.avatarSeed, size: 22), const SizedBox(width: 6), Text('${f.agentName}  ', style: const TextStyle(color: C.dim, fontSize: 12))] else ...[
            const Icon(Icons.notifications_active_outlined, size: 15, color: C.accent),
            const SizedBox(width: 6),
          ],
          Expanded(child: Text(f.title, style: const TextStyle(fontWeight: FontWeight.w600))),
          Text(relTime(f.createdAt), style: const TextStyle(color: C.dim, fontSize: 11)),
          TinyIcon(Icons.playlist_add, 'Queue this', () => showQueueThisDialog(context, text: _queueText(f), sourceKind: 'hairball', sourceId: f.id, fromAgentId: f.agentId)),
        ]),
        if (f.body.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 6), child: MarkdownText(f.body, fontSize: 13.5, selectable: false)),
        for (final a in f.attachments) Padding(padding: const EdgeInsets.only(top: 8), child: AttachmentImage(a, width: 360)),
        const SizedBox(height: 10),
        if (nothing) const Padding(padding: EdgeInsets.only(bottom: 8), child: Text(nothingToReviewText, key: ValueKey('nothing-to-review'), style: TextStyle(color: C.dim, fontSize: 12.5))),
        if (readOnly) Padding(padding: const EdgeInsets.only(bottom: 8), child: Text(replicaNote(agent!), key: const ValueKey('replica-feed-note'), style: const TextStyle(color: C.dim, fontSize: 12.5)))
        else if (f.kind == 'question' && opts.isEmpty && !nothing) ReplyField(f),
        Wrap(spacing: 8, runSpacing: 6, children: [
          for (var i = 0; i < opts.length; i++)
            i == 0
                ? FilledButton(onPressed: readOnly ? null : () => guarded(context, () => api.answerFeed(f.id, opts[i])), child: Text(opts[i]))
                : OutlinedButton(onPressed: readOnly ? null : () => guarded(context, () => api.answerFeed(f.id, opts[i])), child: Text(opts[i])),
          if (f.diffRef.isNotEmpty && !nothing && !readOnly) OutlinedButton(onPressed: () => ref.read(selectionProvider.notifier).go(AppView.agent, id: f.agentId, feedId: f.id), child: const Text('View diff')),
          TextButton(onPressed: readOnly ? null : () => guarded(context, () => api.dismissFeed(f.id)), child: const Text('Dismiss')),
        ]),
      ])),
    );
    // right-click: a Listener, because the selectable text inside claims secondary taps in the gesture arena
    return SecondaryClick(
      onClick: (at) => showFeedMenu(context, ref, f, at, unread: false),
      child: GestureDetector(onLongPressStart: (d) => showFeedMenu(context, ref, f, d.globalPosition, unread: false), child: card),
    );
  }
}
