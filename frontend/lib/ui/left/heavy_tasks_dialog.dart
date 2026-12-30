import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/task_logic.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/left/heavy_slots_form.dart';
import 'package:meowstro/ui/left/worker_settings_form.dart';
import 'package:meowstro/ui/theme.dart';

/// The node-wide heavy queue: the heavy tasks running now, then the ones waiting for a slot (Cancel on those), and the
/// heavy slot count. Live through `task.updated` (see `ui/home.dart`).
class HeavyTasksDialog extends ConsumerWidget {
  const HeavyTasksDialog({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final tasks = ref.watch(nodeTasksProvider);
    final slots = ref.watch(taskSlotsProvider).value;
    return AlertDialog(
      key: const ValueKey('heavy-tasks-dialog'),
      title: const Text('Heavy tasks'),
      content: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 460), // narrower screens: the dialog shrinks to fit
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            if (slots != null) Text(taskSlotsText(slots), style: const TextStyle(color: C.dim, fontSize: 12)),
            const SizedBox(height: 10),
            tasks.when(
              loading: () => const Padding(padding: EdgeInsets.all(16), child: Center(child: CircularProgressIndicator(strokeWidth: 2))),
              error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
              data: (all) {
                final heavy = heavyQueue(all);
                if (heavy.isEmpty) return const Text('No heavy tasks running or waiting.', key: ValueKey('heavy-tasks-empty'));
                return Column(mainAxisSize: MainAxisSize.min, children: [for (final t in heavy) _HeavyRow(t)]);
              },
            ),
            const SizedBox(height: 16),
            const Divider(height: 1),
            const SizedBox(height: 12),
            const HeavySlotsForm(),
            const SizedBox(height: 16),
            const Divider(height: 1),
            const SizedBox(height: 12),
            const WorkerSettingsForm(),
          ]),
        ),
      ),
      actions: [TextButton(onPressed: () => Navigator.pop(context), child: const Text('Close'))],
    );
  }
}

class _HeavyRow extends ConsumerWidget {
  final TaskInfo task;
  const _HeavyRow(this.task);

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final t = task;
    return Padding(
      key: ValueKey('heavy-row-${t.id}'),
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Row(children: [
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(t.name.isEmpty ? t.command : t.name, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.w600)),
            Text(t.agentName, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim, fontSize: 11)),
          ]),
        ),
        const SizedBox(width: 8),
        // a Wrap, so the state and Cancel move under each other on a phone-width dialog instead of overflowing
        Flexible(
          child: Wrap(
            alignment: WrapAlignment.end,
            crossAxisAlignment: WrapCrossAlignment.center,
            spacing: 8,
            runSpacing: 4,
            children: [
              Text(taskStateText(t), style: TextStyle(color: t.running ? C.blue : C.dim, fontSize: 12)),
              if (t.queued)
                OutlinedButton(
                  key: ValueKey('heavy-cancel-${t.id}'),
                  onPressed: () => guarded(context, () => ref.read(apiProvider).taskStop(t.id), ok: 'Cancel requested'),
                  child: const Text('Cancel'),
                ),
            ],
          ),
        ),
      ]),
    );
  }
}
