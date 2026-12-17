import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/settings/local_model.dart';
import 'package:meowstro/ui/settings/local_model_panel.dart';
import 'package:meowstro/ui/settings/local_model_state_row.dart';
import 'package:meowstro/ui/settings/login_wizard.dart';

const installedModel = 'llama3.2:3b';
const suggested = 'qwen3:4b';

LocalSetup foundSetup() => const LocalSetup(
      found: true,
      models: [LocalInstalled(name: installedModel, sizeBytes: 2000000000)],
      suggested: [LocalSuggestion(name: suggested, sizeGb: 2.5, note: 'fits in 4 GB'), LocalSuggestion(name: installedModel, sizeGb: 2, installed: true)],
    );

const missingSetup = LocalSetup(found: false, installHint: 'brew install ollama');

class FakeLocalApi extends ApiClient {
  FakeLocalApi(this.setups) : super('http://127.0.0.1:1', 'x');
  final List<LocalSetup> setups;
  int setupCalls = 0;
  final pulls = <String>[], creates = <Map<String, dynamic>>[];
  int cancels = 0, starts = 0, stops = 0;
  Object? pullError;
  LocalModelStatus status = const LocalModelStatus(accountId: 'a1', state: 'ready', model: installedModel, idleStopInSecs: 180);

  @override
  Future<LocalSetup> localModelSetup() async {
    setupCalls++;
    return setups[(setupCalls - 1).clamp(0, setups.length - 1)];
  }

  @override
  Future<LocalModelStatus> localModel() async => status;

  @override
  Future<void> localModelPull(String model) async {
    if (pullError != null) throw pullError!;
    pulls.add(model);
  }

  @override
  Future<void> localModelPullCancel() async => cancels++;

  @override
  Future<void> localModelStart() async => starts++;

  @override
  Future<void> localModelStop() async => stops++;

  @override
  Future<Account> createAccount({required String provider, required String protocol, required String label, Json settings = const {}}) async {
    creates.add({'provider': provider, 'protocol': protocol, 'label': label, 'settings': settings});
    return Account(id: 'a1', provider: provider, protocol: protocol, label: 'Ollama');
  }
}

class Harness {
  Harness(this.api);
  final FakeLocalApi api;
  final events = StreamController<ApiEvent>.broadcast();
  bool done = false;

  void emitPull(Json payload) => events.add(ApiEvent(id: 'e', type: 'local_model.pull', payload: payload));
}

Future<Harness> pumpPanel(WidgetTester t, List<LocalSetup> setups) async {
  t.view.physicalSize = const Size(900, 900);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final h = Harness(FakeLocalApi(setups));
  addTearDown(h.events.close);
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(h.api),
      eventStreamProvider.overrideWithValue(h.events.stream),
      accountsProvider.overrideWith((_) => const <Account>[]),
      localModelStatusProvider.overrideWith((_) => h.api.status),
    ],
    child: MaterialApp(home: Scaffold(body: SingleChildScrollView(child: LocalModelPanel(onDone: () => h.done = true)))),
  ));
  await t.pumpAndSettle();
  return h;
}

