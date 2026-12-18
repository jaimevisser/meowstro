import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/labeled.dart';
import 'package:meowstro/ui/center/canvas/canvas_card.dart';
import 'package:meowstro/ui/center/canvas/canvas_paint.dart';
import 'package:meowstro/ui/center/canvas/canvas_view.dart';
import 'package:meowstro/ui/settings/purrvisor_form.dart';
import 'package:meowstro/ui/settings/spawn_screen.dart';

class _Cv extends CanvasNotifier {
  _Cv(super.id);
  @override
  Future<CanvasData> build() async => const CanvasData([], []);
}

class _CvWithNote extends CanvasNotifier {
  _CvWithNote(super.id, this.text);
  final String text;
  @override
  Future<CanvasData> build() async => CanvasData([CanvasItem(id: 'n1', projectId: 'p1', type: 'note', x: 40, y: 40, w: 260, h: 170, data: {'title': 'Long', 'text': text})], const []);
}

class _CvTwo extends CanvasNotifier {
  _CvTwo(super.id);
  @override
  Future<CanvasData> build() async => const CanvasData([
        CanvasItem(id: 'n1', projectId: 'p1', type: 'note', x: 40, y: 40, w: 260, h: 170, data: {'title': 'One', 'text': 'first'}),
        CanvasItem(id: 'n2', projectId: 'p1', type: 'note', x: 400, y: 40, w: 260, h: 170, data: {'title': 'Two', 'text': 'second'}),
      ], []);
}

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
  final added = <Json>[];
  final patches = <Json>[];
  final edges = <Json>[];
  Object? patchError;
  @override
  Future<CanvasEdge> addCanvasEdge(String projectId, Json body) async {
    edges.add(body);
    return CanvasEdge(id: 'e1', projectId: projectId, from: '${body['from_item']}', to: '${body['to_item']}');
  }

  @override
  Future<CanvasItem> addCanvasItem(String projectId, Json body) async {
    added.add(body);
    return CanvasItem(id: 'added-${added.length}', projectId: projectId, type: '${body['type']}', x: (body['x'] as num).toDouble(), y: (body['y'] as num).toDouble(), data: Map<String, dynamic>.from(body['data'] as Map));
  }

  @override
  Future<void> patchAgent(String id, Json body) async {
    if (patchError != null) throw patchError!;
    patches.add(body);
  }
}

