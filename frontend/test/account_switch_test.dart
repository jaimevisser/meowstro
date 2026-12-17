import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/account_switch.dart';

const personal = Account(id: 'a1', provider: 'claude', protocol: 'agent', label: 'Personal', nodes: [AccountNode('n1', 'Mac', 'ready')]);
const work = Account(id: 'a2', provider: 'claude', protocol: 'agent', label: 'Work', nodes: [AccountNode('n1', 'Mac', 'ready')]);
const localAcc = Account(id: 'a3', provider: 'ollama', protocol: 'local-llm', label: 'Local', nodes: [AccountNode('n1', 'Mac', 'ready')]);
const elsewhere = Account(id: 'a4', provider: 'copilot', protocol: 'agent', label: 'Other node', nodes: [AccountNode('n2', 'Lab', 'ready')]);
const accounts = [personal, work, localAcc, elsewhere];

Agent kit({String status = 'idle', String accountId = 'a1', String label = 'Personal'}) => Agent(id: 'k', name: 'Kit', nodeId: 'n1', accountId: accountId, accountLabel: label, status: status);

class FakeAgentsApi extends ApiClient {
  FakeAgentsApi(this.current) : super('http://127.0.0.1:1', 'x');
  Agent current;
  final patches = <Json>[];
  final patchErrors = <Object?>[]; // consumed in order; null = success
  int cancels = 0;
  bool cancelStops = true;

  @override
  Future<List<Agent>> agents({String? kind, String? projectId}) async => [current];

  @override
  Future<void> cancel(String id) async {
    cancels++;
    if (cancelStops) current = _with(current, status: 'idle');
  }

  @override
  Future<void> patchAgent(String id, Json body) async {
    patches.add({'id': id, ...body});
    if (patchErrors.isNotEmpty) {
      final e = patchErrors.removeAt(0);
      if (e != null) throw e;
    }
    if (body['account_id'] != null) {
      final acc = accounts.firstWhere((x) => x.id == body['account_id']);
      current = _with(current, accountId: acc.id, label: acc.label);
    }
  }

  Agent _with(Agent a, {String? status, String? accountId, String? label}) =>
      Agent(id: a.id, name: a.name, nodeId: a.nodeId, accountId: accountId ?? a.accountId, accountLabel: label ?? a.accountLabel, status: status ?? a.status);
}

Future<FakeAgentsApi> pump(WidgetTester t, {Agent? start}) async {
  t.view.physicalSize = const Size(900, 700);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final api = FakeAgentsApi(start ?? kit());
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      accountsProvider.overrideWith((_) => accounts),
      providerInfosProvider.overrideWith((_) => const [ProviderInfo(id: 'claude', name: 'Claude'), ProviderInfo(id: 'copilot', name: 'GitHub Copilot')]),
      agentsProvider.overrideWith((_) => api.agents()),
    ],
    child: MaterialApp(
      home: Scaffold(
        body: Center(
          child: Consumer(builder: (context, ref, _) {
            final a = ref.watch(agentsProvider).value?.firstOrNull;
            return a == null ? const SizedBox() : AccountSwitcher(a);
          }),
        ),
      ),
    ),
  ));
  await t.pumpAndSettle();
  return api;
}

Future<void> openMenu(WidgetTester t) async {
  await t.tap(find.byKey(const ValueKey('account-switch')));
  await t.pumpAndSettle();
}

/// Lets the stop-and-retry polling run (fake time, a few half-second steps).
Future<void> runFor(WidgetTester t, int steps) async {
  for (var i = 0; i < steps; i++) {
    await t.pump(const Duration(milliseconds: 500));
  }
  await t.pumpAndSettle();
}

