import 'package:flutter/gestures.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/left/usage_pace.dart';
import 'package:meowstro/ui/left/usage_widget.dart';
import 'package:meowstro/ui/theme.dart';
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

  testWidgets('no percentage text; each window is a labelled bar on the account row', (t) async {
    final now = DateTime.now();
    await pumpBox(t, [
      Usage('a1', 'Personal', [
        UsageWindow('5h', 0, 100, 50, now.add(const Duration(hours: 4)).millisecondsSinceEpoch),
        UsageWindow('week', 0, 100, 10, now.add(const Duration(days: 1)).millisecondsSinceEpoch),
      ]),
    ]);
    expect(find.byWidgetPredicate((w) => w is Text && (w.data ?? '').contains('%')), findsNothing);
    expect(find.text('5h'), findsOneWidget);
    expect(find.text('week'), findsOneWidget);
    expect(find.byType(LinearProgressIndicator), findsNWidgets(2));
  });

  testWidgets('a bar is accent while usage runs ahead of the period, neutral otherwise', (t) async {
    final now = DateTime.now();
    await pumpBox(t, [
      Usage('a1', 'Personal', [
        // 50% used, 20% of the 5h period gone: burning faster
        UsageWindow('5h', 0, 100, 50, now.add(const Duration(hours: 4)).millisecondsSinceEpoch),
        // 10% used, ~86% of the week gone: behind the period
        UsageWindow('week', 0, 100, 10, now.add(const Duration(days: 1)).millisecondsSinceEpoch),
      ]),
    ]);
    final bars = t.widgetList<LinearProgressIndicator>(find.byType(LinearProgressIndicator)).toList();
    expect(bars[0].color, C.accent);
    expect(bars[1].color, C.ok);
  });

  test('burningFaster compares the used share with the elapsed share of the period', () {
    expect(burningFaster(50, 0.2), isTrue);
    expect(burningFaster(20, 0.5), isFalse);
    expect(burningFaster(30, 0.3), isFalse, reason: 'on the marker is not ahead of it');
    expect(burningFaster(50, null), isFalse, reason: 'unknown period: nothing to compare');
  });

  testWidgets('a bar is green from 75% up when behind the period (no amber), red at 90% when not ahead', (t) async {
    final now = DateTime.now();
    await pumpBox(t, [
      Usage('a1', 'Personal', [
        // 80% used, ~86% of the week gone: behind the period, so not amber any more
        UsageWindow('week', 0, 100, 80, now.add(const Duration(days: 1)).millisecondsSinceEpoch),
        // 95% used, ~97% of the 5h period gone: behind the period, so red
        UsageWindow('5h', 0, 100, 95, now.add(const Duration(minutes: 10)).millisecondsSinceEpoch),
      ]),
    ]);
    final bars = t.widgetList<LinearProgressIndicator>(find.byType(LinearProgressIndicator)).toList();
    expect(bars[0].color, C.ok);
    expect(bars[1].color, C.bad);
  });

  testWidgets('the account column takes only the width it needs; labels and bars line up across accounts', (t) async {
    final now = DateTime.now();
    final later = now.add(const Duration(hours: 1)).millisecondsSinceEpoch;
    await pumpBox(t, [
      Usage('a1', 'A much longer account name', [UsageWindow('month', 0, 100, 10, later)]),
      Usage('a2', 'Ab', [UsageWindow('5h', 0, 100, 10, later)]),
    ]);
    final labelMonth = t.getTopLeft(find.text('month')).dx;
    final label5h = t.getTopLeft(find.text('5h')).dx;
    expect(labelMonth, label5h, reason: 'the period labels share one column');
    final bars = t.widgetList<LinearProgressIndicator>(find.byType(LinearProgressIndicator)).toList();
    expect(bars.length, 2);
    final bar1 = t.getTopLeft(find.byType(LinearProgressIndicator).at(0)).dx;
    final bar2 = t.getTopLeft(find.byType(LinearProgressIndicator).at(1)).dx;
    expect(bar1, bar2, reason: 'the bars share one column');
    expect(bar1 - t.getTopRight(find.text('month')).dx >= 6, isTrue, reason: 'a gap of a few pixels between label and bar');
  });
}
