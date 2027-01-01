import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/balance_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/left/balance_chip.dart';
import 'package:meowstro/ui/settings/balance_section.dart';

const personal = Account(id: 'a1', provider: 'claude', protocol: 'agent', label: 'Personal', nodes: [AccountNode('n1', 'Mac', 'ready')]);
const work = Account(id: 'a2', provider: 'claude', protocol: 'agent', label: 'Work', nodes: [AccountNode('n1', 'Mac', 'ready')]);
const copilot = Account(id: 'a3', provider: 'copilot', protocol: 'agent', label: 'Copilot', nodes: [AccountNode('n1', 'Mac', 'ready')]);
const accounts = [personal, work, copilot];
const infos = [ProviderInfo(id: 'claude', name: 'Claude'), ProviderInfo(id: 'copilot', name: 'GitHub Copilot')];

const sameProvider = BalanceSuggestion(
  agentId: 'k1',
  agentName: 'Kit',
  fromAccountId: 'a1',
  toAccountId: 'a2',
  toProvider: 'claude',
  toModel: 'opus',
  reason: '5h window at 97% used; Work is at 12% on 5h (resets in 2h)',
  fromPercent: 97,
  toPercent: 12,
  resetsAt: 0,
);
const crossProvider = BalanceSuggestion(
  agentId: 'k2',
  agentName: 'Mochi',
  fromAccountId: 'a1',
  toAccountId: 'a3',
  toProvider: 'copilot',
  toModel: 'claude-haiku-4.5',
  reason: 'week at 92% used; Copilot is at 4% on week. Model haiku → claude-haiku-4.5.',
  fromPercent: 92,
  toPercent: 4,
);

Agent cat({required String id, required String name, String status = 'idle', String model = 'haiku', String accountId = 'a1'}) =>
    Agent(id: id, name: name, nodeId: 'n1', accountId: accountId, accountLabel: 'Personal', status: status, settings: {'model': model});

class FakeBalanceApi extends ApiClient {
  FakeBalanceApi({required this.explain, List<Agent>? agents, this.settings = const BalanceSettings()})
      : agentList = agents ?? const [],
        super('http://127.0.0.1:1', 'x');
  BalanceExplain explain;
  List<Agent> agentList;
  BalanceSettings settings;
  final patches = <Json>[];
  final patchErrors = <Object?>[]; // consumed in order; null = success
  final puts = <BalanceSettings>[];
  final putErrors = <Object>[]; // consumed in order when a PUT is made

  @override
  Future<BalanceExplain> usageSuggestionsExplain() async => explain;

  @override
  Future<List<Agent>> agents({String? kind, String? projectId}) async => agentList;

  @override
  Future<void> patchAgent(String id, Json body) async {
    patches.add({'id': id, ...body});
    if (patchErrors.isNotEmpty) {
      final e = patchErrors.removeAt(0);
      if (e != null) throw e;
    }
  }

  @override
  Future<BalanceSettings> balanceSettings() async => settings;

  @override
  Future<BalanceSettings> setBalanceSettings(BalanceSettings s) async {
    puts.add(s);
    if (putErrors.isNotEmpty) throw putErrors.removeAt(0);
    settings = s;
    return s;
  }
}

Future<void> pumpChip(WidgetTester t, FakeBalanceApi api) async {
  t.view.physicalSize = const Size(900, 700);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      accountsProvider.overrideWith((_) => accounts),
      providerInfosProvider.overrideWith((_) => infos),
      agentsProvider.overrideWith((_) => api.agents()),
      balanceExplainProvider.overrideWith((_) => api.usageSuggestionsExplain()),
    ],
    child: const MaterialApp(home: Scaffold(body: Center(child: SizedBox(width: 460, child: BalanceChip())))),
  ));
  await t.pumpAndSettle();
}

Future<void> openList(WidgetTester t) async {
  await t.tap(find.byKey(const ValueKey('balance-chip')));
  await t.pumpAndSettle();
}

