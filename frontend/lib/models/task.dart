import 'package:meowstro/models/json.dart';

class TaskInfo {
  final String id, agentId, name, command, cwd, state, agentName;
  final int? exitCode;
  final int startedAt, endedAt;
  /// Heavy tasks are the ones the node counts against heavy_slots (task_start heavy, or a check command).
  final bool heavy;
  /// 1-based place in the start order; only set while queued.
  final int? queuePosition;
  /// Placed tasks (docs/api.md "Placed tasks"): the worker that runs it ("" = local), its name, and the snapshot it ran on.
  final String nodeId, nodeName, placement, snapshot, baseHead;
  final int snapshotDirty;
  /// Why a placed task failed, is unknown or is unreachable; display only.
  final String reason;
  /// The task this one replaces (a retry), "" when none.
  final String retryOf;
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
    this.nodeId = '',
    this.nodeName = '',
    this.placement = 'local',
    this.snapshot = '',
    this.baseHead = '',
    this.snapshotDirty = 0,
    this.reason = '',
    this.retryOf = '',
  });
  bool get running => state == 'running';
  bool get queued => state == 'queued';
  bool get failed => state == 'failed';
  /// The outcome could not be learned (a placed task lost its worker after a submit that may have arrived). Never retried by
  /// the node; only the explicit Retry button starts it again.
  bool get unknown => state == 'unknown';
  /// A task that is still going (running or waiting for a heavy slot): Kill or Cancel applies.
  bool get active => running || queued;
  /// Runs on another node (a worker), not on this one.
  bool get placed => nodeId.isNotEmpty;
  /// Retry applies to a placed task whose outcome is unknown or that failed (the node answers 409 otherwise).
  bool get canRetry => placed && (unknown || failed);
  /// A placed task that is running while its worker cannot be reached (the grace period has not passed yet).
  bool get workerUnreachable => placed && running && reason.isNotEmpty;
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
        nodeId: jStr(j['node_id']),
        nodeName: jStr(j['node_name']),
        placement: jStr(j['placement'], 'local'),
        snapshot: jStr(j['snapshot']),
        baseHead: jStr(j['base_head']),
        snapshotDirty: jInt(j['snapshot_dirty']),
        reason: jStr(j['reason']),
        retryOf: jStr(j['retry_of']),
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
