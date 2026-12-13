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
  @override
  Future<Map<String, dynamic>> pairing() async => {'enabled': true, 'key': 'abcdef0123456789abcdef0123456789abcdef0123456789'};
}

void main() {
  testWidgets('Settings → Cat Trees shows this node\'s pairing key card', (t) async {
    t.view.physicalSize = const Size(1400, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(_Api()),
        settingsTabProvider.overrideWith(() => _Tab(2)),
        nodesProvider.overrideWith((_) => const <MNode>[]),
        accountsProvider.overrideWith((_) => const <Account>[]),
        providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
        toysProvider.overrideWith((_) => const ToyCatalog([], {})),
        usageProvider.overrideWith((_) => const <Usage>[]),
      ],
      child: const MaterialApp(home: Scaffold(body: SettingsScreen())),
    ));
    await t.pumpAndSettle();
    expect(find.text('Pairing key of this node'), findsOneWidget);
  });
}
