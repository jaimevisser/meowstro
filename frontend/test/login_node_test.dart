// "Log in on: node": the login wizard runs on a paired headless peer through that peer's own client.
import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/login_node_logic.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/settings/account_card.dart';
import 'package:meowstro/ui/settings/login_wizard.dart';
import 'package:meowstro/ui/theme.dart';

const mac = MNode(id: 'N-mac', name: 'mac', isSelf: true, status: 'online');
const deneb = MNode(id: 'N-deneb', name: 'deneb', url: 'http://deneb:7777', status: 'online');
const relay = MNode(id: 'N-relay', name: 'relay');
const claude = ProviderInfo(
  id: 'claude',
  name: 'Claude',
  methods: [LoginMethod(id: 'login', name: 'Browser', isDefault: true)],
);
// the real catalog's order since login once slice 3: the setup-token is the default
const claudeToken = ProviderInfo(
  id: 'claude',
  name: 'Claude',
  installed: true,
  methods: [LoginMethod(id: 'token', name: 'Long-lived token', isDefault: true), LoginMethod(id: 'login', name: 'Sign in with browser')],
);

/// A node behind the real client type; records every login call. [credential] answers `GET /nodes/{id}/credential`.
class FakeNode extends ApiClient {
  FakeNode(this.name, {this.credential, this.accountList = const []}) : super('http://$name.invalid', 'local-token');
  final String name;
  final Object? credential; // NodeCredential or an ApiException to throw
  final List<Account> accountList;
  final calls = <String>[];
  Login next = const Login(
    id: 'L1',
    state: 'action',
    action: LoginAction(type: 'device_code', url: 'https://github.com/login/device', code: 'AB-12'),
  );

  @override
  Future<NodeCredential> nodeCredential(String id) async {
    calls.add('credential $id');
    final c = credential;
    if (c is NodeCredential) return c;
    throw c ?? ApiException('not found', status: 404);
  }

  @override
  Future<List<ProviderInfo>> providers() async => [claude];
  @override
  Future<List<Account>> accounts() async => accountList;
  @override
  Future<Login> startLogin(Map<String, dynamic> body) async {
    calls.add('start ${body['provider']} ${body['account_id'] ?? ''} ${body['method'] ?? ''}'.trim().replaceAll(RegExp(' +'), ' '));
    return next;
  }

  @override
  Future<Login> login(String id) async => next;
  @override
  Future<void> loginInput(String id, String text) async => calls.add('input $text');
  @override
  Future<void> cancelLogin(String id) async => calls.add('cancel $id');
}

Future<FakeNode> open(
  WidgetTester t,
  FakeNode local, {
  Widget dialog = const LoginWizardDialog(),
  List<Account> peerAccounts = const [],
  Widget? body,
  ProviderInfo catalog = claude,
}) async {
  t.view.physicalSize = const Size(900, 900);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final ev = StreamController<ApiEvent>.broadcast();
  addTearDown(ev.close);
  final peer = FakeNode('deneb', accountList: peerAccounts);
  final built = <String>[];
  await t.pumpWidget(
    ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(local),
        eventStreamProvider.overrideWithValue(ev.stream),
        nodesProvider.overrideWith((_) async => const [mac, deneb, relay]),
        accountsProvider.overrideWith((_) async => local.accountList),
        providersCatalogProvider.overrideWith((_) async => [catalog]),
        peerClientFactoryProvider.overrideWithValue((url, token) {
          built.add('$url $token');
          return peer;
        }),
      ],
      child: MaterialApp(
        home: Builder(
          builder: (c) => Scaffold(
            body:
                body ??
                TextButton(
                  onPressed: () => showDialog<void>(context: c, builder: (_) => dialog),
                  child: const Text('open'),
                ),
          ),
        ),
      ),
    ),
  );
  await t.pumpAndSettle();
  if (body == null) {
    await t.tap(find.text('open'));
    await t.pumpAndSettle();
  }
  addTearDown(() => expect(built.every((b) => b == 'http://deneb:7777 pair-key'), isTrue));
  return peer;
}

Future<void> pickNode(WidgetTester t, String label) async {
  await t.tap(find.byKey(const ValueKey('login-node')));
  await t.pumpAndSettle();
  await t.tap(find.text(label).last);
  await t.pumpAndSettle();
}

