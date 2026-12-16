import 'package:flutter/gestures.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/left/left_pane.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// Keeps its project list in memory so a delete shows on the next fetch, like the server does.
class _ProjectsApi extends ApiClient {
  final List<Project> list;
  final deleted = <String>[];
  final failDelete = <String>{};
  _ProjectsApi(this.list) : super('http://127.0.0.1:1', 'x');
  @override
  Future<void> deleteProject(String id) async {
    if (failDelete.contains(id)) throw ApiException('nope', status: 500);
    deleted.add(id);
    list.removeWhere((p) => p.id == id);
  }
}

Future<void> _pumpPane(WidgetTester t, _ProjectsApi api) async {
  SharedPreferences.setMockInitialValues(const {});
  t.view.physicalSize = const Size(400, 1000);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(
    ProviderScope(
      overrides: [
        projectsProvider.overrideWith((_) async => List.of(api.list)),
        agentsProvider.overrideWith((_) async => const <Agent>[]),
        feedProvider.overrideWith((_) async => const <FeedItem>[]),
        boopsProvider.overrideWith((_) async => const <Boop>[]),
        purrsProvider.overrideWith((_) async => const <FeedItem>[]),
        usageProvider.overrideWith((_) async => const <Usage>[]),
        nodesProvider.overrideWith((_) async => const <MNode>[]),
        accountsProvider.overrideWith((_) async => const <Account>[]),
        wsConnectedProvider.overrideWith((_) => Stream.value(true)),
        apiProvider.overrideWithValue(api),
      ],
      child: const MaterialApp(
        home: Scaffold(body: SizedBox(width: 280, child: LeftPane())),
      ),
    ),
  );
  await t.pumpAndSettle();
}

ProviderContainer _container(WidgetTester t) => ProviderScope.containerOf(t.element(find.byType(LeftPane)));

void main() {
  final meow = Project(id: 'p1', name: 'meow', upstreamKind: 'github');
  final woof = Project(id: 'p2', name: 'woof');

  testWidgets('a secondary tap on a project row offers Settings and Remove', (t) async {
    await _pumpPane(t, _ProjectsApi([meow, woof]));
    await t.tap(find.text('meow'), buttons: kSecondaryMouseButton);
    await t.pumpAndSettle();
    expect(find.text('Settings'), findsOneWidget);
    expect(find.text('Remove'), findsOneWidget);
  });

  testWidgets('Settings opens the project on its Settings tab', (t) async {
    await _pumpPane(t, _ProjectsApi([meow, woof]));
    await t.tap(find.text('meow'), buttons: kSecondaryMouseButton);
    await t.pumpAndSettle();
    await t.tap(find.text('Settings'));
    await t.pumpAndSettle();
    final sel = _container(t).read(selectionProvider);
    expect(sel.view, AppView.projectSettings);
    expect(sel.id, 'p1');
  });

  testWidgets('Remove names the project, says what goes and keeps Cancel as the default', (t) async {
    final api = _ProjectsApi([meow, woof]);
    await _pumpPane(t, api);
    await t.tap(find.text('meow'), buttons: kSecondaryMouseButton);
    await t.pumpAndSettle();
    await t.tap(find.text('Remove'));
    await t.pumpAndSettle();
    expect(find.text('Remove meow?'), findsOneWidget);
    expect(find.textContaining('its cats, canvas, tasks and the local copy of the repository'), findsOneWidget);
    expect(find.textContaining('The GitHub repository is not touched.'), findsOneWidget);
    expect(t.widget<TextButton>(find.widgetWithText(TextButton, 'Cancel')).autofocus, isTrue);
    expect(api.deleted, isEmpty);
  });

  testWidgets('Cancel leaves the project alone', (t) async {
    final api = _ProjectsApi([meow, woof]);
    await _pumpPane(t, api);
    await t.tap(find.text('meow'), buttons: kSecondaryMouseButton);
    await t.pumpAndSettle();
    await t.tap(find.text('Remove'));
    await t.pumpAndSettle();
    await t.tap(find.text('Cancel'));
    await t.pumpAndSettle();
    expect(api.deleted, isEmpty);
    expect(find.text('meow'), findsOneWidget);
  });

  testWidgets('confirming deletes the project and moves a removed selection to another project', (t) async {
    final api = _ProjectsApi([meow, woof]);
    await _pumpPane(t, api);
    _container(t).read(selectionProvider.notifier).go(AppView.project, id: 'p1');
    await t.pumpAndSettle();
    await t.tap(find.text('meow'), buttons: kSecondaryMouseButton);
    await t.pumpAndSettle();
    await t.tap(find.text('Remove'));
    await t.pumpAndSettle();
    await t.tap(find.text('Remove project'));
    await t.pumpAndSettle();
    expect(api.deleted, ['p1']);
    expect(find.text('meow'), findsNothing);
    expect(find.text('woof'), findsOneWidget);
    final sel = _container(t).read(selectionProvider);
    expect(sel.view, AppView.project);
    expect(sel.id, 'p2');
  });

  testWidgets('removing the last project leaves the empty state', (t) async {
    final api = _ProjectsApi([meow]);
    await _pumpPane(t, api);
    _container(t).read(selectionProvider.notifier).go(AppView.projectGit, id: 'p1');
    await t.pumpAndSettle();
    await t.tap(find.text('meow'), buttons: kSecondaryMouseButton);
    await t.pumpAndSettle();
    await t.tap(find.text('Remove'));
    await t.pumpAndSettle();
    await t.tap(find.text('Remove project'));
    await t.pumpAndSettle();
    expect(_container(t).read(selectionProvider).view, AppView.empty);
  });

  testWidgets('a failed delete keeps the project and the selection', (t) async {
    final api = _ProjectsApi([meow, woof])..failDelete.add('p1');
    await _pumpPane(t, api);
    _container(t).read(selectionProvider.notifier).go(AppView.project, id: 'p1');
    await t.pumpAndSettle();
    await t.tap(find.text('meow'), buttons: kSecondaryMouseButton);
    await t.pumpAndSettle();
    await t.tap(find.text('Remove'));
    await t.pumpAndSettle();
    await t.tap(find.text('Remove project'));
    await t.pumpAndSettle();
    expect(find.text('meow'), findsOneWidget);
    expect(_container(t).read(selectionProvider).id, 'p1');
  });
}
