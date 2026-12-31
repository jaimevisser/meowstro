import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/backlog_logic.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/backlog/backlog_board.dart';
import 'package:meowstro/ui/center/backlog/backlog_detail.dart';
import 'package:meowstro/ui/center/backlog/backlog_row.dart';
import 'package:meowstro/ui/theme.dart';

/// A project's shared backlog as a board; items are added with the + of a column. Nothing here claims or
/// dispatches by itself: Claim is always an explicit press for a chosen Purrvisor.
class BacklogTab extends ConsumerStatefulWidget {
  final String projectId;
  const BacklogTab(this.projectId, {super.key});
  @override
  ConsumerState<BacklogTab> createState() => _BacklogTabState();
}

class _BacklogTabState extends ConsumerState<BacklogTab> {
  /// A card another screen asked for (the work row's "Backlog card" link): open its detail once it is loaded.
  void _openFocused(Backlog? b, List<Agent> pvs) {
    final id = ref.read(backlogFocusProvider);
    if (id.isEmpty || b == null) return;
    final it = b.items.where((i) => i.id == id).firstOrNull;
    ref.read(backlogFocusProvider.notifier).clear();
    if (it == null) return;
    showBacklogDetail(context, item: it, backlog: b, pvs: pvs);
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
    if (ref.watch(backlogFocusProvider).isNotEmpty && b != null) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _openFocused(b, pvs);
      });
    }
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
        Text(
          b == null
              ? 'Shared by every Purrvisor of this project. Capturing never interrupts anyone; Claim is always your choice.'
              : '${readyCount(b)} ready to claim. Capturing never interrupts anyone; Claim is always your choice. Use + on a column to add an item; click a card for details.',
          key: const ValueKey('backlog-status'),
          style: const TextStyle(color: C.dim, fontSize: 12.5),
        ),
        const SizedBox(height: 10),
        if (b == null)
          Padding(
            padding: const EdgeInsets.only(top: 48),
            child: Center(
              child: async.hasError
                  ? Text('${async.error}', style: const TextStyle(color: C.bad))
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
    return [
      const SizedBox(height: 12),
      BacklogBoard(b, pvs),
      if (sec.finished.any((i) => i.status == 'cancelled')) ...[
        header(
          'Withdrawn',
          sec.finished.where((i) => i.status == 'cancelled').length,
        ),
        for (final i in sec.finished.where((i) => i.status == 'cancelled'))
          BacklogRow(i, b, pvs),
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
