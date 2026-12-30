import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/task_logic.dart';
import 'package:meowstro/ui/center/tasks/placed_task_lines.dart';
import 'package:meowstro/ui/center/tasks/task_state_chip.dart';
import 'package:meowstro/ui/center/tasks/task_view.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// The cat's background tasks (task_start): each one expands into its output, with Kill while it runs and input for a running task.
class TasksTab extends ConsumerStatefulWidget {
  final Agent agent;
  const TasksTab(this.agent, {super.key});
  @override
  ConsumerState<TasksTab> createState() => _TasksTabState();
}

class _TasksTabState extends ConsumerState<TasksTab> {
  String? _open;
  @override
  Widget build(BuildContext context) {
    final tasks = ref.watch(tasksProvider(widget.agent.id)).value ?? const <TaskInfo>[];
    if (tasks.isEmpty) {
      return const Center(
        child: Padding(
          padding: EdgeInsets.all(24),
          child: Text('No background tasks. When this cat starts a long command with task_start, it shows here while it runs and keeps its output after it exits.', textAlign: TextAlign.center, style: TextStyle(color: C.dim, height: 1.5)),
        ),
      );
    }
    // newest first: the latest task is on top, so a new one needs no scrolling
    return ListView(padding: const EdgeInsets.all(16), children: [
      Center(
        child: ConstrainedBox(constraints: const BoxConstraints(maxWidth: 760), child: Column(children: [for (final t in tasks.reversed) _taskCard(t)])),
      ),
    ]);
  }

  /// Retry a placed task whose outcome is unknown or that failed. The node answers the replacement task (an existing one
  /// on a repeat), and a 409 its sentence. The tab can be gone by the time the answer comes: nothing touches the widget
  /// or `ref` after the await unless it is still mounted, and the cat id is taken before the await.
  Future<void> _retry(TaskInfo t) async {
    final agentId = widget.agent.id;
    final api = ref.read(apiProvider);
    try {
      final next = await api.retryTask(t.id);
      if (!mounted) return;
      ref.invalidate(tasksProvider(agentId));
      toast(context, retryResultText(next));
    } on ApiException catch (e) {
      if (mounted) toast(context, e.message, error: true);
    }
  }

  Widget _taskCard(TaskInfo t) {
    final open = _open == t.id;
    final (icon, color) = t.running
        ? (Icons.circle, C.blue)
        : t.queued
            ? (Icons.schedule, C.dim)
            : t.unknown
                ? (Icons.help_outline, C.warn)
                : t.exitCode == 0
                    ? (Icons.check, C.ok)
                    : (Icons.close, C.bad);
    return Container(
      key: ValueKey('task-${t.id}'),
      margin: const EdgeInsets.symmetric(vertical: 6),
      decoration: BoxDecoration(color: C.panel, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        InkWell(
          borderRadius: BorderRadius.circular(10),
          onTap: () => setState(() => _open = open ? null : t.id),
          child: Padding(
            padding: const EdgeInsets.all(12),
            child: Row(children: [
              Icon(icon, size: 10, color: color),
              const SizedBox(width: 10),
              Expanded(
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(t.name.isEmpty ? t.command : t.name, style: const TextStyle(fontWeight: FontWeight.w600)),
                  if (t.name.isNotEmpty) Text(t.command, maxLines: 1, overflow: TextOverflow.ellipsis, style: mono.copyWith(fontSize: 11, color: C.dim)),
                  PlacedTaskLines(t),
                ]),
              ),
              if (t.unknown)
                TaskStateChip(t)
              else
                Text(taskStateText(t), key: ValueKey('task-state-${t.id}'), style: const TextStyle(color: C.dim, fontSize: 12)),
              if (t.active)
                Padding(
                  padding: const EdgeInsets.only(left: 8),
                  child: OutlinedButton(
                    key: ValueKey('task-stop-${t.id}'),
                    onPressed: () => guarded(context, () => ref.read(apiProvider).taskStop(t.id), ok: t.queued ? 'Cancel requested' : 'Stop requested'),
                    child: Text(taskStopLabel(t)),
                  ),
                ),
              if (t.canRetry)
                Padding(
                  padding: const EdgeInsets.only(left: 8),
                  child: FilledButton(
                    key: ValueKey('task-retry-${t.id}'),
                    onPressed: () => _retry(t),
                    child: const Text('Retry'),
                  ),
                ),
              Icon(open ? Icons.expand_less : Icons.expand_more, size: 18, color: C.dim),
            ]),
          ),
        ),
        if (open) SizedBox(height: 360, child: TaskOutputView(t.id, allowInput: t.running)),
      ]),
    );
  }
}
