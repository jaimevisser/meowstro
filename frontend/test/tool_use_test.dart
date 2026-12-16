import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/tool_use.dart';
import 'package:meowstro/ui/settings/settings_screen.dart';
import 'package:meowstro/ui/settings/tool_use_tab.dart';

class _FakeApi extends ApiClient {
  final windows = <int>[];
  final kinds = <String?>[];
  _FakeApi() : super('http://127.0.0.1:1', 'x');
  @override
  Future<ToolStats> toolStats({int days = 30, String? agentId, String? kind, String sort = ''}) async {
    windows.add(days);
    kinds.add(kind);
    return ToolStats(
      days: days,
      totals: const ToolTotals(calls: 27, inputBytes: 3900, resultBytes: 161400),
      tools: const [
        ToolStat(
          name: 'mcp__meowstro__send_message',
          calls: 3,
          cats: 2,
          lastUsed: 0,
          totalResultBytes: 7200,
          avgResultBytes: 2400,
          maxResultBytes: 3000,
          totalInputBytes: 300,
          avgInputBytes: 100,
          maxInputBytes: 120,
        ),
        ToolStat(
          name: 'mcp__meowstro__task_start',
          calls: 12,
          cats: 4,
          lastUsed: 0,
          totalResultBytes: 10200,
          avgResultBytes: 850,
          maxResultBytes: 900,
          totalInputBytes: 2400,
          avgInputBytes: 200,
          maxInputBytes: 250,
        ),
        ToolStat(
          name: 'Bash',
          calls: 12,
          cats: 1,
          lastUsed: 0,
          totalResultBytes: 144000,
          avgResultBytes: 12000,
          maxResultBytes: 20000,
          totalInputBytes: 1200,
          avgInputBytes: 100,
          maxInputBytes: 100,
        ),
      ],
      neverCalled: const ['mcp__meowstro__canvas_add'],
    );
  }
}

class _Tab extends SettingsTabNotifier {
  _Tab(this.v);
  final int v;
  @override
  int build() => v;
}

/// The arrow shown on a sortable header (the key is `sort-<column>`): ▼ for descending, ▲ for ascending.
Finder _arrow(WidgetTester t, String key, [String arrow = '▼']) =>
    find.descendant(of: find.byKey(ValueKey(key)), matching: find.textContaining(arrow));

/// True when the rows whose names contain [names] appear top to bottom in that order.
bool _inOrder(WidgetTester t, List<String> names) {
  final ys = [for (final n in names) t.getTopLeft(find.textContaining(n)).dy];
  return [for (var i = 1; i < ys.length; i++) ys[i - 1] < ys[i]].every((ok) => ok);
}

