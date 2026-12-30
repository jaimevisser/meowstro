import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/secret_logic.dart';
import 'package:meowstro/ui/settings/secrets_section.dart';

/// A fake vault behind the typed client: keeps the rows in memory, records each call, and answers the errors a test asks for.
/// Values are accepted and dropped, like the node: they never come back.
class FakeVault extends ApiClient {
  FakeVault() : super('http://127.0.0.1:1', 'x');
  final List<VaultSecret> rows = [];
  final listScopes = <String?>[];
  final creates = <Map<String, dynamic>>[];
  final createScopes = <String?>[];
  final updates = <(String, Map<String, dynamic>)>[];
  final deletes = <String>[];
  ApiException? createError;
  int _n = 0;

  @override
  Future<List<VaultSecret>> secrets({String? project}) async {
    listScopes.add(project);
    return [
      for (final s in rows)
        if (s.projectId == (project ?? '')) s,
    ];
  }

  @override
  Future<VaultSecret> createSecret(Json body, {String? project}) async {
    creates.add(Map<String, dynamic>.from(body));
    createScopes.add(project);
    if (createError != null) throw createError!;
    final s = VaultSecret(
      id: 'v${++_n}',
      projectId: project ?? '',
      name: body['name'] as String,
      description: (body['description'] as String?) ?? '',
      expose: (body['expose'] as bool?) ?? true,
      hasValue: body.containsKey('value'),
    );
    rows.add(s);
    return s;
  }

  @override
  Future<VaultSecret> updateSecret(String id, Json body) async {
    updates.add((id, Map<String, dynamic>.from(body)));
    final i = rows.indexWhere((s) => s.id == id);
    final o = rows[i];
    final n = VaultSecret(
      id: id,
      projectId: o.projectId,
      name: o.name,
      description: (body['description'] as String?) ?? o.description,
      expose: (body['expose'] as bool?) ?? o.expose,
      hasValue: o.hasValue || body.containsKey('value'),
    );
    rows[i] = n;
    return n;
  }

  @override
  Future<void> deleteSecret(String id) async {
    deletes.add(id);
    rows.removeWhere((s) => s.id == id);
  }
}

const _value = 'ghp_s3cret-value-XYZ';

Future<void> _pump(
  WidgetTester t,
  Widget child, {
  required ApiClient api,
}) async {
  t.view.physicalSize = const Size(1440, 1400);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(
    ProviderScope(
      overrides: [apiProvider.overrideWithValue(api)],
      child: MaterialApp(
        home: Scaffold(
          body: SizedBox(
            width: 900,
            height: 1300,
            child: SingleChildScrollView(child: child),
          ),
        ),
      ),
    ),
  );
  await t.pumpAndSettle();
}

/// Every text the screen shows, editable fields included, so a test can prove a value is nowhere on screen.
Iterable<String> _visibleText(WidgetTester t) sync* {
  for (final w in t.widgetList<Text>(find.byType(Text))) {
    if (w.data != null) yield w.data!;
  }
  for (final e in t.widgetList<EditableText>(find.byType(EditableText))) {
    yield e.controller.text;
  }
}

