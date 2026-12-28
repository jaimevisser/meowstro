import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/changes_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/feed_card.dart';
import 'package:meowstro/ui/right/diff_pane.dart';

class FakeApi extends ApiClient {
  FakeApi({this.nothing = false, this.set = const ChangeSet(), this.committedAnswer = true}) : super('http://127.0.0.1:1', 'x');
  final bool nothing;
  final bool committedAnswer;
  final ChangeSet set;
  int merges = 0;
  int commits = 0;
  /// (path, layer) of every diff requested.
  final List<(String, String)> diffCalls = [];
  @override
  Future<ChangeSet> changes(String id) async => set;
  @override
  Future<DiffResult> diffResult(String id, {String? path, String layer = 'all'}) async {
    diffCalls.add((path ?? '', layer));
    return const DiffResult('+x\n');
  }

  @override
  Future<bool> commit(String id, {String? message}) async {
    commits++;
    return committedAnswer;
  }

  @override
  Future<MergeResult> merge(String id, {String? strategy}) async {
    merges++;
    return MergeResult(merged: !nothing, nothingToMerge: nothing);
  }
}

const f = FileChange('a.go', 'modified', 1, 0);
const u = FileChange('new.go', 'untracked', 4, 0);
const c = FileChange('b.go', 'modified', 2, 1);

Agent agent(int files) => Agent(id: 'k', name: 'Kit', changes: Changes(files));

Future<FakeApi> pane(WidgetTester t, Agent a, FakeApi api) async {
  t.view.physicalSize = const Size(900, 900);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(ProviderScope(
    overrides: [apiProvider.overrideWithValue(api), agentsProvider.overrideWith((_) => [a])],
    child: const MaterialApp(home: Scaffold(body: DiffPane('k'))),
  ));
  await t.pumpAndSettle();
  return api;
}

Finder commitButton() => find.widgetWithText(FilledButton, 'Commit');
Finder mergeButton() => find.widgetWithText(OutlinedButton, 'Merge');

