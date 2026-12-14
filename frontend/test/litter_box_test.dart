import 'package:flutter/gestures.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/left/left_pane.dart';
import 'package:shared_preferences/shared_preferences.dart';

Future<void> pumpBox(WidgetTester t, List<Usage> usage) async {
  SharedPreferences.setMockInitialValues({});
  t.view.physicalSize = const Size(400, 900);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(ProviderScope(
    overrides: [
      usageProvider.overrideWith((_) async => usage),
      nodesProvider.overrideWith((_) async => const <MNode>[]),
      wsConnectedProvider.overrideWith((_) => Stream.value(true)),
      accountsProvider.overrideWith((_) async => const <Account>[]),
    ],
    child: const MaterialApp(home: Scaffold(body: Align(alignment: Alignment.bottomLeft, child: SizedBox(width: 280, child: UsageWidget())))),
  ));
  await t.pumpAndSettle();
}

ProviderContainer containerOf(WidgetTester t) => ProviderScope.containerOf(t.element(find.byType(UsageWidget)));

void main() {
  const personal = Usage('a1', 'Personal', []);

  testWidgets('tapping an account row opens Settings on the providers tab', (t) async {
    await pumpBox(t, [personal]);
    final c = containerOf(t);
    c.read(settingsTabProvider.notifier).set(catTreesTab); // somewhere else first
    await t.tap(find.byKey(const ValueKey('litter-account-a1')));
    await t.pumpAndSettle();
    final sel = c.read(selectionProvider);
    expect(sel.view, AppView.settings);
    expect(c.read(settingsTabProvider), accountsTab);
    expect(accountsTab, 0); // the Accounts tab is the first one
  });

  testWidgets('the account row has a pointer cursor and the tooltip', (t) async {
    await pumpBox(t, [personal]);
    expect(find.byTooltip('Open providers settings'), findsOneWidget);
    final region = t.widget<MouseRegion>(find.ancestor(of: find.byKey(const ValueKey('litter-account-a1')), matching: find.byType(MouseRegion)).first);
    expect(region.cursor, SystemMouseCursors.click);
    final gesture = await t.createGesture(kind: PointerDeviceKind.mouse);
    await gesture.addPointer(location: Offset.zero);
    addTearDown(gesture.removePointer);
    await gesture.moveTo(t.getCenter(find.byKey(const ValueKey('litter-account-a1'))));
    await t.pump(const Duration(seconds: 1)); // the tooltip waits a moment before it shows
    expect(find.text('Open providers settings'), findsOneWidget);
    await gesture.moveTo(Offset.zero);
    await t.pumpAndSettle();
  });

  testWidgets('the meter-unavailable reason is still on hover', (t) async {
    await pumpBox(t, [const Usage('a1', 'Personal', [], error: 'no token in keychain')]);
    expect(find.text('meter unavailable · hover for why'), findsOneWidget);
    expect(find.byTooltip('no token in keychain'), findsOneWidget);
  });
}
