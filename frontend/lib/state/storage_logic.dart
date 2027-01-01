// Pure rules for Settings → Storage: sizes, category names, why a backup or worktree stays, the clean-up summary.
import 'package:meowstro/models/models.dart';

/// Sizes in decimal units: 850 B, 2.4 KB, 12 MB, 1.3 GB.
String storageBytes(int n) {
  if (n < 1000) return '$n B';
  const units = ['KB', 'MB', 'GB', 'TB'];
  var v = n / 1000;
  var i = 0;
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000;
    i++;
  }
  final s = v >= 10 ? '${v.round()}' : v.toStringAsFixed(1);
  return '${s.endsWith('.0') ? s.substring(0, s.length - 2) : s} ${units[i]}';
}

/// The label of a storage category.
String categoryLabel(String key) => switch (key) {
  'db' => 'Database',
  'backups' => 'Database backups',
  'repos' => 'Project repositories',
  'worktrees' => 'Worktrees',
  'scratch' => 'Scratch folders',
  'accounts' => 'Account homes',
  _ => key,
};

/// Why a backup stays or goes, in plain words.
String backupReason(BackupFile f, int keep) => switch (f.reason) {
  'newest' => 'one of the newest $keep',
  'deploy_pending' => 'backup of a deploy not yet verified, or of the failed last one',
  'older' => 'older than the newest $keep',
  'orphan' => 'leftover -wal/-shm without its backup',
  'companion' => f.remove ? 'goes with its backup' : 'belongs to a kept backup',
  _ => f.reason,
};

/// Why a worktree stays, in plain words (`eligible`: it goes).
String worktreeReason(WorktreeStatus w) => switch (w.reason) {
  'eligible' => 'retired, merged and clean',
  'outside_work' => 'outside the work folder',
  'no_agent' => 'no cat owns it',
  'purrvisor' => "a Purrvisor's worktree",
  'active_cat' => 'the cat is not retired',
  'missing' => 'folder already gone',
  'busy' => 'a task is running',
  'dirty' => 'uncommitted or untracked changes',
  'ignored' => 'ignored files that are not build caches',
  'unmerged' => 'commits not in the default branch',
  'grace' => 'retired recently (grace period)',
  'orphan' => 'folder without a worktree record',
  'error' => 'could not be checked',
  _ => w.reason,
};

/// A worktree a clean-up removes now.
bool worktreeGoes(WorktreeReport r, WorktreeStatus w) => r.graceHours > 0 && w.reason == 'eligible';

/// Backups (main files, not companions) that a clean-up removes.
List<BackupFile> backupsToRemove(StoragePlan p) => p.backups.where((f) => f.remove && f.reason != 'companion').toList();

/// Worktrees that a clean-up removes.
List<WorktreeStatus> worktreesToRemove(StoragePlan p) => p.worktrees.worktrees.where((w) => worktreeGoes(p.worktrees, w)).toList();

/// The confirm dialog's text.
String cleanupConfirmText(StoragePlan p) {
  final b = backupsToRemove(p).length, w = worktreesToRemove(p).length;
  final parts = [if (b > 0) '$b old database backup${b == 1 ? '' : 's'}', if (w > 0) '$w retired worktree${w == 1 ? '' : 's'}'];
  return 'This removes ${parts.isEmpty ? 'nothing' : parts.join(' and ')} (${storageBytes(p.removeBytes)}). '
      'Each item is checked again first; a worktree that changed since this preview stays. Branches are kept.';
}

/// The line after a clean-up.
String cleanupDoneText(StorageCleanup c) {
  final b = c.backups.backups, w = c.worktrees.removed.length;
  if (c.backups.files == 0 && w == 0) return 'Nothing to clean up.';
  return 'Freed ${storageBytes(c.bytesFreed)}: $b backup${b == 1 ? '' : 's'}, $w worktree${w == 1 ? '' : 's'}.';
}

/// Validation of the settings form; null = ok.
String? storageSettingsError(String keep, String grace) {
  final k = int.tryParse(keep.trim()), g = int.tryParse(grace.trim());
  if (k == null || k < 1 || k > 100) return 'Backups to keep must be a whole number from 1 to 100.';
  if (g == null || g < 0 || g > 8760) return 'Grace period must be a whole number of hours from 0 to 8760.';
  return null;
}