Future<void> close(WidgetTester t) async {
  await t.tap(find.text('Cancel').first);
  await t.pumpAndSettle();
}

void main() {
  test('login nodes: this node first, relay stubs left out', () {
    expect(loginNodes(const [deneb, relay, mac]).map((n) => n.id), ['N-mac', 'N-deneb']);
  });

  test('credential failures say why and fall back to this node', () {
    expect(credentialFallbackText('deneb', ApiException('x', status: 409)), contains('paired without a key'));
    expect(credentialFallbackText('deneb', ApiException('x', status: 404)), contains('not paired'));
    expect(credentialFallbackText('deneb', ApiException('x', status: 403)), contains('local token'));
    expect(credentialFallbackText('deneb', ApiException('HTTP 500', status: 500)), contains('HTTP 500'));
    expect(credentialFallbackText('deneb', ApiException('x', status: 409)), endsWith('Logging in on this node instead.'));
  });

  test('the pairing key never shows in a credential\'s text', () {
    final c = NodeCredential.fromJson({'url': 'http://deneb:7777', 'token': 'secret-key'});
    expect(c.token, 'secret-key');
    expect('$c', isNot(contains('secret-key')));
  });

  test('per-node status comes from each node\'s own account list', () {
    const a = Account(id: 'A', provider: 'claude', label: 'c', nodes: [AccountNode('N-mac', 'mac', 'ready')]);
    const onDeneb = Account(id: 'A', provider: 'claude', label: 'c', nodes: [AccountNode('N-deneb', 'deneb', 'logged_out')]);
    expect(accountStatusOn(null, 'A', 'N-deneb'), isNull);
    expect(accountStatusOn(const [], 'A', 'N-deneb'), 'none');
    expect(accountStatusOn(const [onDeneb], 'A', 'N-deneb'), 'logged_out');
    final merged = mergedAccountNodes(a, {
      'N-deneb': ('deneb', const [onDeneb]),
      'N-x': ('x', null),
      'N-y': ('y', const <Account>[]),
    });
    expect(merged.map((n) => '${n.nodeName}:${n.status}'), ['mac:ready', 'deneb:logged_out']);
    expect(loginTargetNode(merged, 'N-mac'), 'N-deneb');
    expect(loginTargetNode(const [AccountNode('N-deneb', 'deneb', 'logged_out'), AccountNode('N-mac', 'mac', 'logged_out')], 'N-mac'), 'N-mac');
    expect(loginTargetNode(const [AccountNode('N-mac', 'mac', 'ready')], 'N-mac'), isNull);
    expect(accountStatusText('none'), 'not logged in yet');
  });

  test('readiness: derived for older nodes, and only needs_sign_in asks for a login', () {
    expect(const AccountNode('N', 'n', 'logged_out').readiness, 'needs_sign_in');
    expect(const AccountNode('N', 'n', 'error').readiness, 'needs_sign_in');
    expect(const AccountNode('N', 'n', 'cli_missing').readiness, 'cli_missing');
    expect(AccountNode.fromJson({'node_id': 'N', 'node_name': 'n', 'status': 'token_pending', 'readiness': 'token_pending', 'hint': 'wait'}).hint, 'wait');
    expect(needsLogin(const AccountNode('N', 'n', 'cli_missing', readiness: 'cli_missing')), isFalse);
    expect(loginTargetNode(const [AccountNode('N-deneb', 'deneb', 'cli_missing'), AccountNode('N-mac', 'mac', 'token_pending')], 'N-mac'), isNull);
    expect(readinessTooltip(const AccountNode('N', 'deneb', 'ready')), 'Ready on deneb');
    expect(readinessTooltip(const AccountNode('N', 'deneb', 'cli_missing', hint: 'brew install x')), 'brew install x');
    // a peer's own row keeps its readiness and hint
    const here = Account(id: 'A', provider: 'claude', label: 'c', nodes: [AccountNode('N-deneb', 'deneb', 'ready')]);
    const onDeneb = Account(id: 'A', provider: 'claude', label: 'c', nodes: [AccountNode('N-deneb', 'deneb', 'cli_missing', readiness: 'cli_missing', hint: 'install it')]);
    final merged = mergedAccountNodes(here, {'N-deneb': ('deneb', const [onDeneb])});
    expect(merged.single.readiness, 'cli_missing');
    expect(merged.single.hint, 'install it');
  });

  testWidgets('a login on a peer goes through the peer\'s own client', (t) async {
    final local = FakeNode(
      'mac',
      credential: const NodeCredential(url: 'http://deneb:7777', token: 'pair-key'),
    );
    final peer = await open(t, local);
    expect(find.text('mac (this device)'), findsOneWidget);
    await pickNode(t, 'deneb');
    expect(local.calls, ['credential N-deneb']);
    await t.tap(find.text('Claude'));
    await t.pumpAndSettle();
    await t.tap(find.text('Continue'));
    await t.pumpAndSettle();
    expect(peer.calls, ['start claude']);
    expect(local.calls, ['credential N-deneb']); // nothing of the login on this node
    expect(find.text('AB-12'), findsOneWidget);
    // the paste-back field posts to the peer too
    peer.next = const Login(
      id: 'L1',
      state: 'action',
      action: LoginAction(type: 'paste_code', prompt: 'Paste the code'),
    );
    await t.pump(const Duration(seconds: 2));
    await t.pumpAndSettle();
    await t.enterText(find.byType(TextField), 'abc');
    await t.tap(find.text('Submit'));
    await t.pumpAndSettle();
    expect(peer.calls, ['start claude', 'input abc']);
    await close(t);
    expect(peer.calls.last, 'cancel L1');
  });

  testWidgets('no credential: the reason shows and the login stays local', (t) async {
    final local = FakeNode('mac', credential: ApiException('no credential', status: 409));
    final peer = await open(t, local);
    await pickNode(t, 'deneb');
    expect(find.byKey(const ValueKey('login-node-note')), findsOneWidget);
    expect(find.textContaining('paired without a key'), findsOneWidget);
    expect(find.text('mac (this device)'), findsOneWidget); // picker back on this node
    await t.tap(find.text('Claude'));
    await t.pumpAndSettle();
    await t.tap(find.text('Continue'));
    await t.pumpAndSettle();
    expect(local.calls, ['credential N-deneb', 'start claude']);
    expect(peer.calls, isEmpty);
    await close(t);
  });

  testWidgets('re-login on a preselected peer starts there and shows its status', (t) async {
    final local = FakeNode(
      'mac',
      credential: const NodeCredential(url: 'http://deneb:7777', token: 'pair-key'),
    );
    const onDeneb = Account(id: 'A', provider: 'claude', label: 'Claude · work', nodes: [AccountNode('N-deneb', 'deneb', 'logged_out')]);
    final peer = await open(
      t,
      local,
      dialog: const LoginWizardDialog(accountId: 'A', provider: 'claude', accountLabel: 'Claude · work', nodeId: 'N-deneb'),
      peerAccounts: const [onDeneb],
    );
    expect(peer.calls, ['start claude A']);
    expect(find.text('This account on deneb: logged out'), findsOneWidget);
    // switching back to this node cancels the peer's login and starts again here
    await pickNode(t, 'mac (this device)');
    expect(peer.calls, ['start claude A', 'cancel L1']);
    expect(local.calls.last, 'start claude A');
    await close(t);
  });

  testWidgets('the account card shows a peer\'s own status and logs in there', (t) async {
    final local = FakeNode(
      'mac',
      credential: const NodeCredential(url: 'http://deneb:7777', token: 'pair-key'),
    );
    const here = Account(id: 'A', provider: 'claude', protocol: 'claude-headless', label: 'Claude · work', nodes: [AccountNode('N-mac', 'mac', 'ready')]);
    const onDeneb = Account(id: 'A', provider: 'claude', label: 'Claude · work', nodes: [AccountNode('N-deneb', 'deneb', 'logged_out')]);
    final peer = await open(t, local, peerAccounts: const [onDeneb], body: const AccountCard(here));
    expect(find.text('mac: ready'), findsOneWidget);
    expect(find.text('deneb: needs sign-in'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('login-A')));
    await t.pumpAndSettle();
    expect(peer.calls, ['start claude A']);
    await close(t);
  });

  testWidgets('the account card shows one readiness chip per node, with the hint as tooltip', (t) async {
    final local = FakeNode('mac', credential: const NodeCredential(url: 'http://deneb:7777', token: 'pair-key'));
    // every node's row arrives by sync; deneb's own list has no row for it, so the synced one stays
    const acc = Account(id: 'A', provider: 'claude', protocol: 'claude-headless', label: 'Claude · token', credentialKind: 'token', nodes: [
      AccountNode('N-mac', 'mac', 'ready', readiness: 'ready'),
      AccountNode('N-deneb', 'deneb', 'cli_missing', readiness: 'cli_missing', hint: 'The claude CLI is not installed on deneb. Install with: npm i -g x'),
      AccountNode('N-relay', 'relay', 'token_pending', readiness: 'token_pending', hint: 'The token has not reached relay yet.'),
    ]);
    await open(t, local, body: const AccountCard(acc));
    expect(find.text('mac: ready'), findsOneWidget);
    expect(find.text('deneb: CLI missing'), findsOneWidget);
    expect(find.text('relay: token pending'), findsOneWidget);
    Color dot(String node) => t.widget<Icon>(find.descendant(of: find.byKey(ValueKey('readiness-A-$node')), matching: find.byIcon(Icons.circle))).color!;
    expect(dot('N-mac'), C.ok);
    expect(dot('N-deneb'), C.bad);
    expect(dot('N-relay'), C.dim);
    final tip = t.widget<Tooltip>(find.descendant(of: find.byKey(const ValueKey('readiness-A-N-deneb')), matching: find.byType(Tooltip)).first);
    expect(tip.message, contains('npm i -g x'));
    // a missing CLI or a pending token is not a login: no Log in button
    expect(find.byKey(const ValueKey('login-A')), findsNothing);
  });

  test('chip actions: sign in where needed, meter on a ready node of a Claude token account', () {
    const tok = Account(id: 'A', provider: 'claude', label: 'c', credentialKind: 'token', meterNodeId: 'N-mac');
    const login = Account(id: 'B', provider: 'grok', label: 'g', credentialKind: 'login');
    const ready = AccountNode('N-deneb', 'deneb', 'ready');
    const meterRow = AccountNode('N-mac', 'mac', 'ready');
    const out = AccountNode('N-deneb', 'deneb', 'logged_out');
    expect(chipAction(login, out), ChipAction.signIn);
    expect(chipAction(login, ready), isNull);
    expect(chipAction(tok, ready), ChipAction.meter);
    expect(chipAction(tok, meterRow), isNull); // already the meter
    expect(chipAction(tok, const AccountNode('N-deneb', 'deneb', 'cli_missing')), isNull);
    expect(chipAction(const Account(id: 'O', provider: 'ollama', label: 'o'), out), isNull);
    expect(chipActionText(ChipAction.signIn, 'deneb'), 'Sign in on deneb');
    expect(isMeterNode(tok, meterRow), isTrue);
    expect(isMeterNode(tok, ready), isFalse);
    expect(offersMeter('claude', 'token'), isTrue);
    expect(offersMeter('claude', 'login'), isFalse);
    expect(offersMeter('copilot', 'device'), isFalse);
    expect(Account.fromJson({'id': 'A', 'meter_node_id': 'N-mac'}).meterNodeId, 'N-mac');
  });

  testWidgets('a needs-sign-in chip signs in on that node through its own client', (t) async {
    final local = FakeNode('mac', credential: const NodeCredential(url: 'http://deneb:7777', token: 'pair-key'));
    const acc = Account(id: 'A', provider: 'grok', protocol: 'grok', label: 'Grok', credentialKind: 'login', nodes: [
      AccountNode('N-mac', 'mac', 'ready', readiness: 'ready'),
      AccountNode('N-deneb', 'deneb', 'logged_out', readiness: 'needs_sign_in'),
    ]);
    final peer = await open(t, local, body: const AccountCard(acc));
    expect(find.byKey(const ValueKey('chip-action-N-mac')), findsNothing);
    final tip = t.widget<Tooltip>(find.descendant(of: find.byKey(const ValueKey('readiness-A-N-deneb')), matching: find.byType(Tooltip)).first);
    expect(tip.message, contains('Sign in on deneb'));
    await t.tap(find.byKey(const ValueKey('chip-action-N-deneb')));
    await t.pumpAndSettle();
    expect(local.calls, ['credential N-deneb']); // only the credential comes from this node
    expect(peer.calls, ['start grok A']);
    await close(t);
  });

  testWidgets('the meter chip of a Claude token account starts a browser sign-in on that node', (t) async {
    final local = FakeNode('mac', credential: const NodeCredential(url: 'http://deneb:7777', token: 'pair-key'));
    const acc = Account(id: 'A', provider: 'claude', protocol: 'claude-headless', label: 'Claude', credentialKind: 'token', meterNodeId: 'N-mac', nodes: [
      AccountNode('N-mac', 'mac', 'ready', readiness: 'ready'),
      AccountNode('N-deneb', 'deneb', 'ready', readiness: 'ready'),
    ]);
    final peer = await open(t, local, body: const AccountCard(acc));
    expect(find.text('mac: ready · meter'), findsOneWidget);
    expect(find.byKey(const ValueKey('chip-action-N-mac')), findsNothing);
    await t.tap(find.byKey(const ValueKey('chip-action-N-deneb')));
    await t.pumpAndSettle();
    expect(peer.calls, ['start claude A login']);
    await close(t);
  });

  testWidgets('a new Claude account: token by default, then the meter sign-in on the same node', (t) async {
    final local = FakeNode('mac');
    await open(t, local, catalog: claudeToken);
    await t.tap(find.text('Claude'));
    await t.pumpAndSettle();
    expect(find.text('Meter node: this node'), findsOneWidget);
    await t.tap(find.text('Continue'));
    await t.pumpAndSettle();
    expect(local.calls, ['start claude']); // the default method (the token)
    local.next = const Login(id: 'L1', state: 'done', accountId: 'A-new', label: 'Claude');
    await t.pump(const Duration(seconds: 2));
    await t.pumpAndSettle();
    expect(local.calls, ['start claude', 'start claude A-new login']);
    expect(find.text('Signed in'), findsOneWidget);
    await t.tap(find.text('Done'));
    await t.pumpAndSettle();
  });

  testWidgets('no meter: the token alone, and the meter step offers a skip when it fails', (t) async {
    final local = FakeNode('mac');
    await open(t, local, catalog: claudeToken);
    await t.tap(find.text('Claude'));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('meter-node')));
    await t.pumpAndSettle();
    expect(find.textContaining('No usage meter'), findsOneWidget);
    await t.tap(find.text('Continue'));
    await t.pumpAndSettle();
    local.next = const Login(id: 'L1', state: 'done', accountId: 'A-new', label: 'Claude');
    await t.pump(const Duration(seconds: 2));
    await t.pumpAndSettle();
    expect(local.calls, ['start claude']);
    expect(find.text('Signed in'), findsOneWidget);
    await t.tap(find.text('Done'));
    await t.pumpAndSettle();

    // with the meter: a failed browser sign-in can be retried or skipped (the token already works)
    final again = FakeNode('mac');
    await open(t, again, catalog: claudeToken);
    await t.tap(find.text('Claude'));
    await t.pumpAndSettle();
    await t.tap(find.text('Continue'));
    await t.pumpAndSettle();
    again.next = const Login(id: 'L1', state: 'done', accountId: 'A-new', label: 'Claude');
    await t.pump(const Duration(seconds: 2));
    again.next = const Login(id: 'L2', state: 'failed', error: 'closed', accountId: 'A-new');
    await t.pumpAndSettle();
    await t.pump(const Duration(seconds: 2));
    await t.pumpAndSettle();
    expect(again.calls, ['start claude', 'start claude A-new login']);
    expect(find.byKey(const ValueKey('meter-step')), findsOneWidget);
    expect(find.text('Skip the meter'), findsOneWidget);
    await t.tap(find.text('Retry'));
    await t.pumpAndSettle();
    expect(again.calls.last, 'start claude A-new login');
    await t.tap(find.text('Skip the meter'));
    await t.pumpAndSettle();
  });
}
