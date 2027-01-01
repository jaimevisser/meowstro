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

/// The status of [accountId] on a node, from that node's own `GET /accounts` (account_node never syncs, so only the
/// node itself knows). `null` = unknown (list not loaded); `'none'` = the account has no login there yet.
String? accountStatusOn(List<Account>? nodeAccounts, String accountId, String nodeId) {
  if (nodeAccounts == null) return null;
  final a = nodeAccounts.where((a) => a.id == accountId).firstOrNull;
  final n = a?.nodes.where((n) => n.nodeId == nodeId).firstOrNull;
  return n?.status ?? 'none';
}

/// Words for an [accountStatusOn] value.
String accountStatusText(String status) => switch (status) {
  'ready' => 'logged in',
  'logged_out' => 'logged out',
  'error' => 'error',
  'none' => 'not logged in yet',
  _ => status,
};

/// The per-node status pills of an account card: the local list's rows, plus each reachable peer's own row for the
/// account (it replaces a local one of the same node). A peer without a row adds nothing. [peers] maps node id →
/// (name, that node's accounts), null when the peer could not be asked.
List<AccountNode> mergedAccountNodes(Account a, Map<String, (String, List<Account>?)> peers) {
  final out = <String, AccountNode>{for (final n in a.nodes) n.nodeId: n};
  peers.forEach((id, p) {
    final s = accountStatusOn(p.$2, a.id, id);
    if (s != null && s != 'none') out[id] = AccountNode(id, p.$1, s);
  });
  return out.values.toList();
}

/// Whether a status means "this node needs a login".
bool needsLogin(String status) => status == 'logged_out';

/// Where the account card's Log in opens the wizard: the first node that needs a login, this node first. `null` = no
/// node needs one. [selfId] is this node's id.
String? loginTargetNode(List<AccountNode> nodes, String selfId) {
  final need = nodes.where((n) => needsLogin(n.status)).toList();
  if (need.isEmpty) return null;
  return need.where((n) => n.nodeId == selfId).firstOrNull?.nodeId ?? need.first.nodeId;
}
