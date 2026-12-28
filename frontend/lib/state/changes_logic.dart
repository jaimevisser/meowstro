import 'package:meowstro/models/models.dart';

/// Pure rules of the right pane's changes: groups, which buttons are enabled, the commit race text.
/// Changes are what is left to review: the net list (`files`), plus the uncommitted and committed layers.

const nothingToReviewText = 'Nothing to review';
const uncommittedGroupTitle = 'Uncommitted';
const committedGroupTitle = 'Committed, not merged';

/// Nothing to review only when the net list and both groups are empty. Never "merged": an empty list is not proof of that.
bool nothingToReviewSet(ChangeSet cs) => cs.files.isEmpty && cs.uncommittedFiles.isEmpty && cs.committedFiles.isEmpty;

/// Before the list has loaded: the agent's summary (`Changes.files`, the net count only). Unknown agent counts as "something".
bool nothingToReview(Agent? a) => a != null && a.changes.files == 0;

/// Whether [path] is still in [layer] (`all` = the net list). After a refresh (commit, merge) a selection can vanish.
bool changeInLayer(ChangeSet cs, String path, String layer) {
  final list = switch (layer) {
    'uncommitted' => cs.uncommittedFiles,
    'committed' => cs.committedFiles,
    _ => cs.files,
  };
  return list.any((f) => f.path == path);
}

/// Commit is enabled only with uncommitted changes (untracked count). An older backend has no layers: then the net list decides, as before.
bool canCommit(ChangeSet cs) => cs.hasGroups ? cs.uncommittedFiles.isNotEmpty : cs.files.isNotEmpty;

/// Merge and Open PR work from the net list.
bool canMerge(ChangeSet cs) => cs.files.isNotEmpty;

/// Shown next to Merge while there are uncommitted changes: Merge commits them first. Null when there is nothing to disclose.
String? mergeHint(ChangeSet cs) {
  final n = cs.uncommittedFiles.length;
  if (n == 0) return null;
  return 'Merge also commits $n uncommitted ${n == 1 ? 'file' : 'files'}.';
}

/// Toast after Commit: a clean worktree (a race with another commit) is a quiet note, not "Committed".
String commitToast({required bool committed}) => committed ? 'Committed' : 'Nothing to commit';

String fileCount(int n) => '$n ${n == 1 ? 'file' : 'files'}';
