import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/changes_logic.dart';

const f = FileChange('a.go', 'modified', 1, 0);
const u = FileChange('new.go', 'untracked', 4, 0);

void main() {
  test('nothing to review only when the net list and both groups are empty', () {
    expect(nothingToReviewSet(const ChangeSet()), isTrue);
    expect(nothingToReviewSet(const ChangeSet(files: [f])), isFalse);
    expect(nothingToReviewSet(const ChangeSet(committed: [f])), isFalse);
    expect(nothingToReviewSet(const ChangeSet(uncommitted: [u])), isFalse);
    expect(nothingToReviewText, 'Nothing to review');
  });

  test('before the list loads the agent summary (net count) decides', () {
    expect(nothingToReview(null), isFalse);
    expect(nothingToReview(Agent(id: 'k', name: 'K', changes: const Changes(0))), isTrue);
    expect(nothingToReview(Agent(id: 'k', name: 'K', changes: const Changes(2))), isFalse);
  });

  test('Commit enabled only with uncommitted files (untracked count)', () {
    expect(canCommit(const ChangeSet(files: [f], committed: [f])), isFalse);
    expect(canCommit(const ChangeSet(files: [u], uncommitted: [u])), isTrue);
    expect(canCommit(const ChangeSet()), isFalse);
  });

  test('older backend without layers: Commit follows the net list', () {
    expect(canCommit(const ChangeSet(files: [f])), isTrue);
    expect(canCommit(const ChangeSet()), isFalse);
  });

  test('Merge is enabled from the net list', () {
    expect(canMerge(const ChangeSet(files: [f])), isTrue);
    expect(canMerge(const ChangeSet(committed: [f])), isFalse);
  });

  test('merge hint only when uncommitted changes exist, with the count', () {
    expect(mergeHint(const ChangeSet(files: [f], committed: [f])), isNull);
    expect(mergeHint(const ChangeSet(files: [u], uncommitted: [u])), 'Merge also commits 1 uncommitted file.');
    expect(mergeHint(const ChangeSet(files: [u, f], uncommitted: [u, f])), 'Merge also commits 2 uncommitted files.');
  });

  test('commit toast: Committed, or a quiet Nothing to commit on a clean worktree', () {
    expect(commitToast(committed: true), 'Committed');
    expect(commitToast(committed: false), 'Nothing to commit');
  });

  test('ChangeSet parses both layers and tolerates an older backend without them', () {
    final both = ChangeSet.fromJson({
      'files': [{'path': 'a.go', 'status': 'modified', 'added': 1, 'removed': 0}],
      'uncommitted': [{'path': 'a.go', 'status': 'modified', 'added': 1, 'removed': 0}],
      'committed': [],
    });
    expect(both.hasGroups, isTrue);
    expect(both.uncommittedFiles.single.path, 'a.go');
    expect(both.committedFiles, isEmpty);

    final old = ChangeSet.fromJson({'files': [{'path': 'b.go', 'status': 'added', 'added': 3, 'removed': 0}]});
    expect(old.hasGroups, isFalse);
    expect(old.files.single.path, 'b.go');
    expect(old.uncommittedFiles, isEmpty);

    expect(ChangeSet.fromJson({}).files, isEmpty);
    expect(ChangeSet.fromJson({}).hasGroups, isFalse);
  });

  test('file counts read naturally', () {
    expect(fileCount(1), '1 file');
    expect(fileCount(0), '0 files');
    expect(fileCount(2), '2 files');
  });
}