void main() {
  testWidgets('nothing in the net list nor in either group: empty state, no buttons', (t) async {
    await pane(t, agent(0), FakeApi());
    expect(find.text(nothingToReviewText), findsOneWidget);
    expect(find.text('Merge'), findsNothing);
    expect(find.text('Commit'), findsNothing);
  });

  testWidgets('groups keep the pane out of the empty state even when the net list is empty', (t) async {
    await pane(t, agent(0), FakeApi(set: const ChangeSet(committed: [c])));
    expect(find.byKey(const ValueKey('nothing-to-review')), findsNothing);
    expect(find.text('Committed, not merged · 1 file'), findsOneWidget);
  });

  testWidgets('groups show file counts; All is selected and shows a hint, not the whole diff', (t) async {
    final api = await pane(t, agent(3), FakeApi(set: const ChangeSet(files: [f, u, c], uncommitted: [u], committed: [c])));
    expect(find.text('All changes (3 files)'), findsOneWidget);
    expect(find.text('Uncommitted · 1 file'), findsOneWidget);
    expect(find.text('Committed, not merged · 1 file'), findsOneWidget);
    expect(find.byKey(const ValueKey('select-file-hint')), findsOneWidget);
    expect(api.diffCalls, isEmpty);
  });

  testWidgets('clicking a file in a group shows only that layer; clicking All shows the net diff', (t) async {
    final api = await pane(t, agent(3), FakeApi(set: const ChangeSet(files: [f, u, c], uncommitted: [u], committed: [c])));
    await t.tap(find.byKey(const ValueKey('file-committed-b.go')));
    await t.pumpAndSettle();
    expect(api.diffCalls.last, ('b.go', 'committed'));
    await t.tap(find.byKey(const ValueKey('file-uncommitted-new.go')));
    await t.pumpAndSettle();
    expect(api.diffCalls.last, ('new.go', 'uncommitted'));
    final before = api.diffCalls.length;
    await t.tap(find.byKey(const ValueKey('changes-all')));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('select-file-hint')), findsOneWidget);
    expect(api.diffCalls.length, before);
  });

  testWidgets('a clicked file in All (the net list) asks for the net layer', (t) async {
    final api = await pane(t, agent(1), FakeApi(set: const ChangeSet(files: [f])));
    expect(find.text('All files (1)'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('file-all-a.go')));
    await t.pumpAndSettle();
    expect(api.diffCalls.last, ('a.go', 'all'));
  });

  testWidgets('Commit is enabled only with uncommitted changes, untracked included', (t) async {
    await pane(t, agent(1), FakeApi(set: const ChangeSet(files: [c], committed: [c])));
    expect(isEnabled(commitButton(), t), isFalse);
    expect(isEnabled(mergeButton(), t), isTrue);
  });

  testWidgets('Commit is enabled for an untracked file alone', (t) async {
    await pane(t, agent(1), FakeApi(set: const ChangeSet(files: [u], uncommitted: [u])));
    expect(isEnabled(commitButton(), t), isTrue);
  });

  testWidgets('a commit toasts Committed and refreshes', (t) async {
    final api = await pane(t, agent(1), FakeApi(set: const ChangeSet(files: [u], uncommitted: [u])));
    await t.tap(commitButton());
    await t.pumpAndSettle();
    await t.enterText(find.byType(TextField), 'msg');
    await t.tap(find.widgetWithText(FilledButton, 'Commit').last);
    await t.pumpAndSettle();
    expect(api.commits, 1);
    expect(find.text('Committed'), findsOneWidget);
    expect(find.text('Nothing to commit'), findsNothing);
  });

  testWidgets('a commit that answers committed:false toasts a quiet Nothing to commit, not Committed', (t) async {
    final api = await pane(t, agent(1), FakeApi(set: const ChangeSet(files: [u], uncommitted: [u]), committedAnswer: false));
    await t.tap(commitButton());
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Commit').last);
    await t.pumpAndSettle();
    expect(api.commits, 1);
    expect(find.text('Nothing to commit'), findsOneWidget);
    expect(find.text('Committed'), findsNothing);
    expect(find.textContaining('Exception'), findsNothing);
  });

  testWidgets('Merge discloses that it commits uncommitted changes, only when there are some', (t) async {
    await pane(t, agent(1), FakeApi(set: const ChangeSet(files: [u], uncommitted: [u])));
    expect(find.byKey(const ValueKey('merge-hint')), findsOneWidget);
    expect(find.text('Merge also commits 1 uncommitted file.'), findsOneWidget);
  });

  testWidgets('no merge hint without uncommitted changes', (t) async {
    await pane(t, agent(1), FakeApi(set: const ChangeSet(files: [c], committed: [c])));
    expect(find.byKey(const ValueKey('merge-hint')), findsNothing);
    expect(isEnabled(mergeButton(), t), isTrue);
  });

  testWidgets('merge answering nothing_to_merge shows a quiet note, not an error', (t) async {
    final api = await pane(t, agent(1), FakeApi(nothing: true, set: const ChangeSet(files: [f], committed: [f])));
    await t.tap(find.text('Merge'));
    await t.pump();
    expect(api.merges, 1);
    expect(find.text('Nothing to merge'), findsOneWidget);
    expect(find.textContaining('Exception'), findsNothing);
  });

  testWidgets('older backend (no layers): one list as before, Commit follows the net list', (t) async {
    final api = await pane(t, agent(1), FakeApi(set: const ChangeSet(files: [f])));
    expect(find.text('All files (1)'), findsOneWidget);
    expect(find.textContaining('Uncommitted'), findsNothing);
    expect(find.textContaining('Committed, not merged'), findsNothing);
    expect(isEnabled(commitButton(), t), isTrue);
    await t.tap(find.byKey(const ValueKey('file-all-a.go')));
    await t.pumpAndSettle();
    expect(api.diffCalls.last, ('a.go', 'all'));
  });

  Future<void> card(WidgetTester t, Agent a, {String diffRef = 'main..feat', ChangeSet set = const ChangeSet()}) async {
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(FakeApi(set: set)), agentsProvider.overrideWith((_) => [a])],
      child: MaterialApp(home: Scaffold(body: FeedCard(FeedItem(id: 'f1', agentId: 'k', kind: 'approval', title: 'Review', diffRef: diffRef)))),
    ));
    await t.pumpAndSettle();
  }

  testWidgets('review Hairball whose work is merged shows the empty state instead of buttons', (t) async {
    await card(t, agent(0));
    expect(find.byKey(const ValueKey('nothing-to-review')), findsOneWidget);
    expect(find.text('Approve'), findsNothing);
    expect(find.text('View diff'), findsNothing);
    expect(find.text('Dismiss'), findsOneWidget);
  });

  testWidgets('review Hairball with changes keeps Approve and View diff; non-diff cards are untouched', (t) async {
    await card(t, agent(2), set: const ChangeSet(files: [f]));
    expect(find.text('Approve'), findsOneWidget);
    expect(find.text('View diff'), findsOneWidget);
    await card(t, agent(0), diffRef: '');
    expect(find.text('Approve'), findsOneWidget);
    expect(find.byKey(const ValueKey('nothing-to-review')), findsNothing);
  });

  test('MergeResult tolerates older responses', () {
    expect(MergeResult.fromBody({'merged': true}).nothingToMerge, isFalse);
    expect(MergeResult.fromBody({'merged': true}).merged, isTrue);
    expect(MergeResult.fromBody(null).merged, isTrue);
    final n = MergeResult.fromBody({'merged': false, 'nothing_to_merge': true});
    expect((n.merged, n.nothingToMerge), (false, true));
  });
}

/// Whether a button is enabled (its onPressed is set).
bool isEnabled(Finder button, WidgetTester t) {
  final w = t.widget(button);
  if (w is FilledButton) return w.onPressed != null;
  if (w is OutlinedButton) return w.onPressed != null;
  throw StateError('not a button: $w');
}
