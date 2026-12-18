import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/knowledge_logic.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/knowledge/knowledge_page.dart';
import 'package:meowstro/ui/center/knowledge/logs_view.dart';
import 'package:meowstro/ui/center/knowledge/manuals_view.dart';

String _ymd(DateTime d) =>
    '${d.year}-${d.month.toString().padLeft(2, '0')}-${d.day.toString().padLeft(2, '0')}';

LogEntry _entry(
  String id, {
  required String date,
  required String cat,
  required String text,
  String project = 'p1',
  String scope = 'project',
}) => LogEntry(
  id: id,
  ts: DateTime.now().millisecondsSinceEpoch,
  date: date,
  cat: cat,
  text: text,
  project: scope == 'general' ? '' : project,
  scope: scope,
);

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
  final logCalls =
      <({String project, String scope, String cat, String q, String before})>[];
  List<LogEntry> pageOne = const [], pageTwo = const [];
  String? nextCursor;
  List<String> cats = const [];
  final added = <Json>[];
  bool truncateNext = false;
  final manualList = <ManualSummary>[];
  final bodies = <String, Manual>{};
  final puts = <String, String>{};
  final deleted = <String>[];
  Object? putError;

  @override
  Future<LogPage> knowledgeLogs({
    String project = '',
    String scope = '',
    String cat = '',
    String q = '',
    String before = '',
    int limit = 50,
  }) async {
    logCalls.add((
      project: project,
      scope: scope,
      cat: cat,
      q: q,
      before: before,
    ));
    return before.isEmpty
        ? LogPage(pageOne, nextCursor)
        : LogPage(pageTwo, null);
  }

  @override
  Future<LogWrite> addKnowledgeLog({
    required String text,
    required String scope,
    String project = '',
  }) async {
    added.add({'text': text, 'scope': scope, 'project': project});
    return LogWrite(
      _entry('new', date: _ymd(DateTime.now()), cat: 'User', text: text),
      truncateNext,
    );
  }

  @override
  Future<List<String>> knowledgeCats({String project = ''}) async => cats;

  @override
  Future<List<ManualSummary>> manuals() async => manualList;

  @override
  Future<Manual> manual(String name) async {
    final m = bodies[name];
    if (m == null) throw ApiException('unknown manual', status: 404);
    return m;
  }

  @override
  Future<Manual> putManual(String name, String body) async {
    if (putError != null) throw putError!;
    puts[name] = body;
    return Manual(name: name, body: body);
  }

  @override
  Future<void> deleteManual(String name) async => deleted.add(name);
}

Future<void> _pump(WidgetTester t, Widget child, _Api api) async {
  t.view.physicalSize = const Size(1000, 1000);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(
    ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        projectsProvider.overrideWith(
          (_) async => const [Project(id: 'p1', name: 'Meowstro')],
        ),
      ],
      child: MaterialApp(home: Scaffold(body: child)),
    ),
  );
  await t.pumpAndSettle();
}

