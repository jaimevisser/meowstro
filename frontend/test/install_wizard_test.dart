import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/settings/login_wizard.dart';

const missing = ProviderInfo(id: 'grok', name: 'Grok Build', installed: false, installHint: 'hint', installCommand: 'brew install --cask grok-build', methods: [LoginMethod(id: 'build', name: 'Build', isDefault: true)]);
const present = ProviderInfo(id: 'grok', name: 'Grok Build', methods: [LoginMethod(id: 'build', name: 'Build', isDefault: true)]);

class FakeInstallApi extends ApiClient {
  FakeInstallApi(this.results) : super('http://127.0.0.1:1', 'x');
  final List<Completer<InstallResult>> results;
  int installs = 0, logins = 0;
  final installed = <String>[];

  @override
  Future<InstallResult> installProvider(String id, {ApiCancel? cancel}) {
    installed.add(id);
    return results[installs++].future;
  }

  @override
  Future<Login> startLogin(Map<String, dynamic> body) async {
    logins++;
    return const Login(id: 'L1', state: 'failed', error: 'stop here');
  }

  @override
  Future<void> cancelLogin(String id) async {}
}

Future<void> open(WidgetTester t, FakeInstallApi api, ProviderInfo first) async {
  t.view.physicalSize = const Size(900, 900);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final ev = StreamController<ApiEvent>.broadcast();
  addTearDown(ev.close);
  var calls = 0;
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      eventStreamProvider.overrideWithValue(ev.stream),
      providersCatalogProvider.overrideWith((_) async => [calls++ == 0 ? first : present]),
      accountsProvider.overrideWith((_) => const <Account>[]),
    ],
    child: MaterialApp(home: Builder(builder: (c) => Scaffold(body: TextButton(onPressed: () => showDialog<void>(context: c, builder: (_) => const LoginWizardDialog()), child: const Text('open'))))),
  ));
  await t.tap(find.text('open'));
  await t.pumpAndSettle();
  await t.tap(find.text('Grok Build'));
  await t.pumpAndSettle();
}

void main() {
  test('ProviderInfo and InstallResult parse', () {
    expect(ProviderInfo.fromJson({'id': 'grok'}).installCommand, '');
    final r = InstallResult.fromJson({'ok': false, 'output': 'o', 'error': 'e', 'provider': {'id': 'grok', 'install_command': 'brew x'}});
    expect((r.ok, r.output, r.error, r.provider.installCommand), (false, 'o', 'e', 'brew x'));
  });

  testWidgets('shows the exact command, installs, and restarts the login on success', (t) async {
    final c = Completer<InstallResult>();
    final api = FakeInstallApi([c]);
    await open(t, api, missing);
    expect(find.byKey(const ValueKey('install-command')), findsOneWidget);
    expect(find.text('brew install --cask grok-build'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('install-button')));
    await t.pump();
    expect(find.textContaining('Installing'), findsOneWidget);
    expect(api.installed, ['grok']);
    c.complete(const InstallResult(ok: true, output: 'done', provider: present));
    await t.pumpAndSettle();
    expect(api.logins, 1);
  });

  testWidgets('a failed install shows the output and offers a retry', (t) async {
    final api = FakeInstallApi([Completer()..complete(const InstallResult(ok: false, output: 'Error: no cask', error: 'exit status 1', provider: missing))]);
    await open(t, api, missing);
    await t.tap(find.byKey(const ValueKey('install-button')));
    await t.pumpAndSettle();
    expect(find.textContaining('Error: no cask', findRichText: true), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
    expect(api.logins, 0);
  });

  testWidgets('without an install command only the hint shows', (t) async {
    final api = FakeInstallApi([]);
    await open(t, api, const ProviderInfo(id: 'grok', name: 'Grok Build', installed: false, installHint: 'hint here'));
    expect(find.text('hint here'), findsOneWidget);
    expect(find.byKey(const ValueKey('install-button')), findsNothing);
  });
}
