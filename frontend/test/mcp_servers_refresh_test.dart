import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/agent/cat_mcp_servers.dart';
import 'package:meowstro/ui/home.dart';

/// A registry that a test can change behind the UI's back, as a REST call would.
class _Registry extends ApiClient {
  _Registry(this.servers) : super('http://127.0.0.1:1', 'x');
  List<McpServer> servers;
  int reads = 0;
  @override
  Future<List<McpServer>> mcpServers() async {
    reads++;
    return [...servers];
  }
}

const _playwright = McpServer(name: 'playwright', command: 'npx');
const _extra = McpServer(name: 'extra', command: 'uvx');

void main() {
  testWidgets('a server added outside the UI shows up in the cat dialog when it is opened again', (t) async {
    final api = _Registry([_playwright]);
    t.view.physicalSize = const Size(1200, 1000);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final cat = Agent(id: 'a1', name: 'Biscuit', settings: const {'mcp_servers': <String>[]});
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(api), projectsProvider.overrideWith((_) => const <Project>[])],
      child: MaterialApp(home: Scaffold(body: CatMcpServersChip(cat))),
    ));
    await t.pumpAndSettle();

    await t.tap(find.byKey(const ValueKey('cat-mcp-chip')));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('mcp-pick-playwright')), findsOneWidget);
    expect(find.byKey(const ValueKey('mcp-pick-extra')), findsNothing);
    await t.tap(find.text('Close'));
    await t.pumpAndSettle();

    api.servers = [_playwright, _extra];
    await t.tap(find.byKey(const ValueKey('cat-mcp-chip')));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('mcp-pick-extra')), findsOneWidget);
  });

  testWidgets('reconnecting the live connection refetches the MCP server registry', (t) async {
    final api = _Registry([_playwright]);
    final events = StreamController<ApiEvent>.broadcast();
    final status = StreamController<bool>.broadcast();
    addTearDown(() {
      events.close();
      status.close();
    });
    await _pumpLiveSync(t, api, events.stream, status.stream);
    expect(find.text('servers 1'), findsOneWidget);
    final readsBefore = api.reads;

    api.servers = [_playwright, _extra];
    status.add(true);
    await t.pumpAndSettle();
    expect(api.reads, greaterThan(readsBefore));
    expect(find.text('servers 2'), findsOneWidget);
  });

  testWidgets('an mcp_servers.changed event refetches the registry', (t) async {
    final api = _Registry([_playwright]);
    final events = StreamController<ApiEvent>.broadcast();
    final status = StreamController<bool>.broadcast();
    addTearDown(() {
      events.close();
      status.close();
    });
    await _pumpLiveSync(t, api, events.stream, status.stream);
    expect(find.text('servers 1'), findsOneWidget);

    api.servers = [_playwright, _extra];
    events.add(const ApiEvent(id: '1', type: 'mcp_servers.changed', payload: {'name': 'extra'}));
    await t.pumpAndSettle();
    expect(find.text('servers 2'), findsOneWidget);

    api.servers = [_playwright];
    events.add(const ApiEvent(id: '2', type: 'mcp_servers.changed', payload: {'name': 'extra', 'deleted': true}));
    await t.pumpAndSettle();
    expect(find.text('servers 1'), findsOneWidget);
  });
}

/// Pumps [LiveSync] over a fake registry and live streams; the child shows how many servers it sees.
Future<void> _pumpLiveSync(WidgetTester t, _Registry api, Stream<ApiEvent> events, Stream<bool> status) async {
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      eventStreamProvider.overrideWithValue(events),
      wsStatusProvider.overrideWithValue(status),
    ],
    child: MaterialApp(
      home: LiveSync(
        child: Consumer(builder: (ctx, ref, _) {
          final n = ref.watch(mcpServersProvider).value?.length ?? -1;
          return Text('servers $n');
        }),
      ),
    ),
  ));
  await t.pumpAndSettle();
}
