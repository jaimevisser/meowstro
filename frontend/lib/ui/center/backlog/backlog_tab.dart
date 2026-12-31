import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/backlog_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/backlog/backlog_board.dart';
import 'package:meowstro/ui/center/backlog/backlog_row.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// A project's shared backlog: capture line, then Open (by priority), Claimed and Done. Nothing here claims or
/// dispatches by itself: Claim is always an explicit press for a chosen Purrvisor.
class BacklogTab extends ConsumerStatefulWidget {
  final String projectId;
  const BacklogTab(this.projectId, {super.key});
  @override
  ConsumerState<BacklogTab> createState() => _BacklogTabState();
}

class _BacklogTabState extends ConsumerState<BacklogTab> {
  final _text = TextEditingController(),
      _labels = TextEditingController(),
      _prio = TextEditingController();
  final _focus = FocusNode();
  String _intent = 'do', _assignee = '';
  bool _more = false, _busy = false;

  @override
  void dispose() {
    _text.dispose();
    _labels.dispose();
    _prio.dispose();
    _focus.dispose();
    super.dispose();
  }

  Future<void> _add() async {
    final text = _text.text;
    final prio = parsePriority(_prio.text);
    if (text.trim().isEmpty || _busy) return; // the node refuses a blank brief; the text itself is sent exactly as typed
    if (prio == null) {
      return toast(context, 'Priority must be a whole number.', error: true);
    }
    setState(() => _busy = true);
    final ok = await guarded(
      context,
      () => ref
          .read(apiProvider)
          .createBacklogItem(
            widget.projectId,
            text: text,
            intent: _intent,
            assigneeAgentId: _assignee,
            priority: prio,
            labels: parseLabels(_labels.text),
          ),
    );
    if (!mounted) return;
    setState(() => _busy = false);
    if (ok) {
      _text.clear();
      ref.invalidate(
        backlogProvider(widget.projectId),
      ); // the `backlog.updated` event does the same; this covers a missed one
      _focus.requestFocus();
    }
  }

  @override
  Widget build(BuildContext context) {
    final pid = widget.projectId;
    final async = ref.watch(backlogProvider(pid));
    final b = async.value;
    final pvs = projectPurrvisors(
      ref.watch(agentsProvider).value ?? const <Agent>[],
      pid,
    );
    Widget header(String t, int n) => Padding(
      padding: const EdgeInsets.only(top: 14, bottom: 2),
      child: Text(
        '$t · $n',
        style: const TextStyle(
          color: C.dim,
          fontSize: 12,
          fontWeight: FontWeight.w600,
        ),
      ),
    );
    return ListView(
          padding: const EdgeInsets.all(16),
          children: [
            Align(
              alignment: Alignment.topLeft,
              child: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 760),
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(
              b == null
                  ? 'Shared by every Purrvisor of this project. Capturing never interrupts anyone; Claim is always your choice.'
                  : '${readyCount(b)} ready to claim. Capturing never interrupts anyone; Claim is always your choice.',
              key: const ValueKey('backlog-status'),
              style: const TextStyle(color: C.dim, fontSize: 12.5),
            ),
            const SizedBox(height: 10),
            Row(
              children: [
                Expanded(
                  child: TextField(
                    key: const ValueKey('backlog-capture'),
                    controller: _text,
                    focusNode: _focus,
                    textInputAction: TextInputAction.done,
                    decoration: const InputDecoration(
                      hintText: 'Capture an item, Enter adds it',
                      isDense: true,
                    ),
                    onSubmitted: (_) => _add(),
                  ),
                ),
                TinyIcon(
                  Icons.tune,
                  'Intent, priority, labels, addressee',
                  () => setState(() => _more = !_more),
                  size: 18,
                ),
                FilledButton(
                  key: const ValueKey('backlog-add'),
                  onPressed: _busy ? null : _add,
                  child: const Text('Add'),
                ),
              ],
            ),
            if (_more)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Wrap(
                      spacing: 6,
                      children: [
                        for (final i in workIntents.where((i) => i != 'note'))
                          ChoiceChip(
                            label: Text(intentLabel(i)),
                            selected: _intent == i,
                            onSelected: (_) => setState(() => _intent = i),
                          ),
                      ],
                    ),
                    SizedBox(
                      width: 90,
                      child: TextField(
                        key: const ValueKey('backlog-priority'),
                        controller: _prio,
                        keyboardType: TextInputType.number,
                        decoration: const InputDecoration(
                          labelText: 'Priority',
                          isDense: true,
                        ),
                      ),
                    ),
                    SizedBox(
                      width: 180,
                      child: TextField(
                        key: const ValueKey('backlog-labels'),
                        controller: _labels,
                        decoration: const InputDecoration(
                          labelText: 'Labels, comma separated',
                          isDense: true,
                        ),
                      ),
                    ),
                    AddresseePicker(
                      key: const ValueKey('backlog-assignee'),
                      value: _assignee,
                      purrvisors: pvs,
                      onChanged: (v) => setState(() => _assignee = v),
                    ),
                  ],
                ),
              ),
                ]),
              ),
            ),
            if (b == null)
              Padding(
                padding: const EdgeInsets.only(top: 48),
                child: Center(
                  child: async.hasError
                      ? Text(
                          '${async.error}',
                          style: const TextStyle(color: C.bad),
                        )
                      : const CircularProgressIndicator(),
                ),
              )
            else
              ..._sections(b, pvs, header),
          ],
    );
  }

  List<Widget> _sections(
    Backlog b,
    List<Agent> pvs,
    Widget Function(String, int) header,
  ) {
    final sec = backlogSections(b);
    if (sec.isEmpty) {
      return const [
        Padding(
          padding: EdgeInsets.only(top: 48),
          child: Center(
            child: Text(
              'The backlog is empty.\nCapture the first item above.',
              textAlign: TextAlign.center,
              style: TextStyle(color: C.dim, height: 1.5),
            ),
          ),
        ),
      ];
    }
    return [
      const SizedBox(height: 12),
      BacklogBoard(b, pvs),
      if (sec.finished.any((i) => i.status == 'cancelled')) ...[
        header('Withdrawn', sec.finished.where((i) => i.status == 'cancelled').length),
        for (final i in sec.finished.where((i) => i.status == 'cancelled')) BacklogRow(i, b, pvs),
      ],
    ];
  }
}

/// "Anyone" or one Purrvisor of the project. A value that is not in the list (an archived addressee) is kept visible.
class AddresseePicker extends StatelessWidget {
  final String value;
  final List<Agent> purrvisors;
  final ValueChanged<String> onChanged;
  const AddresseePicker({
    super.key,
    required this.value,
    required this.purrvisors,
    required this.onChanged,
  });
  @override
  Widget build(BuildContext context) => DropdownButton<String>(
    value: value,
    isDense: true,
    underline: const SizedBox(),
    items: [
      const DropdownMenuItem(value: '', child: Text('For: Anyone')),
      for (final a in purrvisors)
        DropdownMenuItem(value: a.id, child: Text('For: ${a.name}')),
      if (value.isNotEmpty && !purrvisors.any((a) => a.id == value))
        DropdownMenuItem(
          value: value,
          child: const Text('For: another Purrvisor'),
        ),
    ],
    onChanged: (v) => onChanged(v ?? ''),
  );
}
