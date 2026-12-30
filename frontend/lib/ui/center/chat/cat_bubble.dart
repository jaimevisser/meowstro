
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/delivery_logic.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/markdown_text.dart';
import 'package:meowstro/ui/theme.dart';

final _trailingMessageId = RegExp(r'\n*\[message id: [A-Z0-9]+\]\s*$');

/// Delivered cat messages end with "[message id: <id>]" for the model; the bubble does not show it. Only used for cat-attributed text.
String stripMessageId(String text) => text.replaceFirst(_trailingMessageId, '');

/// A message written by another cat (not the user): sender avatar and name above an accent-bordered bubble.
class CatBubble extends StatelessWidget {
  final CatRef from;
  final String text;
  /// Delivery line under the bubble (queued, delivered mid-turn, ...), null for none.
  final DeliveryLabel? delivery;
  const CatBubble(this.from, this.text, {super.key, this.delivery});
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
              if (delivery != null)
                Padding(
                  key: const ValueKey('cat-bubble-delivery'),
                  padding: const EdgeInsets.only(top: 3, left: 2),
                  child: Row(mainAxisSize: MainAxisSize.min, children: [
                    Icon(delivery!.problem ? Icons.error_outline : (delivery!.pending ? Icons.schedule : Icons.done), size: 12, color: delivery!.problem ? C.bad : C.dim),
                    const SizedBox(width: 4),
                    Flexible(child: Text(delivery!.text, style: TextStyle(fontSize: 11, color: delivery!.problem ? C.bad : C.dim, fontStyle: delivery!.pending ? FontStyle.italic : FontStyle.normal))),
                  ]),
                ),
            ]),
          ),
        ]),
      );
}
