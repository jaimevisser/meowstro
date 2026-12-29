import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/center/work/source_link.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// The receipt of a finished item: outcome, commits, verification, decisions and the conversation.
class WorkReceiptView extends StatelessWidget {
  final WorkItem item;
  /// Closes the dialog showing this view before the source opens.
  final VoidCallback? beforeOpenSource;
  const WorkReceiptView(this.item, {super.key, this.beforeOpenSource});

  @override
  Widget build(BuildContext context) {
    final r = item.receipt;
    Widget block(String label, Widget child) => Padding(padding: const EdgeInsets.only(bottom: 10), child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [Text(label, style: const TextStyle(color: C.dim, fontSize: 11.5)), const SizedBox(height: 2), child]));
    return Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
      block('Item', Text(item.text)),
      if (!item.source.isEmpty) block('Source', Align(alignment: Alignment.centerLeft, child: SourceLink(item, beforeOpen: beforeOpenSource))),
      if (r == null || r.isEmpty)
        const Text('No receipt was recorded.', style: TextStyle(color: C.dim))
      else ...[
        if (r.outcome.isNotEmpty) block('Outcome', Text(r.outcome)),
        if (r.commits.isNotEmpty) block('Commits', Wrap(spacing: 6, runSpacing: 4, children: [for (final c in r.commits) Pill(c.length > 10 ? c.substring(0, 10) : c, icon: Icons.commit)])),
        if (r.verification.isNotEmpty) block('Verification', Text(r.verification)),
        if (r.decisions.isNotEmpty) block('Decisions', Column(crossAxisAlignment: CrossAxisAlignment.start, children: [for (final d in r.decisions) Text('• $d')])),
        if (r.conversation.isNotEmpty) block('Conversation', Text(r.conversation, key: const ValueKey('receipt-conversation'))),
      ],
    ]);
  }
}

Future<void> showReceipt(BuildContext context, WorkItem item) => showDialog<void>(
    context: context,
    builder: (ctx) => AlertDialog(
          title: Text(item.state == 'cancelled' ? 'Cancelled' : 'Receipt'),
          content: SizedBox(width: 480, child: SingleChildScrollView(child: WorkReceiptView(item, beforeOpenSource: () => Navigator.pop(ctx)))),
          actions: [TextButton(onPressed: () => Navigator.pop(ctx), child: const Text("Close"))],
        ));

/// "Mark done": the user completes an item and may add an outcome line. The backend refuses with a reason while a linked assignment is unmet.
Future<void> showCompleteDialog(BuildContext context, WidgetRef ref, WorkItem item) => showDialog<void>(context: context, builder: (_) => _CompleteDialog(item));

class _CompleteDialog extends ConsumerStatefulWidget {
  final WorkItem item;
  const _CompleteDialog(this.item);
  @override
  ConsumerState<_CompleteDialog> createState() => _CompleteDialogState();
}

class _CompleteDialogState extends ConsumerState<_CompleteDialog> {
  final _outcome = TextEditingController();
  @override
  void dispose() {
    _outcome.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
        title: const Text('Mark done'),
        content: SizedBox(width: 420, child: Labeled('Outcome (optional)', TextField(key: const ValueKey('complete-outcome'), controller: _outcome, autofocus: true, minLines: 2, maxLines: 5))),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(
            key: const ValueKey('complete-submit'),
            onPressed: () async {
              final o = _outcome.text.trim();
              final ok = await guarded(context, () => ref.read(apiProvider).completeWork(widget.item.id, receipt: o.isEmpty ? null : {'outcome': o}));
              if (ok && context.mounted) Navigator.pop(context);
            },
            child: const Text('Done'),
          ),
        ],
      );
}