void main() {
  testWidgets('Ollama missing: install line with a copyable hint, and Check again re-detects', (t) async {
    final h = await pumpPanel(t, [missingSetup, foundSetup()]);
    expect(find.text('Ollama is not installed. Install it with:'), findsOneWidget);
    expect(find.text('brew install ollama'), findsOneWidget);
    expect(find.byKey(const ValueKey('model-text')), findsNothing);
    await t.tap(find.byKey(const ValueKey('check-again')));
    await t.pumpAndSettle();
    expect(h.api.setupCalls, 2);
    expect(find.byKey(const ValueKey('model-text')), findsOneWidget);
    expect(find.text('Ollama is not installed. Install it with:'), findsNothing);
  });

  testWidgets('the copy button copies the install line', (t) async {
    String? copied;
    t.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.setData') copied = (call.arguments as Map)['text'] as String?;
      return null;
    });
    addTearDown(() => t.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, null));
    await pumpPanel(t, [missingSetup]);
    await t.tap(find.byTooltip('Copy'));
    await t.pump();
    expect(copied, 'brew install ollama');
  });

  testWidgets('pick an installed model: Add creates the account with the local-llm protocol and the model', (t) async {
    final h = await pumpPanel(t, [foundSetup()]);
    expect(find.text('Download (about 2.5 GB)'), findsNothing);
    await t.tap(find.byKey(const ValueKey('model-$installedModel')));
    await t.pump();
    expect(find.text('Add'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('local-action')));
    await t.pumpAndSettle();
    expect(h.api.pulls, isEmpty);
    expect(h.api.creates.single, {'provider': 'ollama', 'protocol': 'local-llm', 'label': 'Local: $installedModel', 'settings': {'model': installedModel}});
    expect(h.done, isTrue);
  });

  testWidgets('pick a suggestion that is not installed: download shows its size; progress; done adds the account', (t) async {
    final h = await pumpPanel(t, [foundSetup()]);
    await t.tap(find.byKey(const ValueKey('model-$suggested')));
    await t.pump();
    expect(find.text('Download (about 2.5 GB)'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('local-action')));
    await t.pump();
    expect(h.api.pulls, [suggested]);
    h.emitPull({'model': suggested, 'state': 'pulling', 'completed': 1000000000, 'total': 2000000000});
    await t.pump();
    expect(t.widget<LinearProgressIndicator>(find.byKey(const ValueKey('pull-progress'))).value, 0.5);
    expect(find.text('1 GB of 2 GB'), findsOneWidget);
    h.emitPull({'model': suggested, 'state': 'done', 'completed': 2000000000, 'total': 2000000000});
    await t.pumpAndSettle();
    expect(h.api.creates.single['settings'], {'model': suggested});
    expect(h.done, isTrue);
  });

  testWidgets('cancel stops the download: no account is added', (t) async {
    final h = await pumpPanel(t, [foundSetup()]);
    await t.tap(find.byKey(const ValueKey('model-$suggested')));
    await t.pump();
    await t.tap(find.byKey(const ValueKey('local-action')));
    await t.pump();
    expect(find.byKey(const ValueKey('pull-progress')), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('pull-cancel')));
    await t.pumpAndSettle();
    expect(h.api.cancels, 1);
    expect(find.byKey(const ValueKey('pull-progress')), findsNothing);
    expect(find.text('Download cancelled'), findsOneWidget);
    expect(h.api.creates, isEmpty);
    expect(h.done, isFalse);
  });

  testWidgets('a failed download shows the error inline and adds nothing', (t) async {
    final h = await pumpPanel(t, [foundSetup()]);
    await t.tap(find.byKey(const ValueKey('model-$suggested')));
    await t.pump();
    await t.tap(find.byKey(const ValueKey('local-action')));
    await t.pump();
    h.emitPull({'model': suggested, 'state': 'error', 'error': 'disk full'});
    await t.pump();
    expect(find.byKey(const ValueKey('local-error')), findsOneWidget);
    expect(find.text('disk full'), findsOneWidget);
    expect(find.byKey(const ValueKey('pull-progress')), findsNothing);
    expect(h.api.creates, isEmpty);
  });

  testWidgets('a refused download request is shown inline', (t) async {
    final h = await pumpPanel(t, [foundSetup()]);
    h.api.pullError = ApiException('one pull at a time', status: 409);
    await t.tap(find.byKey(const ValueKey('model-$suggested')));
    await t.pump();
    await t.tap(find.byKey(const ValueKey('local-action')));
    await t.pumpAndSettle();
    expect(find.text('one pull at a time'), findsOneWidget);
  });

  testWidgets('a typed model name wins; an unknown size is just Download', (t) async {
    final h = await pumpPanel(t, [foundSetup()]);
    await t.enterText(find.byKey(const ValueKey('model-text')), ' mistral:7b ');
    await t.pump();
    expect(find.text('Download'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('local-action')));
    await t.pump();
    expect(h.api.pulls, ['mistral:7b']);
  });

  testWidgets('the account row shows the state chip, Start/Stop and the memory note', (t) async {
    t.view.physicalSize = const Size(900, 500);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final api = FakeLocalApi([foundSetup()]);
    final ev = StreamController<ApiEvent>.broadcast();
    addTearDown(ev.close);
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(api), eventStreamProvider.overrideWithValue(ev.stream), localModelStatusProvider.overrideWith((_) => api.status)],
      child: MaterialApp(home: Scaffold(body: LocalModelStateRow(const Account(id: 'a1', provider: 'ollama', label: 'Ollama')))),
    ));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('local-state')), findsOneWidget);
    expect(find.text('ready'), findsOneWidget);
    expect(find.textContaining('Capped at about 4 GB'), findsOneWidget);
    expect(find.textContaining('stops after 3 min idle'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('local-stop')));
    await t.pumpAndSettle();
    expect(api.stops, 1);
    api.status = const LocalModelStatus(accountId: 'a1', state: 'stopped');
    ev.add(const ApiEvent(id: 'e', type: 'local_model.state', payload: {}));
    await t.pumpAndSettle();
    expect(find.text('stopped'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('local-start')));
    await t.pumpAndSettle();
    expect(api.starts, 1);
  });

  testWidgets('Add account offers Local model (Ollama) with no login, and opens the panel', (t) async {
    final api = FakeLocalApi([missingSetup]);
    t.view.physicalSize = const Size(900, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final ev = StreamController<ApiEvent>.broadcast();
    addTearDown(ev.close);
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        eventStreamProvider.overrideWithValue(ev.stream),
        providersCatalogProvider.overrideWith((_) async => const <ProviderInfo>[]),
        accountsProvider.overrideWith((_) => const <Account>[]),
      ],
      child: MaterialApp(home: Builder(builder: (c) => Scaffold(body: TextButton(onPressed: () => showDialog<void>(context: c, builder: (_) => const LoginWizardDialog()), child: const Text('open'))))),
    ));
    await t.tap(find.text('open'));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('local-model-option')));
    await t.pumpAndSettle();
    expect(find.text('Add local model'), findsOneWidget);
    expect(find.text('Ollama is not installed. Install it with:'), findsOneWidget);
    expect(find.textContaining('Login'), findsNothing);
  });

  test('the models tolerate absent fields', () {
    final s = LocalSetup.fromJson({});
    expect((s.found, s.installHint, s.state, s.models.isEmpty, s.suggested.isEmpty), (false, 'brew install ollama', 'stopped', true, true));
    expect(LocalSetup.fromJson({'binary': {'found': true}, 'suggested': [{'name': 'qwen3:4b'}]}).suggested.single.installed, isFalse);
    expect(LocalModelStatus.fromJson({}).state, 'stopped');
    expect(LocalModelStatus.fromJson({'account_id': 'a', 'state': 'ready', 'started_by_us': true, 'idle_stop_in_secs': 120}).startedByUs, isTrue);
    final p = LocalPullEvent.fromJson({'model': 'm', 'state': 'pulling', 'completed': 5});
    expect((p.model, p.completed, p.total, p.error), ('m', 5, 0, ''));
    expect(gbLabel(2.5), '2.5 GB');
    expect(gbLabel(4), '4 GB');
  });
}
