import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// This node's pairing key: the one thing another node needs (with the URL) to pair with it. Rotating it cuts off nodes paired with the old key.
class PairingKeyCard extends ConsumerStatefulWidget {
  const PairingKeyCard({super.key});
  @override
  ConsumerState<PairingKeyCard> createState() => _PairingKeyCardState();
}

class _PairingKeyCardState extends ConsumerState<PairingKeyCard> {
  bool shown = false;

  Widget _frame(List<Widget> children) => Card(
        margin: const EdgeInsets.only(bottom: 12),
        child: Padding(padding: const EdgeInsets.all(12), child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [const Text('Pairing key of this node', style: TextStyle(fontWeight: FontWeight.w600)), const SizedBox(height: 2), ...children])),
      );

  @override
  Widget build(BuildContext context) {
    return ref.watch(pairingProvider).when(
          loading: () => _frame([const Text('Loading…', style: TextStyle(color: C.dim, fontSize: 12))]),
          error: (e, _) => _frame([
            Text('Could not load the pairing key: $e', style: const TextStyle(color: C.bad, fontSize: 12)),
            TextButton(onPressed: () => ref.invalidate(pairingProvider), child: const Text('Retry')),
          ]),
          data: (i) {
            final key = (i['key'] ?? '').toString();
            return _frame([
              Text(
                i['enabled'] == true
                    ? 'Other nodes pair with this one using its URL and this key. Treat it like a password; rotating it cuts off nodes paired with the old key.'
                    : 'Pairing is switched off on this node (--no-pairing-key).',
                style: const TextStyle(color: C.dim, fontSize: 12),
              ),
              if (i['enabled'] == true) ...[
                const SizedBox(height: 8),
                Row(children: [
                  Expanded(child: SelectableText(shown ? key : '•' * 24, style: mono)),
                  TinyIcon(shown ? Icons.visibility_off_outlined : Icons.visibility_outlined, shown ? 'Hide' : 'Show', () => setState(() => shown = !shown)),
                  TinyIcon(Icons.copy, 'Copy', () async {
                    await Clipboard.setData(ClipboardData(text: key));
                    if (context.mounted) toast(context, 'Pairing key copied');
                  }),
                  TextButton(
                    onPressed: () async {
                      final ok = await showDialog<bool>(
                        context: context,
                        builder: (ctx) => AlertDialog(
                          title: const Text('Rotate pairing key?'),
                          content: const Text('Nodes paired with the current key lose access until you give them the new one.'),
                          actions: [TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')), FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Rotate'))],
                        ),
                      );
                      if (ok != true || !context.mounted) return;
                      final done = await guarded(context, () => ref.read(apiProvider).rotatePairing(), ok: 'New pairing key created');
                      ref.invalidate(pairingProvider);
                      if (done && mounted) setState(() => shown = true);
                    },
                    child: const Text('Rotate'),
                  ),
                ]),
              ],
            ]);
          },
        );
  }
}
