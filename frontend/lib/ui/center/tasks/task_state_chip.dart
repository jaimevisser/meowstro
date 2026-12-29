import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/theme.dart';

/// The state of a task whose outcome is unknown: a bordered warn chip, so it reads differently from a plain failure.
class TaskStateChip extends StatelessWidget {
  final TaskInfo task;
  const TaskStateChip(this.task, {super.key});

  @override
  Widget build(BuildContext context) {
    return Container(
      key: ValueKey('task-state-${task.id}'),
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(color: C.warn.withValues(alpha: 0.12), border: Border.all(color: C.warn), borderRadius: BorderRadius.circular(12)),
      child: const Row(mainAxisSize: MainAxisSize.min, children: [
        Icon(Icons.help_outline, size: 12, color: C.warn),
        SizedBox(width: 4),
        Text('outcome unknown', style: TextStyle(color: C.warn, fontSize: 12, fontWeight: FontWeight.w600)),
      ]),
    );
  }
}
