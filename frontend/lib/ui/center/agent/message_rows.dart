import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/ui/theme.dart';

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

class DayHeader extends StatelessWidget {
  final String label;
  const DayHeader(this.label, {super.key});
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

class MessageRow extends ConsumerWidget {
  final CatMessage m;
  final String agentId;
  const MessageRow(this.m, this.agentId, {super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (m.isCopyFor(agentId)) return CopyRow(m);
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
class CopyRow extends ConsumerWidget {
  final CatMessage m;
  const CopyRow(this.m, {super.key});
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