void main() {
  testWidgets('adding a note creates it at once, no dialog, title in edit mode, no pencil on the card', (t) async {
    t.view.physicalSize = const Size(1300, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api();
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        canvasProvider('p1').overrideWith(() => _Cv('p1')),
        agentsProvider.overrideWith((_) => const <Agent>[]),
        projectsProvider.overrideWith((_) => const <Project>[]),
      ],
      child: const MaterialApp(home: Scaffold(body: CanvasView('p1'))),
    ));
    await t.pumpAndSettle();
    await t.tap(find.byTooltip('Add note'));
    await t.pumpAndSettle();
    expect(find.byType(AlertDialog), findsNothing);
    expect(api.added.single['type'], 'note');
    expect(api.added.single['data'], {'title': 'New note', 'text': ''});
    // the title is an open editor with the placeholder selected, ready to be typed over
    final field = t.widget<TextField>(find.byType(TextField).first);
    expect(field.controller!.text, 'New note');
    expect(field.controller!.selection, const TextSelection(baseOffset: 0, extentOffset: 8));
    expect(find.byIcon(Icons.edit_outlined), findsNothing);
    // other types keep their dialog
    await t.tap(find.byTooltip('Add diagram'));
    await t.pumpAndSettle();
    expect(find.byType(AlertDialog), findsOneWidget);
  });

  testWidgets('right-click on empty space adds a card at the click point; right-click a card links or deletes it', (t) async {
    t.view.physicalSize = const Size(1300, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api();
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        canvasProvider('p1').overrideWith(() => _CvTwo('p1')),
        agentsProvider.overrideWith((_) => const <Agent>[]),
        projectsProvider.overrideWith((_) => const <Project>[]),
      ],
      child: const MaterialApp(home: Scaffold(body: CanvasView('p1'))),
    ));
    await t.pumpAndSettle();

    // empty space: the menu offers the five card types; the new note's top-left lands on the click (pan 60,60, scale 1)
    final origin = t.getTopLeft(find.byWidgetPredicate((w) => w is CustomPaint && w.painter is DotsPainter));
    final click = origin + const Offset(500, 400);
    final mouse = TestPointer(2, PointerDeviceKind.mouse);
    await t.sendEventToBinding(mouse.hover(click));
    await t.sendEventToBinding(mouse.down(click, buttons: kSecondaryMouseButton));
    await t.sendEventToBinding(mouse.up());
    await t.pumpAndSettle();
    expect(find.text('Add diagram'), findsOneWidget);
    await t.tap(find.text('Add note'));
    await t.pumpAndSettle();
    expect(api.added.single['type'], 'note');
    expect(api.added.single['x'], 440);
    expect(api.added.single['y'], 340);

    // a card: link enters pick mode; Esc cancels it; then link again and click the target
    final one = find.byType(CanvasCard).first;
    await t.sendEventToBinding(mouse.down(t.getCenter(one), buttons: kSecondaryMouseButton));
    await t.sendEventToBinding(mouse.up());
    await t.pumpAndSettle();
    await t.tap(find.text('Link to…'));
    await t.pumpAndSettle();
    await t.sendKeyEvent(LogicalKeyboardKey.escape);
    await t.pumpAndSettle();
    await t.tap(find.text('second'));
    await t.pumpAndSettle();
    expect(api.edges, isEmpty);

    await t.sendEventToBinding(mouse.down(t.getCenter(one), buttons: kSecondaryMouseButton));
    await t.sendEventToBinding(mouse.up());
    await t.pumpAndSettle();
    await t.tap(find.text('Link to…'));
    await t.pumpAndSettle();
    await t.tap(find.text('second'));
    await t.pumpAndSettle();
    expect(api.edges.single, {'from_item': 'n1', 'to_item': 'n2', 'label': ''});
  });

  testWidgets('wheel over a long note scrolls the note; ctrl/cmd + wheel over it zooms the canvas', (t) async {
    t.view.physicalSize = const Size(1300, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final long = List.generate(60, (i) => 'line $i of a long note').join('\n');
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(_Api()),
        canvasProvider('p1').overrideWith(() => _CvWithNote('p1', long)),
        agentsProvider.overrideWith((_) => const <Agent>[]),
        projectsProvider.overrideWith((_) => const <Project>[]),
      ],
      child: const MaterialApp(home: Scaffold(body: CanvasView('p1'))),
    ));
    await t.pumpAndSettle();
    final noteScroll = find.descendant(of: find.byType(CanvasCard), matching: find.byType(Scrollable)).first;
    final mouse = TestPointer(1, PointerDeviceKind.mouse);
    await t.sendEventToBinding(mouse.hover(t.getCenter(find.byType(CanvasCard))));

    await t.sendEventToBinding(mouse.scroll(const Offset(0, 60)));
    await t.pumpAndSettle();
    expect(t.state<ScrollableState>(noteScroll).position.pixels, greaterThan(0));
    expect(find.text('100%'), findsOneWidget);

    final before = t.state<ScrollableState>(noteScroll).position.pixels;
    await t.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
    await t.sendEventToBinding(mouse.scroll(const Offset(0, -120)));
    await t.pumpAndSettle();
    await t.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
    expect(t.state<ScrollableState>(noteScroll).position.pixels, before);
    expect(find.text('100%'), findsNothing);
  });

  Future<_Api> openForm(WidgetTester t, Agent? a, {Object? error}) async {
    t.view.physicalSize = const Size(1200, 1600);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = _Api()..patchError = error;
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        agentsProvider.overrideWith((_) => [?a]),
        projectsProvider.overrideWith((_) => const [Project(id: 'p1', name: 'Alpha'), Project(id: 'p2', name: 'Beta'), Project(id: 'p3', name: 'Gamma')]),
        accountsProvider.overrideWith((_) => const <Account>[]),
        nodesProvider.overrideWith((_) => const <MNode>[]),
        providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
        toysProvider.overrideWith((_) => const ToyCatalog([], {})),
      ],
      child: MaterialApp(home: Scaffold(body: PurrvisorFormScreen(agentId: a?.id))),
    ));
    await t.pumpAndSettle();
    return api;
  }

  testWidgets('kitten: its project is checked and locked, others can be added and are saved with the lock', (t) async {
    final api = await openForm(t, const Agent(id: 'k1', name: 'Biscuit', projectId: 'p1', projectIds: ['p1']));
    expect(find.text('Applies from the next turn.', findRichText: true), findsNothing); // kitten hint is longer
    expect(find.textContaining('Applies from the next turn'), findsOneWidget);
    final locked = t.widget<FilterChip>(find.widgetWithText(FilterChip, 'Alpha'));
    expect(locked.selected, isTrue);
    expect(locked.onSelected, isNull);
    await t.tap(find.widgetWithText(FilterChip, 'Beta'));
    await t.pump();
    await t.tap(find.text('Save'));
    await t.pumpAndSettle();
    expect((api.patches.single['project_ids'] as List).toSet(), {'p1', 'p2'});
  });

  testWidgets('purrvisor: the last project cannot be unchecked; the list replaces its access', (t) async {
    final api = await openForm(t, const Agent(id: 'pv', name: 'Boss', kind: 'purrvisor', projectIds: ['p1', 'p3']));
    expect(t.widget<FilterChip>(find.widgetWithText(FilterChip, 'Alpha')).onSelected, isNotNull);
    await t.tap(find.widgetWithText(FilterChip, 'Alpha'));
    await t.pump();
    expect(t.widget<FilterChip>(find.widgetWithText(FilterChip, 'Gamma')).onSelected, isNull, reason: 'the only project left');
    await t.tap(find.text('Save'));
    await t.pumpAndSettle();
    expect(api.patches.single['project_ids'], ['p3']);
  });

  testWidgets('purrvisor: the first project is primary; choosing another moves it to the front of the saved list', (t) async {
    final api = await openForm(t, const Agent(id: 'pv', name: 'Boss', kind: 'purrvisor', projectIds: ['p1', 'p2']));
    expect(find.text('Primary project'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey<String?>('p1')));
    await t.pumpAndSettle();
    await t.tap(find.text('Beta').last);
    await t.pumpAndSettle();
    await t.tap(find.text('Save'));
    await t.pumpAndSettle();
    expect(api.patches.single['project_ids'], ['p2', 'p1']);
  });

  testWidgets('purrvisor create: needs a project before Create is enabled; the first pick is primary', (t) async {
    final api = await openForm(t, null);
    final create = find.widgetWithText(FilledButton, 'Create Purrvisor');
    expect(find.text('A Purrvisor needs at least one project.'), findsOneWidget);
    expect(t.widget<FilledButton>(create).onPressed, isNull);
    await t.tap(find.widgetWithText(FilterChip, 'Beta'));
    await t.pump();
    expect(find.text('A Purrvisor needs at least one project.'), findsNothing);
    expect(t.widget<FilledButton>(create).onPressed, isNotNull);
    expect(api.patches, isEmpty);
  });

  testWidgets('purrvisor: its worktree path is shown in its settings', (t) async {
    await openForm(t, const Agent(id: 'pv', name: 'Boss', kind: 'purrvisor', projectIds: ['p1'], branch: 'purrvisor/boss-1', worktreePath: '/wt/boss'));
    expect(find.byWidgetPredicate((w) => w is SelectableText && w.data == '/wt/boss'), findsOneWidget);
  });

  testWidgets('an API error on save is shown', (t) async {
    await openForm(t, const Agent(id: 'pv', name: 'Boss', kind: 'purrvisor', projectIds: ['p1']), error: ApiException('unknown project', status: 400));
    await t.tap(find.text('Save'));
    await t.pumpAndSettle();
    expect(find.textContaining('unknown project'), findsOneWidget);
  });

  testWidgets('kitten settings show its Project row; purrvisor settings do not (access chips cover it)', (t) async {
    await openForm(t, const Agent(id: 'k1', name: 'Biscuit', projectId: 'p1', projectIds: ['p1']));
    expect(find.text('Project'), findsOneWidget);
    expect(find.text('Alpha'), findsNWidgets(2), reason: 'the relations row and its access chip');
  });

  testWidgets('purrvisor: no Project row even when a project_id is set', (t) async {
    await openForm(t, const Agent(id: 'pv', name: 'Boss', kind: 'purrvisor', projectId: 'p1', projectIds: ['p1']));
    expect(find.text('Project'), findsNothing);
    expect(find.text('Project access'), findsOneWidget);
    expect(find.text('Alpha'), findsNWidgets(2), reason: 'the access chip and the primary project');
  });

  testWidgets('spawn: a Purrvisor needs a project before it can be spawned', (t) async {
    t.view.physicalSize = const Size(1200, 1600);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(_Api()),
        projectsProvider.overrideWith((_) => const [Project(id: 'p1', name: 'Alpha', replicas: [Replica('n1', 'macbook', 0)])]),
        accountsProvider.overrideWith((_) => const <Account>[]),
        nodesProvider.overrideWith((_) => const <MNode>[]),
        providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
        toysProvider.overrideWith((_) => const ToyCatalog([], {})),
      ],
      child: MaterialApp(home: Scaffold(body: SpawnScreen())),
    ));
    await t.pumpAndSettle();
    final spawn = find.widgetWithText(FilledButton, 'Spawn');
    expect(t.widget<FilledButton>(spawn).onPressed, isNotNull, reason: 'a kitten may have no project');
    await t.tap(find.text('Purrvisor'));
    await t.pumpAndSettle();
    expect(t.widget<FilledButton>(spawn).onPressed, isNull);
    expect(find.text('A Purrvisor needs a project; it works in its worktree.'), findsOneWidget);
    await t.tap(find.descendant(of: find.byType(Labeled).at(1), matching: find.byType(DropdownButtonFormField<String>)));
    await t.pumpAndSettle();
    await t.tap(find.text('Alpha').last);
    await t.pumpAndSettle();
    expect(t.widget<FilledButton>(spawn).onPressed, isNotNull);
  });
}
