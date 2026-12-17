import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/mcp_server_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/settings/mcp_servers_tab.dart';

const _masked = McpServer(name: 'playwright', command: 'npx', args: ['@playwright/mcp@latest'], env: {'PLAYWRIGHT_MCP_EXECUTABLE_PATH': kMaskedSecret}, usedBy: 2);
const _revealed = McpServer(name: 'playwright', command: 'npx', args: ['@playwright/mcp@latest'], env: {'PLAYWRIGHT_MCP_EXECUTABLE_PATH': '/Applications/Chrome'}, usedBy: 2);

void main() {
  group('McpServerDraft', () {
    test('parses the API shape with masked values and used_by', () {
      final s = McpServer.fromJson({
        'name': 'playwright',
        'type': 'stdio',
        'command': 'npx',
        'args': ['a'],
        'env': {'K': kMaskedSecret},
        'used_by': 3,
      });
      expect(s.usedBy, 3);
      expect(s.env, {'K': kMaskedSecret});
      expect(s.target, 'npx a');
    });

    test('a masked value is sent back as is, so the stored secret is kept', () {
      final body = McpServerDraft.fromServer(_masked).toBody();
      expect(body['env'], {'PLAYWRIGHT_MCP_EXECUTABLE_PATH': kMaskedSecret});
    });

    test('the body sends the other transport empty', () {
      final d = McpServerDraft.fromServer(_revealed)..type = 'http';
      d.url = ' https://example.com/mcp ';
      final body = d.toBody();
      expect(body, containsPair('type', 'http'));
      expect(body, containsPair('command', ''));
      expect(body, containsPair('args', <String>[]));
      expect(body, containsPair('env', <String, String>{}));
      expect(body, containsPair('url', 'https://example.com/mcp'));
    });

    test('args are one per line, blanks dropped', () {
      final d = McpServerDraft(name: 'x', command: 'npx', argsText: ' a \n\n b\n');
      expect(d.args, ['a', 'b']);
    });

    test('validation: name rules, reserved name, required command or url', () {
      expect(McpServerDraft(name: 'Bad Name', command: 'npx').validate(), contains('Name'));
      expect(McpServerDraft(name: 'meowstro', command: 'npx').validate(), contains('reserved'));
      expect(McpServerDraft(name: 'pw').validate(), contains('Command'));
      expect(McpServerDraft(name: 'pw', type: 'http', url: 'ftp://x').validate(), contains('http'));
      expect(McpServerDraft(name: 'pw', type: 'http', url: 'https://x.dev/mcp').validate(), isNull);
    });

    test('validation: env keys must be present and unique', () {
      final noKey = McpServerDraft(name: 'pw', command: 'npx', env: [KeyValue('', 'v')]);
      expect(noKey.validate(), contains('need a key'));
      final dup = McpServerDraft(name: 'pw', command: 'npx', env: [KeyValue('A', '1'), KeyValue('A', '2')]);
      expect(dup.validate(), contains('unique'));
    });

    test('the Playwright preset is refused until its placeholders are filled in', () {
      final d = McpServerDraft.playwright();
      expect(d.args, ['@playwright/mcp@latest', '--extension', '--user-data-dir', kPlaywrightProfile]);
      expect(d.validate(), contains('placeholder'));
      d.argsText = d.argsText.replaceAll(kPlaywrightProfile, '/Users/me/pw-profile');
      d.env.first.value = '/Applications/Google Chrome.app';
      expect(d.validate(), isNull);
      expect(d.toBody()['env'], {'PLAYWRIGHT_MCP_EXECUTABLE_PATH': '/Applications/Google Chrome.app'});
    });
  });

  testWidgets('edit loads the real secret values with reveal=true and saves them', (t) async {
    final api = _Api();
    t.view.physicalSize = const Size(1200, 1000);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(
      ProviderScope(
        overrides: [apiProvider.overrideWithValue(api)],
        child: const MaterialApp(home: Scaffold(body: McpServersTab())),
      ),
    );
    await t.pumpAndSettle();
    expect(find.text('2 cats'), findsOneWidget);

    await t.tap(find.byTooltip('Edit'));
    await t.pumpAndSettle();
    expect(api.reveals, ['playwright']);

    await t.tap(find.text('Save'));
    await t.pumpAndSettle();
    expect(api.puts.single.$1, 'playwright');
    expect(api.puts.single.$2['env'], {'PLAYWRIGHT_MCP_EXECUTABLE_PATH': '/Applications/Chrome'});
  });

  testWidgets('when reveal fails, saving sends the masked value so the stored one is kept', (t) async {
    final api = _Api()..failReveal = true;
    t.view.physicalSize = const Size(1200, 1000);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(
      ProviderScope(
        overrides: [apiProvider.overrideWithValue(api)],
        child: const MaterialApp(home: Scaffold(body: McpServersTab())),
      ),
    );
    await t.pumpAndSettle();
    await t.tap(find.byTooltip('Edit'));
    await t.pumpAndSettle();
    expect(find.textContaining('Could not load the secret values'), findsOneWidget);

    await t.tap(find.text('Save'));
    await t.pumpAndSettle();
    expect(api.puts.single.$2['env'], {'PLAYWRIGHT_MCP_EXECUTABLE_PATH': kMaskedSecret});
  });
}

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
  final reveals = <String>[];
  final puts = <(String, Json)>[];
  bool failReveal = false;

  @override
  Future<List<McpServer>> mcpServers() async => const [_masked];

  @override
  Future<McpServer> mcpServer(String name, {bool reveal = false}) async {
    if (!reveal) return _masked;
    reveals.add(name);
    if (failReveal) throw ApiException('boom');
    return _revealed;
  }

  @override
  Future<McpServer> putMcpServer(String name, Json body) async {
    puts.add((name, body));
    return _masked;
  }
}
