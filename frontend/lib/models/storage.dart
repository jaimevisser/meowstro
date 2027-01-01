import 'package:meowstro/models/json.dart';

/// One part of the node's storage (`GET /storage/usage` categories): db, backups, repos, worktrees, scratch, accounts.
class StorageCategory {
  final String key, path;
  final int bytes;
  const StorageCategory({required this.key, this.path = '', this.bytes = 0});
  factory StorageCategory.fromJson(Json j) => StorageCategory(key: jStr(j['key']), path: jStr(j['path']), bytes: jInt(j['bytes']));
}

/// The node-local clean-up settings (`PUT /storage/settings`).
class StorageSettings {
  /// Pre-migration database backups kept per folder (1..100).
  final int backupsKeep;

  /// Idle hours before a retired cat's merged worktree is removed; 0 = never.
  final int worktreeGraceHours;
  const StorageSettings({this.backupsKeep = 3, this.worktreeGraceHours = 24});
  factory StorageSettings.fromJson(Json j) => StorageSettings(backupsKeep: jInt(j['backups_keep'], 3), worktreeGraceHours: jInt(j['worktree_grace_hours'], 24));
  Json toJson() => {'backups_keep': backupsKeep, 'worktree_grace_hours': worktreeGraceHours};
}

/// One database backup file and what a clean-up does with it.
class BackupFile {
  final String path, reason;
  final int bytes, mtime;
  final bool remove;
  const BackupFile({required this.path, this.reason = '', this.bytes = 0, this.mtime = 0, this.remove = false});
  factory BackupFile.fromJson(Json j) =>
      BackupFile(path: jStr(j['path']), reason: jStr(j['reason']), bytes: jInt(j['bytes']), mtime: jInt(j['mtime']), remove: j['remove'] == true);
}

/// One worktree (or orphan folder) under `<data>/work` and why it stays (`eligible`: a clean-up removes it).
class WorktreeStatus {
  final String path, worktreeId, projectId, agentId, agentName, agentKind, branch, state, reason, detail;
  final int bytes, lastActivity;
  const WorktreeStatus({
    required this.path,
    this.worktreeId = '',
    this.projectId = '',
    this.agentId = '',
    this.agentName = '',
    this.agentKind = '',
    this.branch = '',
    this.state = '',
    required this.reason,
    this.detail = '',
    this.bytes = 0,
    this.lastActivity = 0,
  });
  factory WorktreeStatus.fromJson(Json j) => WorktreeStatus(
    path: jStr(j['path']),
    worktreeId: jStr(j['worktree_id']),
    projectId: jStr(j['project_id']),
    agentId: jStr(j['agent_id']),
    agentName: jStr(j['agent_name']),
    agentKind: jStr(j['agent_kind']),
    branch: jStr(j['branch']),
    state: jStr(j['state']),
    reason: jStr(j['reason']),
    detail: jStr(j['detail']),
    bytes: jInt(j['bytes']),
    lastActivity: jInt(j['last_activity']),
  );
}

/// A worktree a sweep removed.
class RemovedWorktree {
  final String path, agentId, agentName, branch;
  final int bytes;
  const RemovedWorktree({required this.path, this.agentId = '', this.agentName = '', this.branch = '', this.bytes = 0});
  factory RemovedWorktree.fromJson(Json j) => RemovedWorktree(
    path: jStr(j['path']),
    agentId: jStr(j['agent_id']),
    agentName: jStr(j['agent_name']),
    branch: jStr(j['branch']),
    bytes: jInt(j['bytes']),
  );
}

/// One worktree sweep's removals.
class WorktreeSweep {
  final int at, bytesFreed;
  final List<RemovedWorktree> removed;
  const WorktreeSweep({this.at = 0, this.bytesFreed = 0, this.removed = const []});
  factory WorktreeSweep.fromJson(Json j) =>
      WorktreeSweep(at: jInt(j['at']), bytesFreed: jInt(j['bytes_freed']), removed: jList(j['removed'], RemovedWorktree.fromJson));
}

/// `GET /storage/worktrees`: the sweeper's dry run.
class WorktreeReport {
  final int graceHours, checkedAt;
  final List<WorktreeStatus> worktrees;
  final WorktreeSweep? lastSweep;
  const WorktreeReport({this.graceHours = 24, this.checkedAt = 0, this.worktrees = const [], this.lastSweep});
  factory WorktreeReport.fromJson(Json j) => WorktreeReport(
    graceHours: jInt(j['grace_hours'], 24),
    checkedAt: jInt(j['checked_at']),
    worktrees: jList(j['worktrees'], WorktreeStatus.fromJson),
    lastSweep: j['last_sweep'] is Map ? WorktreeSweep.fromJson(jMap(j['last_sweep'])) : null,
  );
}

/// The clean-up preview: every backup with remove/keep, the worktree report, and the bytes a clean-up frees.
class StoragePlan {
  final List<BackupFile> backups;
  final WorktreeReport worktrees;
  final int removeBytes;
  const StoragePlan({this.backups = const [], this.worktrees = const WorktreeReport(), this.removeBytes = 0});
  factory StoragePlan.fromJson(Json j) => StoragePlan(
    backups: jList(j['backups'], BackupFile.fromJson),
    worktrees: WorktreeReport.fromJson(jMap(j['worktrees'])),
    removeBytes: jInt(j['remove_bytes']),
  );
}

/// `GET /storage/usage`.
class StorageUsage {
  final int checkedAt, totalBytes;
  final String dataDir;
  final List<StorageCategory> categories;
  final StorageSettings settings;
  final StoragePlan plan;
  const StorageUsage({
    this.checkedAt = 0,
    this.totalBytes = 0,
    this.dataDir = '',
    this.categories = const [],
    this.settings = const StorageSettings(),
    this.plan = const StoragePlan(),
  });
  factory StorageUsage.fromJson(Json j) => StorageUsage(
    checkedAt: jInt(j['checked_at']),
    totalBytes: jInt(j['total_bytes']),
    dataDir: jStr(j['data_dir']),
    categories: jList(j['categories'], StorageCategory.fromJson),
    settings: StorageSettings.fromJson(jMap(j['settings'])),
    plan: StoragePlan.fromJson(jMap(j['plan'])),
  );
}

/// What a backup prune removed.
class PruneResult {
  final int backups, files, bytes;
  const PruneResult({this.backups = 0, this.files = 0, this.bytes = 0});
  factory PruneResult.fromJson(Json j) => PruneResult(backups: jInt(j['backups']), files: jInt(j['files']), bytes: jInt(j['bytes']));
}

/// `POST /storage/cleanup`.
class StorageCleanup {
  final int at, bytesFreed;
  final PruneResult backups;
  final WorktreeSweep worktrees;
  const StorageCleanup({this.at = 0, this.bytesFreed = 0, this.backups = const PruneResult(), this.worktrees = const WorktreeSweep()});
  factory StorageCleanup.fromJson(Json j) => StorageCleanup(
    at: jInt(j['at']),
    bytesFreed: jInt(j['bytes_freed']),
    backups: PruneResult.fromJson(jMap(j['backups'])),
    worktrees: WorktreeSweep.fromJson(jMap(j['worktrees'])),
  );
}
