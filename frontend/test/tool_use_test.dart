import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/common/tool_use.dart';
import 'package:meowstro/ui/settings/tool_use_tab.dart';

class _FakeApi extends ApiClient {
  final windows = <int>[];
  final kinds = <String?>[];
  _FakeApi() : super('http://127.0.0.1:1', 'x');
  @override
  Future<ToolStats> toolStats({int days = 30, String? agentId, String? kind}) async {
    windows.add(days);
    kinds.add(kind);
    return ToolStats(
      days: days,
      tools: const [
        ToolStat(name: 'mcp__meowstro__send_message', calls: 3, cats: 2, avgResultChars: 2400, lastUsed: 0),
        ToolStat(name: 'mcp__meowstro__task_start', calls: 12, cats: 4, avgResultChars: 850, lastUsed: 0),
        ToolStat(name: 'Bash', calls: 12, cats: 1, avgResultChars: 12000, lastUsed: 0),
      ],
      neverCalled: const ['mcp__meowstro__canvas_add'],
    );
  }
}

void main() {
  test('splitToolName strips the meowstro prefix only', () {
    expect(splitToolName('mcp__meowstro__task_start'), ('mcp__meowstro__', 'task_start'));
    expect(splitToolName('Bash'), ('', 'Bash'));
  });

  test('formatChars: plain under 1000, one decimal under 10k, whole k above', () {
    expect(formatChars(850), '850');
    expect(formatChars(2000), '2k');
    expect(formatChars(2400), '2.4k');
    expect(formatChars(12000), '12k');
    expect(formatChars(12600), '13k');
  });

  test('sortedByCalls: most calls first, ties by name', () {
    final sorted = sortedByCalls(const [
      ToolStat(name: 'b', calls: 2),
      ToolStat(name: 'a', calls: 2),
      ToolStat(name: 'c', calls: 9),
    ]);
    expect(sorted.map((t) => t.name).toList(), ['c', 'a', 'b']);
  });

  test('ToolStats.fromJson tolerates missing fields', () {
    final s = ToolStats.fromJson({'tools': [{'name': 'Bash'}]});
    expect(s.days, 0);
    expect(s.tools.single.calls, 0);
    expect(s.neverCalled, isEmpty);
  });

  testWidgets('the table shows tools by calls and the never-called chips; the window selector refetches', (t) async {
    final api = _FakeApi();
    t.view.physicalSize = const Size(900, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(api)],
      child: const MaterialApp(home: Scaffold(body: ToolUseTab())),
    ));
    await t.pumpAndSettle();

    expect(api.windows, [30]);
    expect(find.textContaining('task_start'), findsOneWidget);
    expect(find.text('Bash'), findsOneWidget);
    expect(find.text('2.4k'), findsOneWidget);
    expect(find.text('12k'), findsOneWidget);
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
}
