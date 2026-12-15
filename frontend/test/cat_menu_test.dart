import 'package:flutter/gestures.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/left/cat_menu.dart';
import 'package:meowstro/ui/left/left_pane.dart';
import 'package:shared_preferences/shared_preferences.dart';

class _FakeApi extends ApiClient {
  final sent = <(String, String)>[];
  _FakeApi() : super('http://127.0.0.1:1', 'x');
  @override
  Future<void> sendMessage(String id, String text, {List<String> attachments = const []}) async => sent.add((id, text));
}

Agent _cat({String status = 'idle'}) => Agent(id: 'k1', name: 'Biscuit', status: status);

Future<void> _pumpMenu(WidgetTester t, Agent a, _FakeApi api) async {
  await t.pumpWidget(ProviderScope(
    overrides: [apiProvider.overrideWithValue(api)],
    child: MaterialApp(
      home: Scaffold(
        body: Consumer(
          builder: (context, ref, _) => TextButton(
            onPressed: () => showCatMenu(context, ref, a, const Offset(100, 100)),
            child: const Text('open'),
          ),
        ),
      ),
    ),
  ));
  await t.tap(find.text('open'));
  await t.pumpAndSettle();
}

PopupMenuItem<CatAction> _item(WidgetTester t, String label) =>
    t.widget<PopupMenuItem<CatAction>>(find.ancestor(of: find.text(label), matching: find.byType(PopupMenuItem<CatAction>)));

void main() {
  testWidgets('the menu lists the four actions with their icons', (t) async {
    await _pumpMenu(t, _cat(), _FakeApi());
    expect(find.text('Clear context'), findsOneWidget);
    expect(find.text('Compact context'), findsOneWidget);
    expect(find.text('Settings'), findsOneWidget);
    expect(find.text('Remove'), findsOneWidget);
    expect(find.byIcon(Icons.cleaning_services_outlined), findsOneWidget);
    expect(find.byIcon(Icons.compress), findsOneWidget);
    expect(find.byIcon(Icons.settings_outlined), findsOneWidget);
    expect(find.byIcon(Icons.delete_outline), findsOneWidget);
  });

  testWidgets('Clear and Compact send /new and /compact to the cat', (t) async {
    final api = _FakeApi();
    await _pumpMenu(t, _cat(), api);
    await t.tap(find.text('Clear context'));
    await t.pumpAndSettle();
    await t.tap(find.text('open'));
    await t.pumpAndSettle();
    await t.tap(find.text('Compact context'));
    await t.pumpAndSettle();
    expect(api.sent, [('k1', '/new'), ('k1', '/compact')]);
  });

  testWidgets('Clear and Compact are disabled while the cat is working', (t) async {
    final api = _FakeApi();
    await _pumpMenu(t, _cat(status: 'working'), api);
    expect(_item(t, 'Clear context').enabled, isFalse);
    expect(_item(t, 'Compact context').enabled, isFalse);
    expect(_item(t, 'Settings').enabled, isTrue);
    await t.tap(find.text('Clear context'));
    await t.pumpAndSettle();
    expect(api.sent, isEmpty);
  });

  testWidgets('Remove asks for confirmation first', (t) async {
    await _pumpMenu(t, _cat(), _FakeApi());
    await t.tap(find.text('Remove'));
    await t.pumpAndSettle();
    expect(find.text('Retire Biscuit?'), findsOneWidget);
  });

  testWidgets('Settings opens the cat on its Settings tab', (t) async {
    await _pumpMenu(t, _cat(), _FakeApi());
    await t.tap(find.text('Settings'));
    await t.pumpAndSettle();
    final c = ProviderScope.containerOf(t.element(find.text('open')));
    expect(c.read(agentTabProvider)['k1'], AgentTab.settings);
    expect(c.read(selectionProvider).view, AppView.agent);
    expect(c.read(selectionProvider).id, 'k1');
  });

  testWidgets('a secondary tap on a kitten row opens its menu; rows have no settings cog', (t) async {
    SharedPreferences.setMockInitialValues(const {});
    t.view.physicalSize = const Size(400, 1000);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [
        projectsProvider.overrideWith((_) async => [Project(id: 'p1', name: 'meow')]),
        agentsProvider.overrideWith((_) async => [Agent(id: 'k1', name: 'Biscuit', projectId: 'p1')]),
        feedProvider.overrideWith((_) async => const <FeedItem>[]),
        boopsProvider.overrideWith((_) async => const <Boop>[]),
        purrsProvider.overrideWith((_) async => const <FeedItem>[]),
        usageProvider.overrideWith((_) async => const <Usage>[]),
        nodesProvider.overrideWith((_) async => const <MNode>[]),
        accountsProvider.overrideWith((_) async => const <Account>[]),
        wsConnectedProvider.overrideWith((_) => Stream.value(true)),
        apiProvider.overrideWithValue(_FakeApi()),
      ],
      child: const MaterialApp(home: Scaffold(body: SizedBox(width: 280, child: LeftPane()))),
    ));
    await t.pumpAndSettle();
    expect(find.byIcon(Icons.settings), findsNothing);
    await t.tap(find.text('Biscuit'), buttons: kSecondaryMouseButton);
    await t.pumpAndSettle();
    expect(find.text('Clear context'), findsOneWidget);
  });
}
