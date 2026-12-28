import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/changes_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/feed_card.dart';
import 'package:meowstro/ui/common/split_pane.dart';
import 'package:meowstro/ui/right/diff_pane.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// A fake backend whose change set moves like git does: Commit turns the uncommitted files into committed ones.
class LayerApi extends ApiClient {
  LayerApi(this.set) : super('http://127.0.0.1:1', 'x');
  ChangeSet set;
  int commits = 0;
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
    set = ChangeSet(files: set.files, uncommitted: const [], committed: [...set.committedFiles, ...set.uncommittedFiles]);
    return true;
  }
}

const _new = FileChange('new.go', 'untracked', 4, 0);
const _b = FileChange('b.go', 'modified', 2, 1);
// the A→B→A case: the net diff is empty, but a commit (A→B) and a local edit (B→A) leave both layers non-empty
final _abaSet = ChangeSet(files: const [], uncommitted: const [_new], committed: const [_b]);
const _emptySummary = Agent(id: 'k', name: 'Kit', changes: Changes(0));

Agent _agent(int files) => Agent(id: 'k', name: 'Kit', changes: Changes(files));

/// The right pane laid out the way Home lays it out: left, centre and the right pane of [SplitPane], at [width].
Future<void> _split(WidgetTester t, LayerApi api, {required double width, required List<Agent> agents}) async {
  t.view.physicalSize = Size(width, 800);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      agentsProvider.overrideWith((_) => agents),
      feedProvider.overrideWith((_) => <FeedItem>[]),
    ],
    child: MaterialApp(
      home: Scaffold(body: SplitPane(left: const SizedBox.shrink(), center: const SizedBox.shrink(), right: const DiffPane('k'))),
    ),
  ));
  await t.pumpAndSettle();
}

Future<void> _card(WidgetTester t, LayerApi api, Agent a) async {
  t.view.physicalSize = const Size(900, 900);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(ProviderScope(
    overrides: [apiProvider.overrideWithValue(api), agentsProvider.overrideWith((_) => [a])],
    child: MaterialApp(home: Scaffold(body: FeedCard(FeedItem(id: 'f1', agentId: 'k', kind: 'approval', title: 'Review', diffRef: 'main..feat')))),
  ));
  await t.pumpAndSettle();
}

