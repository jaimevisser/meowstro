import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// "Queue this": turns a message, Purr, Hairball or a selection into a work item, keeping the link back to its source.
/// [fromAgentId] picks the default Purrvisor; [sourceKind]/[sourceId] become the item's `source_ref`, with [sourceAgentId]
/// (the chat a message lives in) so the link can be opened later. A non-empty [selection] is a text selection: it is the
/// brief, exactly as selected (no trimming), and goes into the ref as the quoted excerpt.
Future<void> showQueueThisDialog(BuildContext context, {required String text, String sourceKind = '', String sourceId = '', String fromAgentId = '', String sourceAgentId = '', int sourceSeq = 0, String selection = ''}) =>
    showDialog<void>(context: context, builder: (_) => QueueThisDialog(text: selection.isNotEmpty ? selection : text, sourceKind: sourceKind, sourceId: sourceId, fromAgentId: fromAgentId, sourceAgentId: sourceAgentId, sourceSeq: sourceSeq, selection: selection));

class QueueThisDialog extends ConsumerStatefulWidget {
  final String text, sourceKind, sourceId, fromAgentId, sourceAgentId, selection;
  final int sourceSeq;
  const QueueThisDialog({super.key, required this.text, this.sourceKind = '', this.sourceId = '', this.fromAgentId = '', this.sourceAgentId = '', this.sourceSeq = 0, this.selection = ''});
  @override
  ConsumerState<QueueThisDialog> createState() => _QueueThisDialogState();
}

class _QueueThisDialogState extends ConsumerState<QueueThisDialog> {
  late final TextEditingController _text;
  String intent = 'do';
  CaptureMode mode = CaptureMode.queue;
  String? target;
  bool busy = false;

  @override
  void initState() {
    super.initState();
    // the full text: a constraint at the end must survive; a selection is kept character for character
    _text = TextEditingController(text: widget.selection.isNotEmpty ? widget.text : widget.text.trim());
  }

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  Future<void> _submit(Agent to) async {
    setState(() => busy = true);
    final m = effectiveMode(mode, intent);
    final api = ref.read(apiProvider);
    // a selection goes out as selected (even untouched whitespace); anything else is trimmed
    final text = widget.selection.isNotEmpty && _text.text.trim().isNotEmpty ? _text.text : _text.text.trim();
    final ok = await guarded(context, () async {
      // "Send now" is an ordinary chat message to the Purrvisor, not a queue item
      if (m == CaptureMode.now) {
        await api.sendMessage(to.id, text);
      } else {
        await api.enqueueWork(to.id, text, intent: intent, mode: m.wire, sourceRef: sourceRef(widget.sourceKind, widget.sourceId, agentId: widget.sourceAgentId, seq: widget.sourceSeq, selection: widget.selection));
      }
    }, ok: m == CaptureMode.now ? 'Sent to ${to.name}' : '${m == CaptureMode.later ? 'Saved' : 'Queued'} for ${to.name}');
    if (!mounted) return;
    setState(() => busy = false);
    if (ok) Navigator.pop(context);
  }

  @override
  Widget build(BuildContext context) {
    final agents = ref.watch(agentsProvider).value ?? const <Agent>[];
    final pvs = [for (final a in agents) if (a.isPurrvisor && !a.replica) a];
    final to = pvs.where((a) => a.id == target).firstOrNull ?? defaultQueueTarget(agents, fromAgentId: widget.fromAgentId);
    return AlertDialog(
      title: Text(widget.selection.isNotEmpty ? 'Queue this selection' : 'Queue this'),
      content: SizedBox(
        width: 480,
        child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          if (pvs.isEmpty)
            const Text('There is no Purrvisor on this node to queue work for.', style: TextStyle(color: C.dim))
          else ...[
            Labeled(
                'Purrvisor',
                DropdownButtonFormField<String>(
                  key: const ValueKey('queue-target'),
                  initialValue: to?.id,
                  isExpanded: true,
                  items: [for (final a in pvs) DropdownMenuItem(value: a.id, child: Text(a.name))],
                  onChanged: (v) => setState(() => target = v),
                )),
            Labeled('What to do', TextField(key: const ValueKey('queue-text'), controller: _text, autofocus: true, minLines: 2, maxLines: 8, onChanged: (_) => setState(() {}))),
            Wrap(spacing: 6, children: [
              for (final i in workIntents) ChoiceChip(key: ValueKey('intent-$i'), label: Text(intentLabel(i)), selected: intent == i, onSelected: (_) => setState(() => intent = i)),
            ]),
            const SizedBox(height: 10),
            Wrap(spacing: 6, children: [
              for (final m in CaptureMode.values)
                ChoiceChip(key: ValueKey('mode-${m.wire}'), label: Text(m.label), tooltip: m.hint, selected: effectiveMode(mode, intent) == m, onSelected: intent == 'note' ? null : (_) => setState(() => mode = m)),
            ]),
            if (widget.sourceKind.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 10), child: Text(widget.selection.isNotEmpty ? 'Linked to the selection in the ${widget.sourceKind} it came from.' : 'Linked to the ${widget.sourceKind} it came from.', style: const TextStyle(color: C.dim, fontSize: 12))),
          ],
        ]),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
        FilledButton(key: const ValueKey('queue-submit'), onPressed: busy || to == null || _text.text.trim().isEmpty ? null : () => _submit(to), child: Text(effectiveMode(mode, intent).label)),
      ],
    );
  }
}
