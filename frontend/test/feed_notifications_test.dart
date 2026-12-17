import 'dart:async';

import 'package:flutter/gestures.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/feed_alerts.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/system_notifier.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:meowstro/ui/center/feed/feed_menu.dart';
import 'package:meowstro/ui/center/feed/feed_page.dart';
import 'package:meowstro/state/connection.dart';
import 'package:shared_preferences/shared_preferences.dart';

class _FakeNotifier implements SystemNotifier {
  final shown = <(String, String, String)>[];
  void Function(String payload)? onTap;
  int permissionRequests = 0;

  @override
  Future<void> init({required void Function(String payload) onTap}) async =>
      this.onTap = onTap;
  @override
  Future<void> requestPermission() async => permissionRequests++;
  @override
  Future<void> show({
    required String title,
    required String body,
    required String payload,
  }) async => shown.add((title, body, payload));
}

class _FakeApi extends ApiClient {
  final dismissed = <String>[];
  _FakeApi() : super('http://127.0.0.1:1', 'x');
  @override
  Future<void> dismissFeed(String id) async => dismissed.add(id);
}

FeedItem _purr({String id = 'p1', String state = 'open'}) => FeedItem(
  id: id,
  agentId: 'pv1',
  agentName: 'Whiskers',
  kind: 'purr',
  title: 'Tests green',
  body: 'All 40 pass',
  state: state,
  createdAt: 1,
);
FeedItem _hairball({String id = 'h1'}) => FeedItem(
  id: id,
  agentId: 'k1',
  agentName: 'Biscuit',
  kind: 'question',
  title: 'Which branch?',
);

ApiEvent _created(String id, FeedItem f, {int? at}) => ApiEvent(
  id: id,
  at: at ?? DateTime.now().millisecondsSinceEpoch,
  type: 'feed.created',
  payload: {
    'id': f.id,
    'agent_id': f.agentId,
    'agent_name': f.agentName,
    'kind': f.kind,
    'title': f.title,
    'body': f.body,
  },
);