void main() {
  group('layer helpers', () {
    test('changeInLayer looks in the named layer only', () {
      expect(changeInLayer(_abaSet, 'new.go', 'uncommitted'), isTrue);
      expect(changeInLayer(_abaSet, 'new.go', 'committed'), isFalse);
      expect(changeInLayer(_abaSet, 'new.go', 'all'), isFalse);
      expect(changeInLayer(_abaSet, 'b.go', 'committed'), isTrue);
    });

    test('A→B→A: the net list is empty but the review is not', () {
      expect(_abaSet.files, isEmpty);
      expect(nothingToReviewSet(_abaSet), isFalse);
      expect(nothingToReviewSet(const ChangeSet()), isTrue);
    });
  });

  group('rightPaneAgentProvider', () {
    Future<ProviderContainer> container(LayerApi api, Agent a) async {
      SharedPreferences.setMockInitialValues({});
      final c = ProviderContainer(overrides: [
        apiProvider.overrideWithValue(api),
        agentsProvider.overrideWith((_) => [a]),
        feedProvider.overrideWith((_) => <FeedItem>[]),
      ]);
      addTearDown(c.dispose);
      c.read(selectionProvider.notifier).go(AppView.agent, id: 'k');
      c.listen(rightPaneAgentProvider, (_, _) {});
      await Future<void>.delayed(const Duration(milliseconds: 50));
      return c;
    }

    test('A→B→A opens the pane even though the net summary says 0 files', () async {
      final c = await container(LayerApi(_abaSet), _emptySummary);
      expect(c.read(rightPaneAgentProvider), 'k');
    });

    test('nothing in any layer keeps the pane closed', () async {
      final c = await container(LayerApi(const ChangeSet()), _emptySummary);
      expect(c.read(rightPaneAgentProvider), isNull);
    });

    test('before the change set loads, the net summary decides', () async {
      final api = LayerApi(const ChangeSet());
      SharedPreferences.setMockInitialValues({});
      final c = ProviderContainer(overrides: [
        apiProvider.overrideWithValue(api),
        agentsProvider.overrideWith((_) => [_agent(2)]),
        feedProvider.overrideWith((_) => <FeedItem>[]),
      ]);
      addTearDown(c.dispose);
      c.read(selectionProvider.notifier).go(AppView.agent, id: 'k');
      expect(c.read(rightPaneAgentProvider), 'k');
    });
  });

  group('feed card (Hairball)', () {
    testWidgets('A→B→A: no "Nothing to review", View diff stays, Approve is off (net is empty)', (t) async {
      await _card(t, LayerApi(_abaSet), _emptySummary);
      expect(find.byKey(const ValueKey('nothing-to-review')), findsNothing);
      expect(find.text('View diff'), findsOneWidget);
      expect(find.text('Approve'), findsNothing);
      expect(find.text('Dismiss'), findsOneWidget);
    });

    testWidgets('every layer empty: the review says Nothing to review and offers no View diff', (t) async {
      await _card(t, LayerApi(const ChangeSet()), _emptySummary);
      expect(find.byKey(const ValueKey('nothing-to-review')), findsOneWidget);
      expect(find.text('View diff'), findsNothing);
    });
  });

  group('selection after a refresh', () {
    for (final width in [820.0, 1440.0]) {
      // 820 is the narrowest split (Home switches to the single pane below it); 1440 a wide desktop window
      testWidgets('at ${width.toInt()} px: select an uncommitted file, Commit, the selection falls back to All', (t) async {
        final api = LayerApi(const ChangeSet(files: [_new], uncommitted: [_new]));
        await _split(t, api, width: width, agents: [_agent(1)]);
        await t.tap(find.byKey(const ValueKey('file-uncommitted-new.go')));
        await t.pumpAndSettle();
        expect(api.diffCalls.last, ('new.go', 'uncommitted'));

        await t.tap(find.widgetWithText(FilledButton, 'Commit'));
        await t.pumpAndSettle();
        await t.enterText(find.byType(TextField), 'msg');
        await t.tap(find.widgetWithText(FilledButton, 'Commit').last);
        await t.pumpAndSettle();

        expect(api.commits, 1);
        expect(find.text('No changes'), findsNothing);
        expect(find.byKey(const ValueKey('select-file-hint')), findsOneWidget);
        expect(find.byKey(const ValueKey('file-committed-new.go')), findsOneWidget);
        expect(find.byKey(const ValueKey('file-uncommitted-new.go')), findsNothing);
      });
    }

    testWidgets('a file still in its layer after a refresh stays selected', (t) async {
      final api = LayerApi(const ChangeSet(files: [_new, _b], uncommitted: [_new], committed: [_b]));
      await _split(t, api, width: 1440, agents: [_agent(2)]);
      await t.tap(find.byKey(const ValueKey('file-committed-b.go')));
      await t.pumpAndSettle();
      // refresh (not a commit): the committed file is still there, so no fallback
      await t.tap(find.byTooltip('Refresh'));
      await t.pumpAndSettle();
      expect(api.diffCalls.last, ('b.go', 'committed'));
      expect(find.byKey(const ValueKey('select-file-hint')), findsNothing);
    });
  });

  testWidgets('A→B→A in the real split: the pane opens with the committed and uncommitted groups', (t) async {
    await _split(t, LayerApi(_abaSet), width: 1440, agents: [_emptySummary]);
    expect(find.byKey(const ValueKey('nothing-to-review')), findsNothing);
    expect(find.byKey(const ValueKey('group-uncommitted')), findsOneWidget);
    expect(find.byKey(const ValueKey('group-committed')), findsOneWidget);
  });
}
