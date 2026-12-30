
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/center/chat/attachment_image.dart';
import 'package:meowstro/ui/center/chat/cat_bubble.dart';
import 'package:meowstro/ui/center/chat/system_event_block.dart';
import 'package:meowstro/ui/center/chat/tool_chip.dart';
import 'package:meowstro/ui/center/chat/usage_line.dart';
import 'package:meowstro/state/delivery_logic.dart';
import 'package:meowstro/state/source_focus.dart';
import 'package:meowstro/ui/center/work/queue_this_dialog.dart';
import 'package:meowstro/ui/center/work/source_link.dart';
import 'package:meowstro/ui/common/queueable_selection.dart';
import 'package:meowstro/ui/common/tiny_icon.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/ui/theme.dart';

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
      return CatBubble(from, text, delivery: deliveryLabel(m));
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
          if (c.text.isNotEmpty) parts.add(isUser ? Text(c.text, style: const TextStyle(height: 1.45)) : MarkdownText(c.text, selectable: false));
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
    final canQueue = m.plainText.trim().isNotEmpty && m.id.isNotEmpty && !streaming;
    final body = Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      if (canQueue) SourceFocusBanner('message', m.id),
      for (var i = 0; i < parts.length; i++) Padding(padding: EdgeInsets.only(top: i == 0 ? 0 : 6), child: parts[i]),
    ]);
    final focused = canQueue && (ref.watch(sourceFocusProvider)?.matches('message', m.id) ?? false);
    // selecting text offers "Queue this selection" (the exact selection, linked to this message)
    final content = canQueue
        ? QueueableSelection(onQueue: (sel) => showQueueThisDialog(context, text: m.plainText, selection: sel, sourceKind: 'message', sourceId: m.id, sourceAgentId: agent.id, sourceSeq: m.seq, fromAgentId: agent.id), child: body)
        : body;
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
              border: Border.all(color: focused ? C.accent : streaming ? C.accent.withValues(alpha: .5) : C.line, width: focused ? 1.5 : 1),
              borderRadius: BorderRadius.circular(12),
            ),
            child: content,
          ),
        ),
        if (canQueue) _QueueThis(m, agent),
      ]),
    );
  }
}

/// "Queue this" on a message: sends its text to a Purrvisor's queue with a link back to the message.
class _QueueThis extends StatelessWidget {
  final Message m;
  final Agent agent;
  const _QueueThis(this.m, this.agent);
  @override
  Widget build(BuildContext context) => TinyIcon(Icons.playlist_add, 'Queue this', () => showQueueThisDialog(context, text: m.plainText, sourceKind: 'message', sourceId: m.id, sourceAgentId: agent.id, sourceSeq: m.seq, fromAgentId: agent.id), size: 15);
}
