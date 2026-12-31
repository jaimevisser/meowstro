import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/settings/keep_awake_switch.dart';

class _Api extends ApiClient {
  _Api() : super('http://x', 't');
  bool on = true;
  final puts = <bool>[];
  @override
  Future<KeepAwakeSettings> keepAwakeSettings() async => KeepAwakeSettings(keepAwake: on, keepingAwake: on);
  @override
  Future<KeepAwakeSettings> setKeepAwake(bool v) async {
    puts.add(v);
    on = v;
    return KeepAwakeSettings(keepAwake: on);
  }
}

void main() {
  testWidgets('shows the saved value and saves a toggle at once', (t) async {
    final api = _Api();
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(api)],
      child: const MaterialApp(home: Scaffold(body: KeepAwakeSwitch())),
    ));
    await t.pumpAndSettle();
    expect(t.widget<Switch>(find.byType(Switch)).value, isTrue);
    expect(find.textContaining('Holding the Mac awake now'), findsOneWidget);

    await t.tap(find.byKey(const ValueKey('keep-awake-switch')));
    await t.pumpAndSettle();
    expect(api.puts, [false]);
    expect(t.widget<Switch>(find.byType(Switch)).value, isFalse);
    expect(find.textContaining('Off: the Mac may go to sleep'), findsOneWidget);
  });
}
