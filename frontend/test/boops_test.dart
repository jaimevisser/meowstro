import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/boops/boops_page.dart';

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
  final created = <Json>[];
  final patched = <String, Json>{};
  List<Boop> server = const [];
  int listCalls = 0;
  @override
  Future<List<Boop>> boops() async {
    listCalls++;
    return server;
  }

  @override
  Future<Boop> createBoop(Json body) async {
    created.add(body);
    return const Boop(id: 'b1');
  }

  @override
  Future<void> patchBoop(String id, Json body) async => patched[id] = body;
}

Future<_Api> _pumpDialog(WidgetTester t, {Boop? existing}) async {
  t.view.physicalSize = const Size(1000, 900);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final api = _Api();
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      agentsProvider.overrideWith((_) => const [Agent(id: 'a1', name: 'Biscuit')]),
      boopsProvider.overrideWith((_) async => const <Boop>[]),
    ],
    child: MaterialApp(
      home: Scaffold(
        body: Consumer(builder: (c, ref, _) => FilledButton(onPressed: () => showBoopDialog(c, ref, existing: existing), child: const Text('open'))),
      ),
    ),
  ));
  await t.tap(find.text('open'));
  await t.pumpAndSettle();
  return api;
}

void main() {
  test('a node_start boop parses with no next time', () {
    final b = Boop.fromJson({'id': 'b1', 'source': 'node_start', 'config': {}, 'next_fire_at': 0, 'last_fired_at': 5000, 'fire_count': 2, 'enabled': true});
    expect(b.isNodeStart, isTrue);
    expect(b.nextFireAt, 0);
    expect(b.when, 'Every time the node starts');
  });

  test('an unknown source is shown by its name', () {
    final b = Boop.fromJson({'id': 'b2', 'source': 'webhook', 'config': {}});
    expect(b.isNodeStart, isFalse);
    expect(b.when, 'webhook');
  });

  testWidgets('choosing On node start sends source node_start with an empty config and hides the schedule', (t) async {
    final api = await _pumpDialog(t);
    expect(find.text('Daily'), findsOneWidget);
    await t.tap(find.text('Schedule'));
    await t.pumpAndSettle();
    await t.tap(find.text('On node start').last);
    await t.pumpAndSettle();
    expect(find.text('Daily'), findsNothing);
    expect(find.textContaining('about 5 seconds'), findsOneWidget);

    await t.enterText(find.byType(TextField).first, 'Stand-up on boot');
    await t.tap(find.text('Create'));
    await t.pumpAndSettle();
    expect(api.created.single['source'], 'node_start');
    expect(api.created.single['config'], <String, dynamic>{});
    expect(api.created.single['name'], 'Stand-up on boot');
  });

  testWidgets('editing an existing node_start boop shows the source and saves it unchanged', (t) async {
    final existing = Boop.fromJson({'id': 'b9', 'name': 'Boot check', 'agent_id': 'a1', 'source': 'node_start', 'config': {}, 'prompt': 'check', 'enabled': true});
    final api = await _pumpDialog(t, existing: existing);
    expect(find.text('On node start'), findsOneWidget);
    expect(find.text('Daily'), findsNothing);
    await t.tap(find.text('Save'));
    await t.pumpAndSettle();
    expect(api.patched['b9']?['source'], 'node_start');
    expect(api.patched['b9']?['config'], <String, dynamic>{});
  });

  testWidgets('the card summarises a node_start boop without a next time', (t) async {
    t.view.physicalSize = const Size(1000, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(_Api()),
        boopsProvider.overrideWith((_) async => const [
              Boop(id: 'b1', name: 'Boot check', agentId: 'a1', agentName: 'Biscuit', source: 'node_start', enabled: true, lastFiredAt: 1000, fireCount: 3),
              Boop(id: 'b2', name: 'Odd', agentId: 'a1', agentName: 'Biscuit', source: 'webhook', enabled: true),
            ]),
        agentsProvider.overrideWith((_) => const [Agent(id: 'a1', name: 'Biscuit')]),
      ],
      child: const MaterialApp(home: Scaffold(body: BoopsPage())),
    ));
    await t.pumpAndSettle();
    expect(find.text('Every time the node starts'), findsOneWidget);
    expect(find.textContaining('next in'), findsNothing);
    expect(find.textContaining('last boop'), findsOneWidget);
    expect(find.text('webhook'), findsOneWidget);
    expect(find.textContaining('1970'), findsNothing);
  });

  testWidgets('opening the tab refetches boops and shows the current list', (t) async {
    t.view.physicalSize = const Size(1000, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api()..server = const [Boop(id: 'b1', name: 'Old boop', agentId: 'a1', agentName: 'Biscuit', source: 'node_start', enabled: true)];
    var show = true;
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(api), agentsProvider.overrideWith((_) => const [Agent(id: 'a1', name: 'Biscuit')])],
      child: MaterialApp(
        home: Scaffold(
          body: StatefulBuilder(
            builder: (c, set) => Column(children: [
              TextButton(onPressed: () => set(() => show = !show), child: const Text('toggle')),
              if (show) const Expanded(child: BoopsPage()),
            ]),
          ),
        ),
      ),
    ));
    await t.pumpAndSettle();
    expect(find.text('Old boop'), findsOneWidget);
    expect(api.listCalls, 1);

    // the boop is deleted and replaced while the tab is closed (e.g. via MCP)
    api.server = const [Boop(id: 'b2', name: 'Fresh stand-up', agentId: 'a1', agentName: 'Biscuit', source: 'node_start', enabled: true)];
    await t.tap(find.text('toggle'));
    await t.pumpAndSettle();
    expect(find.text('Old boop'), findsNothing);
    await t.tap(find.text('toggle'));
    await t.pumpAndSettle();

    expect(api.listCalls, 2);
    expect(find.text('Fresh stand-up'), findsOneWidget);
    expect(find.text('Old boop'), findsNothing);
  });
}
