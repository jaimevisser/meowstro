import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:meowstro/ui/left/left_pane.dart';
import 'package:meowstro/ui/settings/settings_screen.dart';
import 'package:shared_preferences/shared_preferences.dart';

final _projects = [
  Project(id: 'p1', name: 'meow'),
  Project(id: 'p2', name: 'site'),
];
final _agents = [
  Agent(
    id: 'pv1',
    name: 'Whiskers',
    kind: 'purrvisor',
    projectId: 'p1',
    projectIds: const ['p1'],
  ),
  Agent(
    id: 'pv2',
    name: 'Pickles',
    kind: 'purrvisor',
    projectId: 'p2',
    projectIds: const ['p2'],
  ),
  Agent(id: 'k1', name: 'Biscuit', projectId: 'p1', parentId: 'pv1'),
  Agent(id: 'k2', name: 'Nori', projectId: 'p2', parentId: 'pv2'),
];

Future<void> _pump(
  WidgetTester t, {
  Widget? child,
  Map<String, Object> prefs = const {},
}) async {
  SharedPreferences.setMockInitialValues(prefs);
  t.view.physicalSize = const Size(400, 1000);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(
    ProviderScope(
      overrides: [
        projectsProvider.overrideWith((_) async => _projects),
        agentsProvider.overrideWith((_) async => _agents),
        feedProvider.overrideWith((_) async => const <FeedItem>[]),
        boopsProvider.overrideWith((_) async => const <Boop>[]),
        purrsProvider.overrideWith((_) async => const <FeedItem>[]),
        usageProvider.overrideWith((_) async => const <Usage>[]),
        nodesProvider.overrideWith((_) async => const <MNode>[]),
        accountsProvider.overrideWith(
          (_) async => [
            const Account(id: 'a1', provider: 'claude', label: 'HTI'),
          ],
        ),
        wsConnectedProvider.overrideWith((_) => Stream.value(true)),
      ],
      child: MaterialApp(
        home: Scaffold(
          body: child ?? const SizedBox(width: 280, child: LeftPane()),
        ),
      ),
    ),
  );
  await t.pumpAndSettle();
}

ProviderContainer _containerOf(WidgetTester t) =>
    ProviderScope.containerOf(t.element(find.byType(LeftPane)));

