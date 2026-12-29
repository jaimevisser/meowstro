import 'package:meowstro/models/json.dart';

class TaskInfo {
  final String id, agentId, name, command, cwd, state, agentName;
  final int? exitCode;
  final int startedAt, endedAt;
  /// Heavy tasks are the ones the node counts against heavy_slots (task_start heavy, or a check command).
  final bool heavy;
  /// 1-based place in the start order; only set while queued.
  final int? queuePosition;
  const TaskInfo({
    required this.id,
    this.agentId = '',
    this.name = '',
    this.command = '',
    this.cwd = '',
    this.state = 'running',
    this.exitCode,
    this.startedAt = 0,
    this.endedAt = 0,
    this.heavy = false,
    this.queuePosition,
    this.agentName = '',
  });
  bool get running => state == 'running';
  bool get queued => state == 'queued';
  /// A task that is still going (running or waiting for a heavy slot): Kill or Cancel applies.
  bool get active => running || queued;
  factory TaskInfo.fromJson(Json j) => TaskInfo(
        id: jStr(j['id']),
        agentId: jStr(j['agent_id']),
        name: jStr(j['name']),
        command: jStr(j['command']),
        cwd: jStr(j['cwd']),
        state: jStr(j['state'], 'running'),
        exitCode: j['exit_code'] == null ? null : jInt(j['exit_code']),
        startedAt: jInt(j['started_at']),
        endedAt: jInt(j['ended_at']),
        heavy: j['heavy'] == true,
        queuePosition: j['queue_position'] == null ? null : jInt(j['queue_position']),
        agentName: jStr(j['agent_name']),
      );
}

/// GET /node/task-slots: the heavy slot limit and how many heavy tasks run or wait.
class TaskSlots {
  final int heavySlots, running, queued;
  const TaskSlots({this.heavySlots = 0, this.running = 0, this.queued = 0});
  factory TaskSlots.fromJson(Json j) => TaskSlots(heavySlots: jInt(j['heavy_slots']), running: jInt(j['running']), queued: jInt(j['queued']));
}

/// GET/PUT /settings/task-limits: the node-local heavy slot count (1..64).
class TaskLimits {
  final int heavySlots;
  const TaskLimits({this.heavySlots = 1});
  factory TaskLimits.fromJson(Json j) => TaskLimits(heavySlots: jInt(j['heavy_slots'], 1));
  Json toJson() => {'heavy_slots': heavySlots};
}