void main() {
  group('rules', () {
    test('names follow the env var rule and the length cap', () {
      expect(secretNameError('GITHUB_TOKEN'), isNull);
      expect(secretNameError('A1_B2'), isNull);
      expect(secretNameError(''), isNotNull);
      expect(
        secretNameError('github_token'),
        isNotNull,
        reason: 'lower case is refused here',
      );
      expect(
        secretNameError('1TOKEN'),
        isNotNull,
        reason: 'must start with a letter',
      );
      expect(secretNameError('MY-TOKEN'), isNotNull);
      expect(secretNameError('A' * 65), isNotNull);
      expect(secretNameError('A' * 64), isNull);
    });

    test('a value over 64 KiB is refused; an empty one is not an error', () {
      expect(secretValueError(''), isNull);
      expect(secretValueError('x' * 65536), isNull);
      expect(secretValueError('x' * 65537), isNotNull);
    });

    test('the masked text never carries the value', () {
      expect(maskedValue(true), '•••• set');
      expect(maskedValue(false), 'not set');
      expect(scopeText(''), 'global');
      expect(scopeText('p1'), 'project');
    });

    test(
      'create leaves an empty value out; update sends only what changes',
      () {
        expect(
          createSecretBody(
            name: 'A',
            description: ' d ',
            expose: false,
            value: '',
          ),
          {'name': 'A', 'description': 'd', 'expose': false},
        );
        expect(
          createSecretBody(
            name: 'A',
            description: '',
            expose: true,
            value: 'v',
          ),
          {'name': 'A', 'description': '', 'expose': true, 'value': 'v'},
        );
        expect(
          updateSecretBody(),
          isEmpty,
          reason: 'nothing changed: nothing sent',
        );
        expect(updateSecretBody(value: 'new'), {'value': 'new'});
        expect(updateSecretBody(expose: false), {'expose': false});
      },
    );

    test('the model never reads a value back', () {
      final s = VaultSecret.fromJson({
        'id': 's',
        'project_id': null,
        'name': 'A',
        'expose': false,
        'has_value': true,
        'value': _value,
      });
      expect(s.projectId, '');
      expect(s.hasValue, isTrue);
      expect(s.expose, isFalse);
      expect(s.toString(), isNot(contains(_value)));
    });
  });

  test('secrets.changed refreshes every scope (the family base invalidates all instances)', () async {
    final api = FakeVault();
    final c = ProviderContainer(
      overrides: [apiProvider.overrideWithValue(api)],
    );
    addTearDown(c.dispose);
    c.listen(secretsProvider(''), (_, _) {});
    c.listen(secretsProvider('p1'), (_, _) {});
    await c.read(secretsProvider('').future);
    await c.read(secretsProvider('p1').future);
    expect(api.listScopes, [null, 'p1']);
    c.invalidate(secretsProvider);
    await c.read(secretsProvider('').future);
    await c.read(secretsProvider('p1').future);
    expect(api.listScopes, [null, 'p1', null, 'p1']);
  });

  group('Settings → Secrets (global)', () {
    testWidgets(
      'add: validates the name, then saves without showing the value after',
      (t) async {
        final api = FakeVault();
        await _pump(t, const SecretsSection(), api: api);
        expect(find.text('No global secrets yet.'), findsOneWidget);

        await t.tap(find.byKey(const ValueKey('secret-add')));
        await t.pumpAndSettle();
        final value = t.widget<TextField>(
          find.byKey(const ValueKey('secret-value')),
        );
        expect(
          value.obscureText,
          isTrue,
          reason: 'the value field is obscured',
        );

        await t.enterText(
          find.byKey(const ValueKey('secret-name')),
          'github_token',
        );
        await t.tap(find.byKey(const ValueKey('secret-save')));
        await t.pumpAndSettle();
        expect(
          find.textContaining('capitals'),
          findsOneWidget,
          reason: 'client-side name check',
        );
        expect(
          api.creates,
          isEmpty,
          reason: 'a bad name never reaches the node',
        );

        await t.enterText(
          find.byKey(const ValueKey('secret-name')),
          'GITHUB_TOKEN',
        );
        await t.enterText(
          find.byKey(const ValueKey('secret-description')),
          'push access',
        );
        await t.enterText(find.byKey(const ValueKey('secret-value')), _value);
        await t.tap(find.byKey(const ValueKey('secret-save')));
        await t.pumpAndSettle();

        expect(api.creates.single, {
          'name': 'GITHUB_TOKEN',
          'description': 'push access',
          'expose': true,
          'value': _value,
        });
        expect(
          api.createScopes.single,
          isNull,
          reason: 'global add sends no project',
        );
        expect(
          find.byKey(const ValueKey('secret-dialog')),
          findsNothing,
          reason: 'the dialog closes on success',
        );
        expect(
          find.byKey(const ValueKey('secret-GITHUB_TOKEN')),
          findsOneWidget,
        );
        expect(find.text('•••• set'), findsOneWidget);
        expect(
          _visibleText(t),
          everyElement(isNot(contains(_value))),
          reason: 'the value is never shown after save',
        );
      },
    );

    testWidgets(
      'a 409 name clash and a 400 reserved name show the node sentence as a toast and keep the form',
      (t) async {
        final api = FakeVault();
        await _pump(t, const SecretsSection(), api: api);

        await t.tap(find.byKey(const ValueKey('secret-add')));
        await t.pumpAndSettle();
        await t.enterText(
          find.byKey(const ValueKey('secret-name')),
          'GITHUB_TOKEN',
        );
        api.createError = ApiException(
          'a global secret named GITHUB_TOKEN already exists',
          status: 409,
        );
        await t.tap(find.byKey(const ValueKey('secret-save')));
        await t.pumpAndSettle();
        expect(
          find.text('a global secret named GITHUB_TOKEN already exists'),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('secret-dialog')),
          findsOneWidget,
          reason: 'the form stays open for a fix',
        );

        api.createError = ApiException(
          'PATH is reserved and cannot be set',
          status: 400,
        );
        await t.enterText(find.byKey(const ValueKey('secret-name')), 'PATH');
        await t.tap(find.byKey(const ValueKey('secret-save')));
        await t.pumpAndSettle();
        expect(find.text('PATH is reserved and cannot be set'), findsOneWidget);
        expect(api.creates.length, 2);
      },
    );

    testWidgets(
      'replace value sends only the value, and the value is gone after',
      (t) async {
        final api = FakeVault();
        api.rows.add(
          const VaultSecret(
            id: 'v1',
            name: 'GITHUB_TOKEN',
            description: 'push',
            hasValue: true,
          ),
        );
        await _pump(t, const SecretsSection(), api: api);
        expect(find.text('•••• set'), findsOneWidget);

        await t.tap(find.byKey(const ValueKey('secret-replace-GITHUB_TOKEN')));
        await t.pumpAndSettle();
        await t.enterText(find.byKey(const ValueKey('secret-value')), _value);
        await t.tap(find.byKey(const ValueKey('secret-save')));
        await t.pumpAndSettle();

        expect(api.updates.single.$1, 'v1');
        expect(api.updates.single.$2, {
          'value': _value,
        }, reason: 'an unchanged description and expose are not sent');
        expect(_visibleText(t), everyElement(isNot(contains(_value))));
        expect(find.text('•••• set'), findsOneWidget);
      },
    );

    testWidgets('the expose switch saves at once', (t) async {
      final api = FakeVault();
      api.rows.add(
        const VaultSecret(id: 'v1', name: 'API_KEY', hasValue: true),
      );
      await _pump(t, const SecretsSection(), api: api);
      expect(find.text('exposed to cats'), findsOneWidget);

      await t.tap(find.byKey(const ValueKey('secret-expose-API_KEY')));
      await t.pumpAndSettle();
      expect(api.updates.single.$1, 'v1');
      expect(api.updates.single.$2, {'expose': false});
      expect(find.text('not exposed'), findsOneWidget);
    });

    testWidgets('delete asks first, then removes the row', (t) async {
      final api = FakeVault();
      api.rows.add(
        const VaultSecret(id: 'v1', name: 'API_KEY', hasValue: true),
      );
      await _pump(t, const SecretsSection(), api: api);

      await t.tap(find.byIcon(Icons.delete_outline));
      await t.pumpAndSettle();
      expect(find.text('Delete API_KEY?'), findsOneWidget);
      expect(
        api.deletes,
        isEmpty,
        reason: 'nothing is deleted before the confirm',
      );
      await t.tap(find.byKey(const ValueKey('secret-delete-confirm-API_KEY')));
      await t.pumpAndSettle();
      expect(api.deletes, ['v1']);
      expect(find.byKey(const ValueKey('secret-API_KEY')), findsNothing);
      expect(find.text('No global secrets yet.'), findsOneWidget);
    });
  });

  testWidgets('a project section lists and adds its own secrets only', (
    t,
  ) async {
    final api = FakeVault();
    api.rows.add(
      const VaultSecret(id: 'g1', name: 'GLOBAL_ONE', hasValue: true),
    );
    await _pump(t, const SecretsSection(projectId: 'p1'), api: api);
    expect(api.listScopes.last, 'p1');
    expect(find.text('No secrets for this project yet.'), findsOneWidget);
    expect(
      find.byKey(const ValueKey('secret-GLOBAL_ONE')),
      findsNothing,
      reason: 'a global secret is not the project list',
    );

    await t.tap(find.byKey(const ValueKey('secret-add')));
    await t.pumpAndSettle();
    await t.enterText(find.byKey(const ValueKey('secret-name')), 'DEPLOY_KEY');
    await t.tap(find.byKey(const ValueKey('secret-save')));
    await t.pumpAndSettle();
    expect(api.createScopes.single, 'p1');
    expect(find.byKey(const ValueKey('secret-DEPLOY_KEY')), findsOneWidget);
    expect(find.text('project'), findsOneWidget);
  });
}