void main() {
  testWidgets('the menu lists the usable accounts with provider names; the current one is marked', (t) async {
    await pump(t);
    await openMenu(t);
    expect(find.byKey(const ValueKey('account-option-a1')), findsOneWidget);
    expect(find.byKey(const ValueKey('account-option-a2')), findsOneWidget);
    expect(find.text('Work'), findsOneWidget);
    expect(find.text('GitHub Copilot'), findsNothing); // a4 is on another node
    expect(find.byKey(const ValueKey('account-option-a3')), findsNothing); // the local model has its own flow
    expect(find.text('Claude'), findsNWidgets(2));
    expect(find.byIcon(Icons.check), findsOneWidget);
    expect(find.descendant(of: find.byKey(const ValueKey('account-option-a1')), matching: find.byIcon(Icons.check)), findsOneWidget);
  });

  testWidgets('choosing another account asks first; Switch patches account_id and the chip updates', (t) async {
    final api = await pump(t);
    await openMenu(t);
    await t.tap(find.byKey(const ValueKey('account-option-a2')));
    await t.pumpAndSettle();
    expect(find.text('Switch Kit to Work?'), findsOneWidget);
    expect(find.textContaining('new provider session with a recap'), findsOneWidget);
    expect(api.patches, isEmpty);
    await t.tap(find.text('Switch'));
    await t.pumpAndSettle();
    expect(api.patches.single, {'id': 'k', 'account_id': 'a2'});
    expect(find.text('Switched to Work'), findsOneWidget);
    expect(find.text('Work'), findsOneWidget); // the chip now shows the new account
    expect(find.text('Personal'), findsNothing);
  });

  testWidgets('Cancel in the confirm dialog changes nothing', (t) async {
    final api = await pump(t);
    await openMenu(t);
    await t.tap(find.byKey(const ValueKey('account-option-a2')));
    await t.pumpAndSettle();
    await t.tap(find.text('Cancel'));
    await t.pumpAndSettle();
    expect(api.patches, isEmpty);
    expect(find.text('Personal'), findsOneWidget);
  });

  testWidgets('the current account is not switched to', (t) async {
    final api = await pump(t);
    await openMenu(t);
    await t.tap(find.byKey(const ValueKey('account-option-a1')));
    await t.pumpAndSettle();
    expect(find.text('Switch Kit to Personal?'), findsNothing);
    expect(api.patches, isEmpty);
  });

  testWidgets('an error (400) is shown as a toast and the chip stays', (t) async {
    final api = await pump(t);
    api.patchErrors.add(ApiException('account not allowed on this node', status: 400));
    await openMenu(t);
    await t.tap(find.byKey(const ValueKey('account-option-a2')));
    await t.pumpAndSettle();
    await t.tap(find.text('Switch'));
    await t.pumpAndSettle();
    expect(find.text('account not allowed on this node'), findsOneWidget);
    expect(find.text('Personal'), findsOneWidget);
    expect(api.patches, hasLength(1));
  });

  testWidgets('409 while working: Stop and switch cancels, waits for the stop, then retries once', (t) async {
    final api = await pump(t, start: kit(status: 'working'));
    api.patchErrors.addAll([ApiException('stop the cat first', status: 409), null]);
    await openMenu(t);
    await t.tap(find.byKey(const ValueKey('account-option-a2')));
    await t.pumpAndSettle();
    await t.tap(find.text('Switch'));
    await t.pumpAndSettle();
    expect(find.text('Stop Kit first?'), findsOneWidget);
    await t.tap(find.text('Stop and switch'));
    await t.pump();
    await runFor(t, 4);
    expect(api.cancels, 1);
    expect(api.patches, hasLength(2));
    expect(find.text('Switched to Work'), findsOneWidget);
    expect(find.text('Work'), findsOneWidget);
  });

  testWidgets('409 and the cat keeps working for 8 s: a clear message, no retry', (t) async {
    final api = await pump(t, start: kit(status: 'working'));
    api.cancelStops = false;
    api.patchErrors.add(ApiException('stop the cat first', status: 409));
    await openMenu(t);
    await t.tap(find.byKey(const ValueKey('account-option-a2')));
    await t.pumpAndSettle();
    await t.tap(find.text('Switch'));
    await t.pumpAndSettle();
    await t.tap(find.text('Stop and switch'));
    await t.pump();
    await runFor(t, 20); // 10 s of half-second polls
    expect(api.cancels, 1);
    expect(api.patches, hasLength(1));
    expect(find.textContaining('still working'), findsOneWidget);
    expect(find.text('Personal'), findsOneWidget);
  });

  test('usable accounts: no local model, and only accounts on the cat\'s node (or the current one)', () {
    final a = kit();
    expect([for (final x in usableAccounts(accounts, a)) x.id], ['a1', 'a2']);
    expect([for (final x in usableAccounts(accounts, kit(accountId: 'a4'))) x.id], ['a1', 'a2', 'a4']);
    expect([for (final x in usableAccounts(accounts, const Agent(id: 'k', name: 'K'))) x.id], ['a1', 'a2', 'a4']); // no node known: no node filter
  });
}