void main() {
  testWidgets(
    'the Purrvisors section collapses to its header and expands again; the + still works',
    (t) async {
      await _pump(t);
      expect(find.text('Whiskers'), findsOneWidget);
      await t.tap(find.byKey(const ValueKey('section-purrvisors')));
      await t.pumpAndSettle();
      expect(find.text('Whiskers'), findsNothing);
      expect(find.text('PURRVISORS'), findsOneWidget);
      expect(
        find.text('Biscuit'),
        findsOneWidget,
      ); // the other sections stay open

      await t.tap(find.byTooltip('New Purrvisor'));
      await t.pumpAndSettle();
      expect(
        _containerOf(t).read(selectionProvider).view,
        AppView.newPurrvisor,
      );

      await t.tap(find.byKey(const ValueKey('section-purrvisors')));
      await t.pumpAndSettle();
      expect(find.text('Whiskers'), findsOneWidget);
    },
  );

  testWidgets('the collapsed state of each section is saved', (t) async {
    await _pump(t);
    await t.tap(find.byKey(const ValueKey('section-projects')));
    await t.tap(find.byKey(const ValueKey('section-kittens')));
    await t.pumpAndSettle();
    expect(find.text('meow'), findsNothing);
    expect(find.text('Biscuit'), findsNothing);
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getStringList(collapsedSectionsKey), ['kittens', 'projects']);
  });

  testWidgets(
    'a project selected with the filter on narrows the Purrvisors and Kittens lists and shows the icon',
    (t) async {
      await _pump(t, prefs: {filterCatsKey: true});
      _containerOf(t)
          .read(selectionProvider.notifier)
          .go(AppView.project, id: 'p1');
      await t.pumpAndSettle();

      expect(find.text('Whiskers'), findsOneWidget);
      expect(find.text('Pickles'), findsNothing);
      expect(find.text('Biscuit'), findsOneWidget);
      expect(find.text('Nori'), findsNothing);
      expect(
        find.byKey(const ValueKey('section-filter-purrvisors')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('section-filter-kittens')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('section-filter-projects')),
        findsNothing,
      ); // the projects list is not filtered
      expect(find.byTooltip('Only cats in project meow'), findsNWidgets(2));
    },
  );

  testWidgets('with the filter off, every cat is listed and no icon shows', (
    t,
  ) async {
    await _pump(t);
    _containerOf(t)
        .read(selectionProvider.notifier)
        .go(AppView.project, id: 'p1');
    await t.pumpAndSettle();
    expect(find.text('Pickles'), findsOneWidget);
    expect(find.text('Nori'), findsOneWidget);
    expect(find.byIcon(Icons.filter_alt_outlined), findsNothing);
  });

  testWidgets(
    'a Purrvisor selected with the filter on narrows only the Kittens list',
    (t) async {
      await _pump(t, prefs: {filterCatsKey: true});
      _containerOf(t)
          .read(selectionProvider.notifier)
          .go(AppView.agent, id: 'pv1');
      await t.pumpAndSettle();
      expect(find.text('Whiskers'), findsOneWidget);
      expect(find.text('Pickles'), findsOneWidget, reason: 'the Purrvisors list is not filtered');
      expect(find.text('Biscuit'), findsOneWidget);
      expect(find.text('Nori'), findsNothing);
      expect(find.byKey(const ValueKey('section-filter-purrvisors')), findsNothing);
      expect(find.byKey(const ValueKey('section-filter-kittens')), findsOneWidget);
      expect(find.byTooltip('Only the kittens of Whiskers'), findsOneWidget);
    },
  );

  testWidgets(
    'a kitten selected with the filter on keeps its parent and siblings only',
    (t) async {
      await _pump(t, prefs: {filterCatsKey: true});
      _containerOf(t)
          .read(selectionProvider.notifier)
          .go(AppView.agent, id: 'k2');
      await t.pumpAndSettle();
      expect(find.text('Pickles'), findsOneWidget);
      expect(find.text('Whiskers'), findsNothing);
      expect(find.text('Nori'), findsOneWidget);
      expect(find.text('Biscuit'), findsNothing);
      expect(
        find.byTooltip('Only Nori, Pickles and siblings'),
        findsNWidgets(2),
      );
    },
  );

  testWidgets(
    'double-clicking a project pins it: the filter icon shows, it wins over the automatic filter, and a second double-click unpins',
    (t) async {
      await _pump(t, prefs: {filterCatsKey: true});
      _containerOf(t)
          .read(selectionProvider.notifier)
          .go(AppView.project, id: 'p2');
      await t.pumpAndSettle();
      expect(find.text('Biscuit'), findsNothing, reason: 'automatic filter on p2');

      Future<void> dbl(String name) async {
        await t.tap(find.text(name));
        await t.pump(const Duration(milliseconds: 50));
        await t.tap(find.text(name));
        await t.pumpAndSettle();
      }

      await dbl('meow');
      expect(find.byKey(const ValueKey('pinned-filter')), findsOneWidget);
      expect(find.text('Biscuit'), findsOneWidget);
      expect(find.text('Nori'), findsNothing, reason: 'pinned p1 replaces the automatic p2 filter');

      await dbl('meow');
      expect(find.byKey(const ValueKey('pinned-filter')), findsNothing);
      expect(find.text('Biscuit'), findsNothing, reason: 'automatic filter is back');
    },
  );

  testWidgets(
    'double-clicking a Purrvisor pins it to its kittens, even with the setting off',
    (t) async {
      await _pump(t);
      await t.tap(find.text('Whiskers'));
      await t.pump(const Duration(milliseconds: 50));
      await t.tap(find.text('Whiskers'));
      await t.pumpAndSettle();
      expect(find.byKey(const ValueKey('pinned-filter')), findsOneWidget);
      expect(find.text('Biscuit'), findsOneWidget);
      expect(find.text('Nori'), findsNothing);
      expect(find.text('Pickles'), findsOneWidget);
    },
  );

  testWidgets('the Settings UI tab stores both switches', (t) async {
    await _pump(t, child: const SettingsScreen());
    ProviderScope.containerOf(t.element(find.byType(SettingsScreen)))
        .read(settingsTabProvider.notifier)
        .set(5);
    await t.pumpAndSettle();
    // the UI tab is the one the settings screen opens on
    expect(find.byKey(const ValueKey('ui-hide-cat-messages')), findsOneWidget);

    await t.tap(find.byKey(const ValueKey('ui-hide-cat-messages')));
    await t.tap(find.byKey(const ValueKey('ui-filter-cats')));
    await t.pumpAndSettle();
    final c = ProviderScope.containerOf(t.element(find.byType(SettingsScreen)));
    expect(c.read(hideCatMessagesProvider), isTrue);
    expect(c.read(filterCatsProvider), isTrue);
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getBool(hideCatMessagesKey), isTrue);
    expect(prefs.getBool(filterCatsKey), isTrue);
  });

  testWidgets('the Settings UI tab has the two notify switches, off by default', (t) async {
    await _pump(t, child: const SettingsScreen());
    ProviderScope.containerOf(t.element(find.byType(SettingsScreen)))
        .read(settingsTabProvider.notifier)
        .set(5);
    await t.pumpAndSettle();
    final c = ProviderScope.containerOf(t.element(find.byType(SettingsScreen)));
    expect(c.read(notifyPurrsProvider), isFalse);
    expect(c.read(notifyHairballsProvider), isFalse);

    await t.tap(find.byKey(const ValueKey('ui-notify-purrs')));
    await t.pumpAndSettle();
    expect(c.read(notifyPurrsProvider), isTrue);
    expect(c.read(notifyHairballsProvider), isFalse);
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getBool(notifyPurrsKey), isTrue);
  });
}