void main() {
  test('manual names follow the server rule', () {
    expect(isValidManualName('a'), isTrue);
    expect(isValidManualName('deploy-checklist-2'), isTrue);
    expect(isValidManualName('a' * 64), isTrue);
    expect(isValidManualName('a' * 65), isFalse);
    expect(isValidManualName('Deploy'), isFalse);
    expect(isValidManualName('-deploy'), isFalse);
    expect(isValidManualName('deploy.md'), isFalse);
    expect(isValidManualName('deploy_x'), isFalse);
    expect(isValidManualName(''), isFalse);
  });

  test('entries group into runs by date and get day labels', () {
    final entries = [
      _entry('1', date: '2026-12-18', cat: 'A', text: 'x'),
      _entry('2', date: '2026-12-18', cat: 'B', text: 'y'),
      _entry('3', date: '2026-12-17', cat: 'A', text: 'z'),
    ];
    final groups = groupByDay(entries);
    expect(groups.map((g) => g.$1), ['2026-12-18', '2026-12-17']);
    expect(groups.first.$2, hasLength(2));
    final now = DateTime(2026, 12, 18, 10);
    expect(dayLabel('2026-12-18', now), 'Today');
    expect(dayLabel('2026-12-17', now), 'Yesterday');
    expect(dayLabel('2020-01-02', now), endsWith('Jan 2020'));
  });

  testWidgets(
    'a project log groups by day, filters by cat and loads older pages',
    (t) async {
      final today = _ymd(DateTime.now());
      final api = _Api()
        ..pageOne = [
          _entry('1', date: today, cat: 'Gearbox', text: 'Use WAL mode'),
          _entry('2', date: '2020-01-01', cat: 'Pixel', text: 'Sticky headers'),
        ]
        ..nextCursor = 'c1'
        ..pageTwo = [
          _entry('3', date: '2019-05-05', cat: 'Gearbox', text: 'Older note'),
        ]
        ..cats = ['Gearbox', 'Pixel'];
      await _pump(t, const LogsView(project: 'p1'), api);

      expect(find.text('Today'), findsOneWidget);
      expect(find.text('Use WAL mode'), findsOneWidget);
      expect(api.logCalls.first.project, 'p1');

      await t.tap(find.text('Load older'));
      await t.pumpAndSettle();
      expect(find.text('Older note'), findsOneWidget);
      expect(api.logCalls.last.before, 'c1');

      await t.tap(find.widgetWithText(ChoiceChip, 'Pixel'));
      await t.pumpAndSettle();
      expect(api.logCalls.last.cat, 'Pixel');
      expect(api.logCalls.last.project, 'p1');
    },
  );

  testWidgets('a note goes to the project and a cut note says so', (t) async {
    final api = _Api()..truncateNext = true;
    await _pump(t, const LogsView(project: 'p1'), api);

    await t.enterText(find.byType(TextField).first, 'Pinned headers stay put.');
    await t.tap(find.widgetWithText(FilledButton, 'Add'));
    await t.pumpAndSettle();

    expect(api.added.single, {
      'text': 'Pinned headers stay put.',
      'scope': 'project',
      'project': 'p1',
    });
    expect(find.text('Cut to 400 characters.'), findsOneWidget);
  });

  testWidgets('the Knowledge logs name each row\'s project and switch scope', (
    t,
  ) async {
    final today = _ymd(DateTime.now());
    final api = _Api()
      ..pageOne = [
        _entry('1', date: today, cat: 'Gearbox', text: 'Project note'),
        _entry(
          '2',
          date: today,
          cat: 'User',
          text: 'General note',
          scope: 'general',
        ),
      ];
    await _pump(t, const KnowledgePage(), api);

    expect(find.text('Meowstro'), findsOneWidget);
    expect(find.text('General note'), findsOneWidget);

    await t.tap(find.text('All logs'));
    await t.pumpAndSettle();
    await t.tap(find.text('Meowstro').last);
    await t.pumpAndSettle();
    expect(api.logCalls.last.project, 'p1');
  });

  testWidgets('an empty log explains what Knowledge is', (t) async {
    await _pump(t, const LogsView(allScopes: true), _Api());
    expect(
      find.textContaining('Knowledge is what the cats remember'),
      findsOneWidget,
    );
  });

  testWidgets(
    'a manual saves with its API error shown, and README has no delete',
    (t) async {
      final api = _Api()
        ..manualList.add(
          const ManualSummary(
            name: 'deploy',
            description: 'Use when shipping a build.',
          ),
        )
        ..bodies['README'] = const Manual(
          name: 'README',
          body: '# Index\n\nStart here.',
        )
        ..bodies['deploy'] = const Manual(
          name: 'deploy',
          description: 'Use when shipping a build.',
          body: '# Deploy\n\nUse when shipping a build.',
        );
      await _pump(t, const ManualsView(), api);

      expect(find.text('Start here.'), findsOneWidget);
      expect(find.byTooltip('Delete'), findsNothing);

      await t.tap(find.text('deploy'));
      await t.pumpAndSettle();
      await t.tap(find.widgetWithText(OutlinedButton, 'Edit'));
      await t.pumpAndSettle();
      api.putError = ApiException('the manual is over 64 KB', status: 413);
      await t.enterText(find.byType(TextField), 'too big');
      await t.tap(find.widgetWithText(FilledButton, 'Save'));
      await t.pumpAndSettle();

      expect(find.text('the manual is over 64 KB'), findsOneWidget);
      expect(api.puts, isEmpty);
    },
  );

  testWidgets(
    'a new manual needs a valid name and a body; deleting asks first',
    (t) async {
      final api = _Api()
        ..manualList.add(
          const ManualSummary(
            name: 'deploy',
            description: 'Use when shipping.',
          ),
        )
        ..bodies['deploy'] = const Manual(
          name: 'deploy',
          body: 'Use when shipping.',
        );
      await _pump(t, const ManualsView(), api);

      await t.tap(find.widgetWithText(OutlinedButton, 'New manual'));
      await t.pumpAndSettle();
      await t.enterText(find.byType(TextField).at(0), 'Deploy Checklist');
      await t.enterText(find.byType(TextField).at(1), 'Use when deploying.');
      await t.pumpAndSettle();
      expect(
        find.text(
          'Use lowercase letters, digits and dashes, 1 to 64 characters.',
        ),
        findsOneWidget,
      );
      expect(
        t
            .widget<FilledButton>(find.widgetWithText(FilledButton, 'Create'))
            .onPressed,
        isNull,
      );

      await t.enterText(find.byType(TextField).at(0), 'deploy-checklist');
      await t.pumpAndSettle();
      await t.tap(find.widgetWithText(FilledButton, 'Create'));
      await t.pumpAndSettle();
      expect(api.puts, {'deploy-checklist': 'Use when deploying.'});

      await t.tap(find.text('deploy'));
      await t.pumpAndSettle();
      await t.tap(find.byTooltip('Delete'));
      await t.pumpAndSettle();
      expect(api.deleted, isEmpty);
      await t.tap(find.widgetWithText(FilledButton, 'Delete'));
      await t.pumpAndSettle();
      expect(api.deleted, ['deploy']);
    },
  );
}
