import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/connection.dart';

/// Builds a client for a peer from its URL and pairing key (tests override it with a fake).
final peerClientFactoryProvider = Provider<ApiClient Function(String url, String token)>((ref) => ApiClient.new);

/// One API client per paired peer, built from `GET /nodes/{id}/credential` (docs/api.md). The pairing key lives only in
/// this client (memory): never in prefs, logs or events. Rebuilt when the local connection changes; a failed fetch is
/// not retried on its own (invalidate to try again), and unpairing invalidates it.
final nodeClientProvider = FutureProvider.family<ApiClient, String>((ref, nodeId) async {
  final cred = await ref.watch(apiProvider).nodeCredential(nodeId);
  return ref.read(peerClientFactoryProvider)(cred.url, cred.token);
}, retry: (_, _) => null);

/// A peer's own `GET /accounts`: the only place its per-node login status (`account_node`, never synced) is visible.
/// Errors (no credential, peer offline) leave the account cards with the local view only.
final nodeAccountsProvider = FutureProvider.autoDispose.family<List<Account>, String>((ref, nodeId) async {
  final c = await ref.watch(nodeClientProvider(nodeId).future);
  return c.accounts();
}, retry: (_, _) => null);

/// Paired peers the app can log in on (this node excluded), from [nodesProvider].
final loginPeersProvider = Provider<List<MNode>>(
  (ref) => (ref.watch(nodesProvider).asData?.value ?? const <MNode>[]).where((n) => !n.isSelf && n.url.isNotEmpty).toList(),
);
