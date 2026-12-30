import 'package:meowstro/models/json.dart';

/// GET/PUT /settings/worker: this node's opt-in to run jobs of paired nodes (docs/api.md "Worker settings").
/// `heavySlots` is read-only here: the node-wide limit is the one `/settings/task-limits` owns (it is the same value
/// as the heavy slots field, not a second limit). A PUT that omits `heavy_slots` leaves the limit alone, so the worker
/// form never sends it and cannot write back a stale count.
class WorkerSettings {
  final bool enabled;
  /// Project ids this node lets other nodes run jobs for (they must exist here).
  final List<String> projects;
  final int heavySlots;
  const WorkerSettings({this.enabled = false, this.projects = const [], this.heavySlots = 1});
  factory WorkerSettings.fromJson(Json j) => WorkerSettings(
        enabled: j['enabled'] == true,
        projects: jStrs(j['projects']),
        heavySlots: jInt(j['heavy_slots'], 1),
      );
  /// The PUT body: `enabled` and `projects` only (see the class note on `heavy_slots`).
  Json toJson() => {'enabled': enabled, 'projects': projects};
}

/// `node.capabilities.worker` (in GET /info and GET /nodes): what a node advertises as a worker. Absent = not a worker.
class WorkerCaps {
  final bool enabled;
  final List<String> projects;
  final int slotsFree, queued;
  const WorkerCaps({this.enabled = false, this.projects = const [], this.slotsFree = 0, this.queued = 0});
  factory WorkerCaps.fromJson(Json j) => WorkerCaps(
        enabled: j['enabled'] == true,
        projects: jStrs(j['projects']),
        slotsFree: jInt(j['slots_free']),
        queued: jInt(j['queued']),
      );
}
