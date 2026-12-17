import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/context/context_tab.dart';

class _FakeApi extends ApiClient {
  int loads = 0;
  bool fail = false;
  final AgentContext context;
  _FakeApi(this.context) : super('http://127.0.0.1:1', 'x');

  @override
  Future<AgentContext> agentContext(String id) async {
    loads++;
    if (fail) throw ApiException('cat not found', status: 404);
    return context;
  }
}

const _context = AgentContext(
  totalBytes: 40960,
  estTokens: 10240,
  layers: [
    ContextLayer(
      id: 'base',
      title: 'Base prompt',
      kind: 'node',
      source: 'meowstro',
      delivery: 'every turn',
      text: 'You are a cat.',
      bytes: 14,
    ),
    ContextLayer(
      id: 'role',
      title: 'Role',
      kind: 'node',
      source: 'agent:k1',
      delivery: 'first message',
      text: 'Review code.',
      bytes: 12,
    ),
    ContextLayer(
      id: 'agents',
      title: 'AGENTS.md',
      kind: 'repo_file',
      source: '/repo/AGENTS.md',
      delivery: 'provider-native',
      text: 'Use gofmt.',
      bytes: 65536 + 100,
      truncated: true,
    ),
  ],
);

Future<void> _pump(
  WidgetTester t,
  _FakeApi api, {
  String provider = 'claude',
}) async {
  t.view.physicalSize = const Size(900, 1200);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(
    ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        accountsProvider.overrideWith(
          (_) async => [Account(id: 'acc1', provider: provider, label: 'work')],
        ),
      ],
      child: const MaterialApp(
        home: Scaffold(
          body: ContextTab(Agent(id: 'k1', name: 'Biscuit', accountId: 'acc1')),
        ),
      ),
    ),
  );
  await t.pumpAndSettle();
}

void main() {
  testWidgets(
    'the context lists layers by section with delivery and truncation; a layer expands into its text; Refresh reloads',
    (t) async {
      final api = _FakeApi(_context);
      await _pump(t, api);

      expect(api.loads, 1);
      expect(find.text('~10.2k tokens · 40 KB in total'), findsOneWidget);
      expect(find.text('Sent by Meowstro'), findsOneWidget);
      expect(find.text('Repo files (loaded by the provider)'), findsOneWidget);
      expect(find.text('Provider memory'), findsOneWidget);
      expect(find.text('every turn'), findsOneWidget);
      expect(find.text('truncated'), findsOneWidget);

      expect(find.text('You are a cat.'), findsNothing);
      await t.tap(find.text('Base prompt'));
      await t.pumpAndSettle();
      expect(find.text('You are a cat.'), findsOneWidget);

      await t.tap(find.byKey(const ValueKey('context-refresh')));
      await t.pumpAndSettle();
      expect(api.loads, 2);
    },
  );

  testWidgets(
    'copilot and agy say provider memory is not available; an error offers a retry',
    (t) async {
      final api = _FakeApi(
        const AgentContext(
          layers: [ContextLayer(id: 'base', title: 'Base prompt', text: 'hi')],
        ),
      );
      await _pump(t, api, provider: 'copilot');
      expect(
        find.textContaining('Not available for Copilot accounts'),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('section-repo_file')), findsNothing);

      api.fail = true;
      await t.tap(find.byKey(const ValueKey('context-refresh')));
      await t.pumpAndSettle();
      expect(
        find.text('Could not load the context: cat not found'),
        findsOneWidget,
      );

      api.fail = false;
      await t.tap(find.byKey(const ValueKey('context-retry')));
      await t.pumpAndSettle();
      expect(find.text('Base prompt'), findsOneWidget);
    },
  );
}
