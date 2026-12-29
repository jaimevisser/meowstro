import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/task_logic.dart';
import 'package:meowstro/ui/left/heavy_tasks_dialog.dart';
import 'package:meowstro/ui/theme.dart';

/// A quiet line in the litter box: "1/2 heavy running · 3 queued". Click for the node-wide heavy queue and the slot
/// count. Hidden until the node answers (an older node has no slot endpoint).
class HeavyTasksChip extends ConsumerWidget {
  const HeavyTasksChip({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final slots = ref.watch(taskSlotsProvider).value;
    if (slots == null) return const SizedBox.shrink();
    final busy = slots.running > 0 || slots.queued > 0;
    return Align(
      alignment: Alignment.centerLeft,
      child: MouseRegion(
        cursor: SystemMouseCursors.click,
        child: InkWell(
          key: const ValueKey('heavy-tasks-chip'),
          borderRadius: BorderRadius.circular(4),
          onTap: () => showDialog<void>(context: context, builder: (_) => const HeavyTasksDialog()),
          child: Padding(
            padding: const EdgeInsets.symmetric(vertical: 2, horizontal: 2),
            child: Text(taskSlotsText(slots), style: TextStyle(fontSize: 11, color: busy ? C.accent : C.dim)),
          ),
        ),
      ),
    );
  }
}
