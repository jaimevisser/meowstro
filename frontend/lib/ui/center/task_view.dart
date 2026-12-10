import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/models.dart';
import '../../state/connection.dart';
import '../../state/providers.dart';
import '../common/widgets.dart';
import '../theme.dart';

/// Polls GET /tasks/{id}/output?since= and renders plain text (xterm is a later upgrade).
class TaskOutputView extends ConsumerStatefulWidget {
  final String taskId;
  final bool allowInput;
  const TaskOutputView(this.taskId, {super.key, this.allowInput = false});
  @override
  ConsumerState<TaskOutputView> createState() => _TaskOutputViewState();
}

class _TaskOutputViewState extends ConsumerState<TaskOutputView> {
  final _buf = StringBuffer();
  int _since = 0;
  Timer? _timer;
  StreamSubscription<ApiEvent>? _sub;
  bool _busy = false;
  String? _err;
  final _scroll = ScrollController();
  final _input = TextEditingController();

  @override
  void initState() {
    super.initState();
    _poll();
    _timer = Timer.periodic(const Duration(seconds: 2), (_) => _poll());
    _sub = ref.read(eventBusProvider).stream.listen((e) {
      if (e.type == 'task.output') _poll();
    });
  }

  Future<void> _poll() async {
    if (_busy || !mounted) return;
    _busy = true;
    try {
      final (text, next) = await ref.read(apiProvider).taskOutput(widget.taskId, since: _since);
      if (!mounted) return;
      if (text.isNotEmpty || next != _since) {
        setState(() {
          _buf.write(text);
          _since = next;
          _err = null;
        });
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (_scroll.hasClients) _scroll.jumpTo(_scroll.position.maxScrollExtent);
        });
      }
    } catch (e) {
      if (mounted) setState(() => _err = '$e');
    } finally {
      _busy = false;
    }
  }

  @override
  void dispose() {
    _timer?.cancel();
    _sub?.cancel();
    _scroll.dispose();
    _input.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Column(children: [
      Expanded(
        child: Container(
          width: double.infinity,
          color: C.code,
          padding: const EdgeInsets.all(8),
          child: SingleChildScrollView(
            controller: _scroll,
            child: SelectableText(_err != null && _buf.isEmpty ? _err! : _buf.toString(), style: mono.copyWith(fontSize: 11.5, color: _err != null && _buf.isEmpty ? C.bad : const Color(0xFFB7F0C8))),
          ),
        ),
      ),
      if (widget.allowInput)
        Padding(
          padding: const EdgeInsets.all(6),
          child: TextField(
            controller: _input,
            style: mono,
            decoration: const InputDecoration(hintText: 'stdin…'),
            onSubmitted: (v) async {
              _input.clear();
              await guarded(context, () => ref.read(apiProvider).taskInput(widget.taskId, '$v\n'));
            },
          ),
        ),
    ]);
  }
}

Future<void> showTaskDialog(BuildContext context, TaskInfo t) => showDialog<void>(
      context: context,
      builder: (_) => Consumer(
        builder: (context, ref, _) => Dialog(
          child: SizedBox(
            width: 760,
            height: 480,
            child: Column(children: [
              ListTile(
                title: Text('${t.name.isEmpty ? t.command : t.name}  (${t.state}${t.exitCode != null ? ' ${t.exitCode}' : ''})'),
                subtitle: Text(t.command, style: mono.copyWith(fontSize: 11, color: C.dim)),
                trailing: t.running
                    ? OutlinedButton(onPressed: () => guarded(context, () => ref.read(apiProvider).taskStop(t.id), ok: 'Stop requested'), child: const Text('Kill'))
                    : null,
              ),
              Expanded(child: TaskOutputView(t.id, allowInput: t.running)),
            ]),
          ),
        ),
      ),
    );

/// Terminal card body: shows the task directly, or the latest task of an agent.
class TerminalCardBody extends ConsumerWidget {
  final Json data;
  const TerminalCardBody(this.data, {super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final taskId = (data['task_id'] ?? '').toString();
    if (taskId.isNotEmpty) return TaskOutputView(taskId);
    final agentId = (data['agent_id'] ?? '').toString();
    if (agentId.isEmpty) return const Center(child: Text('No agent or task linked', style: TextStyle(color: C.dim)));
    final tasks = ref.watch(tasksProvider(agentId)).value ?? const <TaskInfo>[];
    if (tasks.isEmpty) return const Center(child: Text('No tasks yet', style: TextStyle(color: C.dim)));
    final t = tasks.reduce((a, b) => a.startedAt >= b.startedAt ? a : b);
    return TaskOutputView(t.id, key: ValueKey(t.id));
  }
}
