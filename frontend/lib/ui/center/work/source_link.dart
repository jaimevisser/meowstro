import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/source_focus.dart';
import 'package:meowstro/state/source_logic.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// The "from message / Purr / Hairball" link of a work item: opens the source and highlights it. Opening is read-only
/// (see [openSource]); a source that is gone gets a plain toast, an old ref that cannot be opened is a plain label.
/// [beforeOpen] runs first (a dialog closes itself there).
class SourceLink extends ConsumerWidget {
  final WorkItem item;
  final VoidCallback? beforeOpen;
  const SourceLink(this.item, {super.key, this.beforeOpen});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final src = item.source;
    if (src.isEmpty) return const SizedBox.shrink();
    final label = src.id.isEmpty ? 'from ${src.kind}' : src.label;
    if (!src.canOpen) return Pill(label, icon: Icons.link_off);
    final tip = src.hasQuote ? 'Open the source: “${quoteExcerpt(src.quote, max: 120)}”. Changes nothing.' : 'Open the source. Changes nothing.';
    return Tooltip(
      message: tip,
      child: InkWell(
        key: ValueKey('source-${item.id}'),
        borderRadius: BorderRadius.circular(10),
        onTap: () async {
          final container = ProviderScope.containerOf(context);
          final messenger = ScaffoldMessenger.maybeOf(context);
          beforeOpen?.call();
          final r = await openSource(container, src, fallbackAgentId: item.agentId);
          if (!r.ok) {
            messenger
              ?..hideCurrentSnackBar()
              ..showSnackBar(SnackBar(key: const ValueKey('source-missing'), content: Text(r.message, style: const TextStyle(color: C.text)), backgroundColor: C.panel2, behavior: SnackBarBehavior.floating, width: 420));
          }
        },
        child: Pill(label, icon: Icons.link),
      ),
    );
  }
}

/// A thin strip on the highlighted source: where a work item came from, with the quoted selection, and a ✕ to drop the highlight.
class SourceFocusBanner extends ConsumerWidget {
  final String kind, id;
  const SourceFocusBanner(this.kind, this.id, {super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final f = ref.watch(sourceFocusProvider);
    if (f == null || !f.matches(kind, id)) return const SizedBox.shrink();
    return Container(
      key: const ValueKey('source-focus'),
      margin: const EdgeInsets.only(bottom: 6),
      padding: const EdgeInsets.fromLTRB(8, 4, 2, 4),
      decoration: BoxDecoration(color: C.accent.withValues(alpha: .12), borderRadius: BorderRadius.circular(6)),
      child: Row(children: [
        const Icon(Icons.link, size: 13, color: C.accent),
        const SizedBox(width: 6),
        Expanded(child: Text(f.quote.isEmpty ? 'Source of a work item' : 'Source of a work item: “${quoteExcerpt(f.quote)}”', maxLines: 3, overflow: TextOverflow.ellipsis, style: const TextStyle(fontSize: 12, color: C.dim))),
        TinyIcon(Icons.close, 'Clear highlight', () => ref.read(sourceFocusProvider.notifier).clear(), size: 13),
      ]),
    );
  }
}