void main() {
  test('splitToolName strips the meowstro prefix only', () {
    expect(splitToolName('mcp__meowstro__task_start'), ('mcp__meowstro__', 'task_start'));
    expect(splitToolName('Bash'), ('', 'Bash'));
  });

  test('formatBytes: B under 1000, one decimal under 10 KB, whole KB above, MB from a million', () {
    expect(formatBytes(850), '850 B');
    expect(formatBytes(2000), '2 KB');
    expect(formatBytes(2400), '2.4 KB');
    expect(formatBytes(12600), '13 KB');
    expect(formatBytes(1500000), '1.5 MB');
  });

  test('sortedTools: by the chosen total, ties by name', () {
    const tools = [
      ToolStat(name: 'b', calls: 2, totalResultBytes: 10),
      ToolStat(name: 'a', calls: 2, totalResultBytes: 10),
      ToolStat(name: 'c', calls: 9, totalResultBytes: 1, totalInputBytes: 5),
    ];
    expect(sortedTools(tools, ToolColumn.calls).map((t) => t.name).toList(), ['c', 'a', 'b']);
    expect(sortedTools(tools, ToolColumn.resultTotal).map((t) => t.name).toList(), ['a', 'b', 'c']);
    expect(sortedTools(tools, ToolColumn.inputTotal).map((t) => t.name).toList(), ['c', 'a', 'b']);
    expect(sortedTools(tools, ToolColumn.calls, descending: false).map((t) => t.name).toList(), ['a', 'b', 'c']);
  });

  test('ToolStats.fromJson reads the byte fields and totals; missing fields fall back to zero', () {
    final s = ToolStats.fromJson({
      'sort': 'result_bytes',
      'totals': {'calls': 2, 'input_bytes': 30, 'result_bytes': 400},
      'tools': [
        {'name': 'Bash', 'total_result_bytes': 400, 'max_input_bytes': 7},
      ],
    });
    expect(s.sort, 'result_bytes');
    expect(s.totals.resultBytes, 400);
    expect(s.tools.single.totalResultBytes, 400);
    expect(s.tools.single.maxInputBytes, 7);
    final empty = ToolStats.fromJson({'tools': [{'name': 'Bash'}]});
    expect(empty.days, 0);
    expect(empty.totals.calls, 0);
    expect(empty.tools.single.calls, 0);
    expect(empty.neverCalled, isEmpty);
  });

  testWidgets('the table shows tools by calls and the never-called chips; the window selector refetches', (t) async {
    final api = _FakeApi();
    t.view.physicalSize = const Size(900, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(api)],
      child: const MaterialApp(home: Scaffold(body: ToolUseSection())),
    ));
    await t.pumpAndSettle();

    expect(api.windows, [30]);
    expect(find.textContaining('task_start'), findsOneWidget);
    expect(find.text('Bash'), findsOneWidget);
    expect(find.text('2.4 KB'), findsNWidgets(2)); // send_message's average result and task_start's total input
    expect(find.text('12 KB'), findsOneWidget);
    expect(find.text('Max input'), findsOneWidget);
    expect(find.text('27 calls · 161 KB of results · 3.9 KB of input'), findsOneWidget);
    expect(find.text('Never called in 30 days'), findsOneWidget);
    expect(find.byKey(const ValueKey('never-mcp__meowstro__canvas_add')), findsOneWidget);
    expect(find.text('canvas_add'), findsOneWidget);

    // most calls first; equal calls sort by name ("Bash" before "mcp__meowstro__task_start")
    final bashY = t.getTopLeft(find.text('Bash')).dy;
    final taskY = t.getTopLeft(find.textContaining('task_start')).dy;
    final sendY = t.getTopLeft(find.textContaining('send_message')).dy;
    expect(bashY < taskY && taskY < sendY, isTrue);

    await t.tap(find.byKey(const ValueKey('window-7')));
    await t.pumpAndSettle();
    expect(api.windows, [30, 7]);
    expect(find.text('Never called in 7 days'), findsOneWidget);

    await t.tap(find.text('Kittens'));
    await t.pumpAndSettle();
    expect(api.kinds.last, 'kitten');
    expect(api.kinds.first, isNull);
  });

  testWidgets('sorting by a header sorts the rows locally and flips the direction; the default is calls, most first', (t) async {
    final api = _FakeApi();
    t.view.physicalSize = const Size(900, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(api)],
      child: const MaterialApp(home: Scaffold(body: ToolUseSection())),
    ));
    await t.pumpAndSettle();

    // default: calls, most first, the Calls header shows a down arrow
    expect(_arrow(t, 'sort-calls'), findsOneWidget);
    // a new column sorts descending first: input totals task_start 2400, Bash 1200, send_message 300
    await t.tap(find.byKey(const ValueKey('sort-inputTotal')));
    await t.pumpAndSettle();
    expect(_arrow(t, 'sort-inputTotal', '▼'), findsOneWidget);
    expect(_arrow(t, 'sort-calls'), findsNothing);
    expect(_inOrder(t, ['task_start', 'Bash', 'send_message']), isTrue);
    // clicking the same header again flips to ascending
    await t.tap(find.byKey(const ValueKey('sort-inputTotal')));
    await t.pumpAndSettle();
    expect(_arrow(t, 'sort-inputTotal', '▲'), findsOneWidget);
    expect(_inOrder(t, ['send_message', 'Bash', 'task_start']), isTrue);
    // the name column starts ascending
    await t.tap(find.byKey(const ValueKey('sort-name')));
    await t.pumpAndSettle();
    expect(_inOrder(t, ['Bash', 'send_message', 'task_start']), isTrue);
    // the table does not refetch: sorting is local
    expect(api.windows, [30]);
  });

  testWidgets('a narrow table hides the cats, max input and last used columns', (t) async {
    final api = _FakeApi();
    t.view.physicalSize = const Size(600, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(api)],
      child: const MaterialApp(home: Scaffold(body: ToolUseSection())),
    ));
    await t.pumpAndSettle();

    expect(find.text('Avg input'), findsOneWidget);
    expect(find.text('Max input'), findsNothing);
    expect(find.text('Cats'), findsNothing);
    expect(find.text('Last used'), findsNothing);
  });

  testWidgets('Tool use lives in Settings > Toybox, not in a tab of its own', (t) async {
    final api = _FakeApi();
    t.view.physicalSize = const Size(1000, 1200);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        settingsTabProvider.overrideWith(() => _Tab(1)),
        toysProvider.overrideWith((_) => const ToyCatalog([], {})),
        nodesProvider.overrideWith((_) => const <MNode>[]),
        accountsProvider.overrideWith((_) => const <Account>[]),
        providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
        usageProvider.overrideWith((_) => const <Usage>[]),
      ],
      child: const MaterialApp(home: Scaffold(body: SettingsScreen())),
    ));
    await t.pumpAndSettle();

    expect(find.text('Toy use'), findsNothing);
    expect(find.text('Tool use'), findsOneWidget);
    expect(find.byKey(const ValueKey('sort-calls')), findsOneWidget);
  });
}
