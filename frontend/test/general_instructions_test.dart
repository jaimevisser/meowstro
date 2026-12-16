import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/settings/settings_screen.dart';

class _Tab extends SettingsTabNotifier {
  _Tab(this.v);
  final int v;
  @override
  int build() => v;
}

class _Api extends ApiClient {
  _Api() : super('http://127.0.0.1:1', 'x');
  String stored = 'Be brief.';
  final saves = <String>[];
  @override
  Future<Map<String, dynamic>> pairing() async => {'enabled': false, 'key': ''};
  @override
  Future<String> generalContext() async => stored;
  @override
  Future<String> setGeneralContext(String text) async {
    saves.add(text);
    stored = text;
    return text;
  }
}

Future<void> _pump(WidgetTester t, _Api api) async {
  t.view.physicalSize = const Size(1400, 1000);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(
    ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        settingsTabProvider.overrideWith(() => _Tab(2)),
        nodesProvider.overrideWith((_) => const <MNode>[]),
        accountsProvider.overrideWith((_) => const <Account>[]),
        providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
        toysProvider.overrideWith((_) => const ToyCatalog([], {})),
        usageProvider.overrideWith((_) => const <Usage>[]),
      ],
      child: const MaterialApp(home: Scaffold(body: SettingsScreen())),
    ),
  );
  await t.pumpAndSettle();
}

void main() {
  testWidgets('General instructions: saves the edited text and reports it', (
    t,
  ) async {
    final api = _Api();
    await _pump(t, api);

    expect(find.text('General instructions'), findsOneWidget);
    expect(
      t
          .widget<TextField>(
            find.byKey(const ValueKey('general-instructions-field')),
          )
          .controller!
          .text,
      'Be brief.',
    );
    expect(
      t
          .widget<FilledButton>(
            find.byKey(const ValueKey('general-instructions-save')),
          )
          .onPressed,
      isNull,
    );

    await t.enterText(
      find.byKey(const ValueKey('general-instructions-field')),
      'Write tests first.',
    );
    await t.pumpAndSettle();
    expect(find.text('18 / 32768 bytes'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('general-instructions-save')));
    await t.pumpAndSettle();

    expect(api.saves, ['Write tests first.']);
    expect(find.text('Saved'), findsOneWidget);
    expect(
      t
          .widget<FilledButton>(
            find.byKey(const ValueKey('general-instructions-save')),
          )
          .onPressed,
      isNull,
    );
  });

  testWidgets('General instructions: text over 32 KB cannot be saved', (
    t,
  ) async {
    final api = _Api();
    await _pump(t, api);

    await t.enterText(
      find.byKey(const ValueKey('general-instructions-field')),
      'x' * (32 * 1024 + 1),
    );
    await t.pumpAndSettle();
    expect(find.textContaining('too long'), findsOneWidget);
    expect(
      t
          .widget<FilledButton>(
            find.byKey(const ValueKey('general-instructions-save')),
          )
          .onPressed,
      isNull,
    );
    expect(api.saves, isEmpty);
  });
}
