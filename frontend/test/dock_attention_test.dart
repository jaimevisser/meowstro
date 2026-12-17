import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/dock_attention.dart';
import 'package:meowstro/state/feed_alerts.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/system_notifier.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:shared_preferences/shared_preferences.dart';

class _FakeDock implements DockAttention {
  bool active = false;
  int requests = 0;
  @override
  Future<bool> isActive() async => active;
  @override
  Future<void> requestAttention() async => requests++;
}

class _QuietNotifier implements SystemNotifier {
  @override
  Future<void> init({required void Function(String payload) onTap}) async {}
  @override
  Future<void> requestPermission() async {}
  @override
  Future<void> show({required String title, required String body, required String payload}) async {}
}

ApiEvent _created(String id, String kind, {String feedId = 'f1', int? at}) => ApiEvent(
  id: id,
  at: at ?? DateTime.now().millisecondsSinceEpoch,
  type: 'feed.created',
  payload: {'id': feedId, 'agent_id': 'k1', 'agent_name': 'Biscuit', 'kind': kind, 'title': 'Which branch?', 'body': ''},
);

void main() {
  late _FakeDock dock;
  late StreamController<ApiEvent> events;
  late ProviderContainer c;

  setUp(() {
    SharedPreferences.setMockInitialValues({});
    dock = _FakeDock();
    events = StreamController<ApiEvent>.broadcast();
    c = ProviderContainer(
      overrides: [
        systemNotifierProvider.overrideWithValue(_QuietNotifier()),
        eventStreamProvider.overrideWith((_) => events.stream),
        dockAttentionProvider.overrideWithValue(dock),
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

  test('a new hairball bounces the Dock icon while Meowstro is in the background', () async {
    await emit(_created('e1', 'question'));
    expect(dock.requests, 1);
  });

  test('a hairball while the app is focused does not bounce', () async {
    dock.active = true;
    await emit(_created('e1', 'approval'));
    expect(dock.requests, 0);
  });

  test('an old hairball from before the app started does not bounce', () async {
    await emit(_created('e0', 'question', at: 1));
    expect(dock.requests, 0);
  });

  test('a replayed hairball bounces only once', () async {
    await emit(_created('e1', 'diff'));
    await emit(_created('e1', 'diff'));
    expect(dock.requests, 1);
  });

  test('purrs and other kinds never bounce', () async {
    await emit(_created('e1', 'purr', feedId: 'p1'));
    await emit(_created('e2', 'message', feedId: 'm1'));
    expect(dock.requests, 0);
  });

  test('with the Settings switch off, a new hairball does not bounce; the switch is on by default', () async {
    expect(c.read(bounceDockProvider), isTrue);
    await c.read(bounceDockProvider.notifier).set(false);
    await emit(_created('e1', 'question'));
    expect(dock.requests, 0);
  });
}
