import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/feed_card.dart';
import 'package:meowstro/ui/right/diff_pane.dart';

class FakeApi extends ApiClient {
  FakeApi({this.nothing = false, this.files = const []}) : super('http://127.0.0.1:1', 'x');
  final bool nothing;
  final List<FileChange> files;
  int merges = 0;
  @override
  Future<List<FileChange>> changes(String id) async => files;
  @override
  Future<String> diff(String id, {String? path}) async => files.isEmpty ? '' : '+x\n';
  @override
  Future<MergeResult> merge(String id, {String? strategy}) async {
    merges++;
    return MergeResult(merged: !nothing, nothingToMerge: nothing);
  }
}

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

void main() {
  const f = FileChange('a.go', 'modified', 1, 0);

  testWidgets('diff pane with nothing left to merge: empty state, no Approve/Merge', (t) async {
    await pane(t, agent(0), FakeApi());
    expect(find.text(nothingToReviewText), findsOneWidget);
    expect(find.text('Merge'), findsNothing);
    expect(find.text('Approve & commit'), findsNothing);
  });

  testWidgets('diff pane with changes keeps the actions', (t) async {
    await pane(t, agent(1), FakeApi(files: const [f]));
    expect(find.text(nothingToReviewText), findsNothing);
    expect(find.text('Merge'), findsOneWidget);
    expect(find.text('Approve & commit'), findsOneWidget);
  });

  testWidgets('merge answering nothing_to_merge shows a quiet note, not an error', (t) async {
    final api = await pane(t, agent(1), FakeApi(nothing: true, files: const [f]));
    await t.tap(find.text('Merge'));
    await t.pump();
    expect(api.merges, 1);
    expect(find.text('Nothing to merge'), findsOneWidget);
    expect(find.textContaining('Exception'), findsNothing);
  });

  Future<void> card(WidgetTester t, Agent a, {String diffRef = 'main..feat'}) async {
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(FakeApi()), agentsProvider.overrideWith((_) => [a])],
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
    await card(t, agent(2));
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
