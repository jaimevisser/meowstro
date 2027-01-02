import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';

/// Pure rules for "Log in on: `node`" (the login wizard on a paired headless node). Tested without widgets.

/// The nodes a login can run on: this node first, then paired peers the app can reach (a peer row without a URL is a
/// relay stub for the owner of a replicated cat, not a node we paired with).
List<MNode> loginNodes(List<MNode> all) => [...all.where((n) => n.isSelf), ...all.where((n) => !n.isSelf && n.url.isNotEmpty)];

/// Why a peer's credential could not be fetched, and that the login stays local. [e] is the error of
/// `GET /nodes/{id}/credential`.
String credentialFallbackText(String nodeName, Object e) {
  final why = switch (e is ApiException ? e.status : null) {
    403 => 'this connection may not read node credentials (it needs this Mac\'s local token)',
    404 => '$nodeName is not paired with this node any more',
    409 => '$nodeName was paired without a key; pair it again with its pairing key',
    _ => 'could not get its credential (${apiErrorText(e)})',
  };
  return 'Cannot log in on $nodeName: $why. Logging in on this node instead.';
}

/// The row of [accountId] for a node in a node's `GET /accounts`, null when there is none (or the list is not loaded).
AccountNode? accountNodeOn(List<Account>? nodeAccounts, String accountId, String nodeId) =>
    nodeAccounts?.where((a) => a.id == accountId).firstOrNull?.nodes.where((n) => n.nodeId == nodeId).firstOrNull;

/// The status of [accountId] on a node, from that node's own `GET /accounts` (the freshest copy: the node runs its
/// readiness check on that call). `null` = unknown (list not loaded); `'none'` = the account has no row there yet.
String? accountStatusOn(List<Account>? nodeAccounts, String accountId, String nodeId) {
  if (nodeAccounts == null) return null;
  return accountNodeOn(nodeAccounts, accountId, nodeId)?.status ?? 'none';
}

/// Words for an [accountStatusOn] value.
String accountStatusText(String status) => switch (status) {
  'ready' => 'logged in',
  'logged_out' => 'logged out',
  'error' => 'error',
  'token_pending' => 'token not here yet',
  'cli_missing' => 'CLI not installed',
  'none' => 'not logged in yet',
  _ => status,
};

/// The per-node readiness chips of an account card: the local list's rows (every node's, as they sync), each replaced
/// by a reachable peer's own row for itself when it has one (fresher: the peer ran its check on that call). A peer
/// without a row adds nothing. [peers] maps node id → (name, that node's accounts), null when the peer could not be asked.
List<AccountNode> mergedAccountNodes(Account a, Map<String, (String, List<Account>?)> peers) {
  final out = <String, AccountNode>{for (final n in a.nodes) n.nodeId: n};
  peers.forEach((id, p) {
    final n = accountNodeOn(p.$2, a.id, id);
    if (n != null) out[id] = AccountNode(id, p.$1, n.status, readiness: n.readiness, hint: n.hint);
  });
  return out.values.toList();
}

/// Whether a node's row means "this node needs a login" (not: its CLI is missing or its token is on the way).
bool needsLogin(AccountNode n) => n.readiness == 'needs_sign_in';

/// The chip text of a readiness value.
String readinessText(String readiness) => switch (readiness) {
  'ready' => 'ready',
  'needs_sign_in' => 'needs sign-in',
  'token_pending' => 'token pending',
  'cli_missing' => 'CLI missing',
  _ => readiness,
};

/// The chip tooltip: the node's hint (install hint or reason), or that it is ready.
String readinessTooltip(AccountNode n) => n.hint.isNotEmpty ? n.hint : (n.readiness == 'ready' ? 'Ready on ${n.nodeName}' : readinessText(n.readiness));

/// Where the account card's Log in opens the wizard: the first node that needs a login, this node first. `null` = no
/// node needs one. [selfId] is this node's id.
String? loginTargetNode(List<AccountNode> nodes, String selfId) {
  final need = nodes.where(needsLogin).toList();
  if (need.isEmpty) return null;
  return need.where((n) => n.nodeId == selfId).firstOrNull?.nodeId ?? need.first.nodeId;
}

/// What tapping a readiness chip does (login once, slices 2+3): [ChipAction.signIn] on a node that needs a sign-in
/// ("Sign in on `node`": the wizard on that node), [ChipAction.meter] on a ready node of a Claude token account that is
/// not its meter node ("Use `node` as the usage meter": a browser sign-in there), else nothing.
enum ChipAction { signIn, meter }

ChipAction? chipAction(Account a, AccountNode n) {
  if (a.provider == 'ollama' || a.protocol == 'local-llm') return null;
  if (needsLogin(n)) return ChipAction.signIn;
  if (a.provider == 'claude' && a.credentialKind == 'token' && n.readiness == 'ready' && a.meterNodeId != n.nodeId) return ChipAction.meter;
  return null;
}

/// The words of a [chipAction] on the node named [nodeName].
String chipActionText(ChipAction action, String nodeName) => switch (action) {
  ChipAction.signIn => 'Sign in on $nodeName',
  ChipAction.meter => 'Use $nodeName as the usage meter (browser sign-in there)',
};

/// Whether [n] is the account's meter node.
bool isMeterNode(Account a, AccountNode n) => a.meterNodeId.isNotEmpty && a.meterNodeId == n.nodeId;

/// Whether the wizard offers "Meter node: `node`" for the chosen provider and method: a Claude setup-token cannot read
/// the usage meter, so a browser sign-in on one node does it for all.
bool offersMeter(String? provider, String? method) => provider == 'claude' && method == 'token';

/// The line under the meter choice.
String meterNote(String nodeName) =>
    'After the token, sign in with the browser on $nodeName too: it reads the usage meter and shares it with the other nodes, which run on the token.';
