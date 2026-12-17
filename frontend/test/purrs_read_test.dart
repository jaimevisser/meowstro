import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/feed/feed_page.dart';

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
  final dismissed = <String>[];
  final failOnce = <String>{};
  @override
  Future<void> dismissFeed(String id) async {
    if (failOnce.remove(id)) throw StateError('offline');
    dismissed.add(id);
  }
}

List<FeedItem> _purrs(int n, {String state = 'open'}) => [
      for (var i = 0; i < n; i++) FeedItem(id: 'p$i', kind: 'purr', title: 'Purr $i', body: 'body $i', agentId: 'a1', agentName: 'Biscuit', state: state, createdAt: 1000),
    ];

Future<_Api> _pumpPurrs(WidgetTester t, List<FeedItem> items, {Set<String> failOnce = const {}}) async {
  t.view.physicalSize = const Size(900, 600);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final api = _Api()..failOnce.addAll(failOnce);
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      purrsProvider.overrideWith((_) async => items),
    ],
    child: const MaterialApp(home: Scaffold(body: FeedPage(purrs: true))),
  ));
  // no time passes here, so the 1.5 s of visibility is counted from the moment the list shows
  await t.pump();
  await t.pump();
  return api;
}

Future<void> _leaveTree(WidgetTester t) => t.pumpWidget(const SizedBox());

void main() {
  testWidgets('a purr visible for 1.5 s while focused is dismissed once, not again', (t) async {
    final api = await _pumpPurrs(t, _purrs(2));
    await t.pump(const Duration(milliseconds: 1400));
    expect(api.dismissed, isEmpty);
    await t.pump(const Duration(milliseconds: 400));
    await t.pumpAndSettle();
    expect(api.dismissed, unorderedEquals(['p0', 'p1']));
    expect(find.byKey(const ValueKey('unread-dot')), findsNWidgets(2));
    await t.pump(const Duration(seconds: 5));
    await t.pumpAndSettle();
    expect(api.dismissed, hasLength(2));
    await _leaveTree(t);
  });

  testWidgets('a purr scrolled out of view before 1.5 s is not dismissed', (t) async {
    final api = await _pumpPurrs(t, _purrs(30));
    await t.drag(find.byType(ListView), const Offset(0, -3000));
    await t.pump(const Duration(milliseconds: 500));
    await t.pump(const Duration(seconds: 2));
    await t.pumpAndSettle();
    expect(api.dismissed, isNot(contains('p0')));
    expect(api.dismissed, isNotEmpty, reason: 'the rows now on screen are read');
    await _leaveTree(t);
  });

  testWidgets('while the window is unfocused nothing is dismissed; focusing again starts the 1.5 s', (t) async {
    final api = await _pumpPurrs(t, _purrs(1));
    t.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    await t.pump(const Duration(seconds: 3));
    expect(api.dismissed, isEmpty);
    t.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await t.pump(const Duration(milliseconds: 1400));
    expect(api.dismissed, isEmpty);
    await t.pump(const Duration(milliseconds: 400));
    await t.pumpAndSettle();
    expect(api.dismissed, ['p0']);
    await _leaveTree(t);
  });

  testWidgets('purrs already read are not dismissed again', (t) async {
    final api = await _pumpPurrs(t, _purrs(2, state: 'dismissed'));
    await t.pump(const Duration(seconds: 3));
    expect(api.dismissed, isEmpty);
    await _leaveTree(t);
  });

  testWidgets('a failed dismiss is retried only after the row leaves and returns to the screen', (t) async {
    final api = await _pumpPurrs(t, _purrs(1), failOnce: {'p0'});
    await t.pump(const Duration(seconds: 2));
    await t.pumpAndSettle();
    expect(api.dismissed, isEmpty);
    await t.pump(const Duration(seconds: 3));
    await t.pumpAndSettle();
    expect(api.dismissed, isEmpty, reason: 'still on screen: not retried every tick');
    await _leaveTree(t);
  });
}
