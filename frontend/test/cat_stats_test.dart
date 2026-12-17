import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/agent/cat_stats_tab.dart';

class _FakeApi extends ApiClient {
  final agentIds = <String?>[];
  final patches = <(String, Json)>[];
  _FakeApi() : super('http://127.0.0.1:1', 'x');
  @override
  Future<ToolStats> toolStats({int days = 30, String? agentId, String? kind, String sort = ''}) async {
    agentIds.add(agentId);

    return const ToolStats(
      days: 30,
      tools: [
        ToolStat(name: 'mcp__meowstro__task_start', calls: 4, cats: 1, avgResultChars: 850, enabled: true),
        ToolStat(name: 'mcp__meowstro__canvas_add', calls: 0, enabled: true),
      ],
      enabledUnused: ['canvas_add'],
    );
  }

  @override
  Future<void> patchAgent(String id, Json body) async => patches.add((id, body));
}

void main() {
  testWidgets('a cat\'s stats show its own table and the enabled-but-unused toys; turning one off patches its toys', (t) async {
    final api = _FakeApi();
    t.view.physicalSize = const Size(900, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        toysProvider.overrideWith((_) async => const ToyCatalog([Toy(name: 'canvas_add'), Toy(name: 'task_start')], {})),
      ],
      child: const MaterialApp(home: Scaffold(body: CatStatsTab(Agent(id: 'k1', name: 'Biscuit')))),
    ));
    await t.pumpAndSettle();

    expect(api.agentIds, ['k1']);
    expect(find.textContaining('task_start'), findsOneWidget);
    expect(find.text('Enabled but unused in 30 days'), findsOneWidget);
    expect(find.byKey(const ValueKey('unused-canvas_add')), findsOneWidget);

    await t.tap(find.byKey(const ValueKey('disable-canvas_add')));
    await t.pumpAndSettle();
    expect(api.patches, hasLength(1));
    expect(api.patches.single.$1, 'k1');
    expect(api.patches.single.$2['settings'], {'disabled_toys': ['canvas_add']});
  });

  testWidgets('a Copilot cat shows its credits of the last 90 days; other cats show none', (t) async {
    final api = _FakeApi();
    t.view.physicalSize = const Size(900, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        toysProvider.overrideWith((_) async => const ToyCatalog([], {})),
      ],
      child: const MaterialApp(home: Scaffold(body: CatStatsTab(Agent(id: 'k1', name: 'Biscuit', creditsTotal: 12.4)))),
    ));
    await t.pumpAndSettle();
    expect(find.text('12.40 AI credits in the last 90 days'), findsOneWidget);

    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        toysProvider.overrideWith((_) async => const ToyCatalog([], {})),
      ],
      child: const MaterialApp(home: Scaffold(body: CatStatsTab(Agent(id: 'k1', name: 'Biscuit')))),
    ));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('cat-credits')), findsNothing);
  });
}