void main() {
  group('feed notifications', () {
    late _FakeNotifier notifier;
    late StreamController<ApiEvent> events;
    late ProviderContainer c;

    setUp(() {
      SharedPreferences.setMockInitialValues({});
      notifier = _FakeNotifier();
      events = StreamController<ApiEvent>.broadcast();
      c = ProviderContainer(
        overrides: [
          systemNotifierProvider.overrideWithValue(notifier),
          eventStreamProvider.overrideWith((_) => events.stream),
        ],
      );
      addTearDown(() async {
        c.dispose();
        await events.close();
      });
      c.read(feedAlertsProvider);
    });

    Future<void> emit(ApiEvent e) async {
      events.add(e);
      await Future<void>.delayed(Duration.zero);
    }

    test('a new purr notifies only while its switch is on', () async {
      await emit(_created('e1', _purr()));
      expect(notifier.shown, isEmpty);

      await c.read(notifyPurrsProvider.notifier).set(true);
      expect(notifier.permissionRequests, 1);
      await emit(_created('e2', _purr(id: 'p2')));
      expect(notifier.shown, [
        ('Tests green', 'Whiskers: All 40 pass', 'purrs|p2'),
      ]);
    });

    test(
      'hairballs follow their own switch and other kinds never notify',
      () async {
        await c.read(notifyPurrsProvider.notifier).set(true);
        await emit(_created('e1', _hairball()));
        expect(notifier.shown, isEmpty);

        await c.read(notifyHairballsProvider.notifier).set(true);
        await emit(_created('e2', _hairball(id: 'h2')));
        await emit(
          _created(
            'e3',
            const FeedItem(id: 'm1', kind: 'message', title: 'Hi'),
          ),
        );
        expect(notifier.shown.map((s) => s.$3), ['hairballs|h2']);
      },
    );

    test('replayed events and items from before the app started do not notify again', () async {
      await c.read(notifyPurrsProvider.notifier).set(true);
      await emit(_created('e1', _purr(id: 'p1')));
      await emit(_created('e1', _purr(id: 'p1')));
      await emit(_created('e0', _purr(id: 'old'), at: 1));
      expect(notifier.shown.map((s) => s.$3), ['purrs|p1']);
    });

    test('clicking a notification opens its entry, selected', () async {
      notifier.onTap!('hairballs|h1');
      final sel = c.read(selectionProvider);
      expect(sel.view, AppView.hairballs);
      expect(sel.feedId, 'h1');
    });
  });

  group('purr and hairball menu', () {
    Future<void> pumpFeed(
      WidgetTester t, {
      required List<FeedItem> items,
      required bool purrs,
      required _FakeApi api,
    }) async {
      SharedPreferences.setMockInitialValues({});
      t.view.physicalSize = const Size(600, 1000);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      await t.pumpWidget(
        ProviderScope(
          overrides: [
            apiProvider.overrideWithValue(api),
            systemNotifierProvider.overrideWithValue(_FakeNotifier()),
            agentsProvider.overrideWith((_) async => const <Agent>[]),
            purrsProvider.overrideWith(
              (_) async => purrs ? items : const <FeedItem>[],
            ),
            feedProvider.overrideWith(
              (_) async => purrs ? const <FeedItem>[] : items,
            ),
          ],
          child: MaterialApp(
            home: Scaffold(body: FeedPage(purrs: purrs)),
          ),
        ),
      );
      await t.pumpAndSettle();
    }

    testWidgets('Mark as read is greyed out for a purr that is already read', (
      t,
    ) async {
      final api = _FakeApi();
      await pumpFeed(
        t,
        items: [_purr(state: 'dismissed')],
        purrs: true,
        api: api,
      );
      await t.tap(find.text('Tests green'), buttons: kSecondaryMouseButton);
      await t.pumpAndSettle();
      final item = t.widget<PopupMenuItem<FeedAction>>(
        find.ancestor(
          of: find.text('Mark as read'),
          matching: find.byType(PopupMenuItem<FeedAction>),
        ),
      );
      expect(item.enabled, isFalse);
    });

    testWidgets(
      'right-click on a purr shows Mark as read and the notify toggle, which flips its text',
      (t) async {
        final api = _FakeApi();
        await pumpFeed(t, items: [_purr()], purrs: true, api: api);
        await t.tap(find.text('Tests green'), buttons: kSecondaryMouseButton);
        await t.pumpAndSettle();
        expect(find.text('Mark as read'), findsOneWidget);
        expect(find.text('Notify on purrs'), findsOneWidget);

        await t.tap(find.text('Notify on purrs'));
        await t.pumpAndSettle();
        final c = ProviderScope.containerOf(t.element(find.byType(FeedPage)));
        expect(c.read(notifyPurrsProvider), isTrue);

        await t.tap(find.text('Tests green'), buttons: kSecondaryMouseButton);
        await t.pumpAndSettle();
        expect(find.text("Don't notify on purrs"), findsOneWidget);
        expect(find.text('Notify on purrs'), findsNothing);
      },
    );

    testWidgets('Mark as read dismisses the purr on the server', (t) async {
      final api = _FakeApi();
      await pumpFeed(t, items: [_purr()], purrs: true, api: api);
      await t.tap(find.text('Tests green'), buttons: kSecondaryMouseButton);
      await t.pumpAndSettle();
      await t.tap(find.text('Mark as read'));
      await t.pumpAndSettle();
      expect(api.dismissed, ['p1']);
    });

    testWidgets('a hairball menu has only the notify toggle', (t) async {
      final api = _FakeApi();
      await pumpFeed(t, items: [_hairball()], purrs: false, api: api);
      await t.tap(find.text('Which branch?'), buttons: kSecondaryMouseButton);
      await t.pumpAndSettle();
      expect(find.text('Mark as read'), findsNothing);
      expect(find.text('Notify on hairballs'), findsOneWidget);
    });
  });
}