void main() {
  group('pure logic', () {
    test('thresholds: the defaults are valid; each rule of docs/api.md has its own message', () {
      expect(balanceError(const BalanceSettings()), isNull);
      expect(balanceError(const BalanceSettings(exhaustedPct: 101)), isNotNull);
      expect(balanceError(const BalanceSettings(exhaustedPct: 0)), isNotNull);
      expect(balanceError(const BalanceSettings(nearPct: 0)), isNotNull);
      expect(balanceError(const BalanceSettings(nearPct: 96)), isNotNull); // near above exhausted
      expect(balanceError(const BalanceSettings(nearPct: 95, exhaustedPct: 95)), isNull); // equal is allowed
      expect(balanceError(const BalanceSettings(horizonHours: 0)), isNotNull);
      expect(balanceError(const BalanceSettings(horizonHours: 169)), isNotNull);
      expect(balanceError(const BalanceSettings(horizonHours: 168)), isNull);
      expect(balanceError(const BalanceSettings(minHeadroomPct: -1)), isNotNull);
      expect(balanceError(const BalanceSettings(minHeadroomPct: 100)), isNotNull);
      expect(balanceError(const BalanceSettings(minHeadroomPct: 0)), isNull);
    });

    test('the headline counts moves and reads naturally', () {
      expect(suggestedMovesLabel(0), 'No suggested moves');
      expect(suggestedMovesLabel(1), '1 suggested move');
      expect(suggestedMovesLabel(3), '3 suggested moves');
    });

    test('only idle or done, non-replica cats can move', () {
      expect(canMoveCat(cat(id: 'k', name: 'Kit')), isTrue);
      expect(canMoveCat(cat(id: 'k', name: 'Kit', status: 'working')), isFalse);
      expect(canMoveCat(cat(id: 'k', name: 'Kit', status: 'done')), isTrue);
      expect(canMoveCat(null), isFalse);
    });

    test('the model line: only when the target runs another id', () {
      expect(modelChange('haiku', 'claude-haiku-4.5'), 'Model haiku → claude-haiku-4.5.');
      expect(modelChange('haiku', 'haiku'), isNull);
      expect(modelChange('', 'opus'), 'Model becomes opus.');
      expect(modelChange('haiku', ''), isNull);
    });

    test('the confirm note: a cross-provider move names the provider and the model change', () {
      final note = moveNote(s: crossProvider, cur: 'haiku', fromProvider: 'claude', providerName: (id) => infos.where((p) => p.id == id).firstOrNull?.name ?? id);
      expect(note, contains('Moves to GitHub Copilot.'));
      expect(note, contains('Effort and context size are dropped'));
      expect(note, contains('Model haiku → claude-haiku-4.5.'));
    });

    test('the confirm note: a same-provider move with the same model adds nothing', () {
      final note = moveNote(s: sameProvider, cur: 'opus', fromProvider: 'claude', providerName: (id) => id);
      expect(note, isEmpty);
    });
  });

  group('models', () {
    test('the explain answer parses suggestions and skipped accounts', () {
      final e = BalanceExplain.fromJson({
        'suggestions': [
          {
            'agent_id': 'k1',
            'agent_name': 'Kit',
            'from_account_id': 'a1',
            'to_account_id': 'a2',
            'to_provider': 'claude',
            'to_model': 'opus',
            'reason': 'r',
            'from_percent': 97,
            'to_percent': 12.5,
            'resets_at': 1700000000000,
          },
        ],
        'skipped': [
          {'account_id': 'a3', 'label': 'Copilot', 'reason': 'no usage data'},
        ],
      });
      expect(e.suggestions.single.toModel, 'opus');
      expect(e.suggestions.single.toPercent, 12.5);
      expect(e.suggestions.single.resetsAt, 1700000000000);
      expect(e.skipped.single.reason, 'no usage data');
    });

    test('a suggestion without to_model or resets_at keeps them empty', () {
      final s = BalanceSuggestion.fromJson({'agent_id': 'k', 'from_account_id': 'a', 'to_account_id': 'b', 'to_provider': 'claude', 'reason': 'r', 'from_percent': 1, 'to_percent': 2});
      expect(s.toModel, '');
      expect(s.resetsAt, isNull);
    });

    test('settings round-trip to the snake_case keys of docs/api.md', () {
      final s = BalanceSettings.fromJson({'exhausted_pct': 95, 'near_pct': 90, 'horizon_hours': 6, 'min_headroom_pct': 50, 'spawn_min_free_pct': 25});
      expect(s.toJson(), {'exhausted_pct': 95, 'near_pct': 90, 'horizon_hours': 6, 'min_headroom_pct': 50, 'spawn_min_free_pct': 25, 'auto_switch': true});
      expect(BalanceSettings.fromJson({'auto_switch': false}).autoSwitch, isFalse);
    });
  });

  group('the list', () {
    testWidgets('the chip says how many moves there are; the list shows each one with its details', (t) async {
      final api = FakeBalanceApi(
        explain: const BalanceExplain(suggestions: [sameProvider, crossProvider]),
        agents: [cat(id: 'k1', name: 'Kit', model: 'opus'), cat(id: 'k2', name: 'Mochi', model: 'haiku')],
      );
      await pumpChip(t, api);
      expect(find.text('2 suggested moves'), findsOneWidget);
      await openList(t);
      expect(find.text('Balancing suggestions'), findsOneWidget);
      expect(find.text('Kit'), findsOneWidget);
      expect(find.text('Mochi'), findsOneWidget);
      expect(find.text('Personal → Work'), findsOneWidget);
      expect(find.text('Personal → Copilot'), findsOneWidget);
      expect(find.text(sameProvider.reason), findsOneWidget);
      expect(find.textContaining('from 97% → to 12%'), findsOneWidget);
      expect(find.textContaining('from 92% → to 4%'), findsOneWidget);
      // the model line only where it changes: Kit already runs opus (the same id), Mochi moves haiku → claude-haiku-4.5
      expect(find.byKey(const ValueKey('balance-model-k1')), findsNothing);
      expect(find.text('Model haiku → claude-haiku-4.5.'), findsOneWidget);
    });

    testWidgets('no suggestions: the empty state says so and names the accounts left out', (t) async {
      final api = FakeBalanceApi(
        explain: const BalanceExplain(skipped: [BalanceSkipped(accountId: 'a3', label: 'Copilot', reason: 'no usage data')]),
      );
      await pumpChip(t, api);
      expect(find.text('No suggested moves'), findsOneWidget);
      await openList(t);
      expect(find.byKey(const ValueKey('balance-empty')), findsOneWidget);
      expect(find.text('Left out'), findsOneWidget);
      expect(find.text('Copilot: no usage data'), findsOneWidget);
      expect(find.byKey(const ValueKey('balance-move-k1-a2')), findsNothing);
    });

    testWidgets('a cat that started working cannot be moved: its Move button is disabled', (t) async {
      final api = FakeBalanceApi(
        explain: const BalanceExplain(suggestions: [sameProvider]),
        agents: [cat(id: 'k1', name: 'Kit', status: 'working')],
      );
      await pumpChip(t, api);
      await openList(t);
      final btn = t.widget<TextButton>(find.byKey(const ValueKey('balance-move-k1-a2')));
      expect(btn.onPressed, isNull);
    });
  });

  group('apply', () {
    testWidgets('Move asks through the switch dialog, preselected; Switch sends keep_model and closes the list', (t) async {
      final api = FakeBalanceApi(
        explain: const BalanceExplain(suggestions: [crossProvider]),
        agents: [cat(id: 'k2', name: 'Mochi', model: 'haiku')],
      );
      await pumpChip(t, api);
      await openList(t);
      await t.tap(find.byKey(const ValueKey('balance-move-k2-a3')));
      await t.pumpAndSettle();
      expect(find.text('Switch Mochi to Copilot?'), findsOneWidget);
      expect(find.textContaining('new provider session with a recap'), findsOneWidget);
      expect(find.textContaining('Moves to GitHub Copilot.'), findsOneWidget);
      expect(api.patches, isEmpty); // nothing moves before the confirm
      await t.tap(find.text('Switch'));
      await t.pumpAndSettle();
      expect(api.patches.single, {'id': 'k2', 'account_id': 'a3', 'keep_model': true});
      expect(find.text('Balancing suggestions'), findsNothing); // the list closes after the move
    });

    testWidgets('Cancel in the confirm dialog keeps the list and sends nothing', (t) async {
      final api = FakeBalanceApi(
        explain: const BalanceExplain(suggestions: [sameProvider]),
        agents: [cat(id: 'k1', name: 'Kit', model: 'opus')],
      );
      await pumpChip(t, api);
      await openList(t);
      await t.tap(find.byKey(const ValueKey('balance-move-k1-a2')));
      await t.pumpAndSettle();
      await t.tap(find.text('Cancel'));
      await t.pumpAndSettle();
      expect(api.patches, isEmpty);
      expect(find.text('Balancing suggestions'), findsOneWidget);
    });

    testWidgets('a refusal (400 does not serve model) shows as a toast and nothing moves', (t) async {
      final api = FakeBalanceApi(
        explain: const BalanceExplain(suggestions: [crossProvider]),
        agents: [cat(id: 'k2', name: 'Mochi', model: 'haiku')],
      );
      api.patchErrors.add(ApiException('account "Copilot" does not serve model "haiku"', status: 400));
      await pumpChip(t, api);
      await openList(t);
      await t.tap(find.byKey(const ValueKey('balance-move-k2-a3')));
      await t.pumpAndSettle();
      await t.tap(find.text('Switch'));
      await t.pumpAndSettle();
      expect(api.patches.single['keep_model'], isTrue);
      expect(find.text('account "Copilot" does not serve model "haiku"'), findsOneWidget);
      expect(find.text('Balancing suggestions'), findsOneWidget); // still listed: nothing changed
    });
  });

  group('settings', () {
    Future<FakeBalanceApi> pumpSettings(WidgetTester t, {BalanceSettings saved = const BalanceSettings()}) async {
      t.view.physicalSize = const Size(900, 700);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      final api = FakeBalanceApi(explain: const BalanceExplain(), settings: saved);
      await t.pumpWidget(ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(api),
          balanceSettingsProvider.overrideWith((_) => api.balanceSettings()),
          balanceExplainProvider.overrideWith((_) => api.usageSuggestionsExplain()),
        ],
        child: const MaterialApp(home: Scaffold(body: SingleChildScrollView(child: BalanceSection()))),
      ));
      await t.pumpAndSettle();
      return api;
    }

    testWidgets('the saved thresholds fill the form; an invalid value is refused here, without a call', (t) async {
      final api = await pumpSettings(t);
      expect(t.widget<TextField>(find.byKey(const ValueKey('balance-exhausted'))).controller!.text, '95');
      expect(t.widget<TextField>(find.byKey(const ValueKey('balance-headroom'))).controller!.text, '50');
      await t.enterText(find.byKey(const ValueKey('balance-exhausted')), '50');
      await t.tap(find.byKey(const ValueKey('balance-save')));
      await t.pumpAndSettle();
      expect(find.text('Near must be from 1 up to the exhausted value.'), findsOneWidget);
      expect(api.puts, isEmpty);
    });

    testWidgets('a valid change is saved and confirmed', (t) async {
      final api = await pumpSettings(t);
      await t.enterText(find.byKey(const ValueKey('balance-horizon')), '12');
      await t.tap(find.byKey(const ValueKey('balance-save')));
      await t.pumpAndSettle();
      expect(api.puts.single.horizonHours, 12);
      expect(api.puts.single.toJson(), {'exhausted_pct': 95, 'near_pct': 90, 'horizon_hours': 12, 'min_headroom_pct': 50, 'spawn_min_free_pct': 25, 'auto_switch': true});
      expect(find.byKey(const ValueKey('balance-saved')), findsOneWidget);
    });

    testWidgets('the account-limit switch is on by default and its opt-out is saved with the form', (t) async {
      final api = await pumpSettings(t);
      expect(t.widget<SwitchListTile>(find.byKey(const ValueKey('balance-auto-switch'))).value, isTrue);
      await t.tap(find.byKey(const ValueKey('balance-auto-switch')));
      await t.pumpAndSettle();
      expect(find.textContaining('stops as failed'), findsOneWidget);
      await t.tap(find.byKey(const ValueKey('balance-save')));
      await t.pumpAndSettle();
      expect(api.puts.single.autoSwitch, isFalse);
    });

    testWidgets('a node 400 is shown as the error sentence', (t) async {
      final api = await pumpSettings(t);
      api.putErrors.add(ApiException('min_headroom_pct must be below 100', status: 400));
      await t.enterText(find.byKey(const ValueKey('balance-headroom')), '60');
      await t.tap(find.byKey(const ValueKey('balance-save')));
      await t.pumpAndSettle();
      expect(api.puts, hasLength(1));
      expect(find.byKey(const ValueKey('balance-error')), findsOneWidget);
      expect(find.text('min_headroom_pct must be below 100'), findsOneWidget);
      expect(find.byKey(const ValueKey('balance-saved')), findsNothing);
    });
  });
}
