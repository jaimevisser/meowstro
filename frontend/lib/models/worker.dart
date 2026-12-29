import 'package:meowstro/models/json.dart';

/// GET/PUT /settings/worker: this node's opt-in to run jobs of paired nodes (docs/api.md "Worker settings").
/// `heavySlots` is the node-wide heavy slot count (the same value as the heavy slots field, not a second limit).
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
  Json toJson() => {'enabled': enabled, 'projects': projects, 'heavy_slots': heavySlots};
  WorkerSettings copyWith({bool? enabled, List<String>? projects, int? heavySlots}) =>
      WorkerSettings(enabled: enabled ?? this.enabled, projects: projects ?? this.projects, heavySlots: heavySlots ?? this.heavySlots);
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
