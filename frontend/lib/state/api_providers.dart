import 'dart:async';
import 'dart:typed_data';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';

final projectsProvider = FutureProvider<List<Project>>((ref) => ref.watch(apiProvider).projects());
/// Tool stats for a window of days; [agent] narrows to one cat and [kind] to 'purrvisor' or 'kitten' (empty = no filter).
final toolStatsProvider = FutureProvider.family<ToolStats, ({int days, String agent, String kind, String sort})>((ref, q) => ref
    .watch(apiProvider)
    .toolStats(days: q.days, agentId: q.agent.isEmpty ? null : q.agent, kind: q.kind.isEmpty ? null : q.kind, sort: q.sort));
final agentsProvider = FutureProvider<List<Agent>>((ref) => ref.watch(apiProvider).agents());
final feedProvider = FutureProvider<List<FeedItem>>((ref) => ref.watch(apiProvider).feed());
final boopsProvider = FutureProvider<List<Boop>>((ref) => ref.watch(apiProvider).boops());
final toysProvider = FutureProvider<ToyCatalog>((ref) => ref.watch(apiProvider).toys());
/// The node's registry of user-defined MCP servers. autoDispose: each time a screen that lists them opens, it fetches afresh.
final mcpServersProvider = FutureProvider.autoDispose<List<McpServer>>((ref) => ref.watch(apiProvider).mcpServers());
/// Repo credentials for Settings > Accounts and the project pickers; refreshed by `git_credentials.changed`.
final gitCredentialsProvider = FutureProvider.autoDispose<List<GitCredential>>((ref) => ref.watch(apiProvider).gitCredentials());
/// The vault secrets of one scope: '' = global, else the project id. Refreshed by `secrets.changed`; autoDispose so a closed screen refetches.
final secretsProvider = FutureProvider.autoDispose.family<List<VaultSecret>, String>((ref, project) =>
    ref.watch(apiProvider).secrets(project: project.isEmpty ? null : project));

/// The access log of one secret (by id). Refreshed by `secrets.accessed`.
final secretAccessProvider = FutureProvider.autoDispose.family<List<VaultAccess>, String>((ref, id) =>
    ref.watch(apiProvider).secretAccess(id));
final purrsProvider = FutureProvider<List<FeedItem>>((ref) => ref.watch(apiProvider).purrs());

final usageProvider = FutureProvider<List<Usage>>((ref) => ref.watch(apiProvider).usage());
/// Balancing suggestions with the skipped accounts (`?explain=1`). Fetched on start; refetched on `usage.suggestions`.
final balanceExplainProvider = FutureProvider<BalanceExplain>((ref) => ref.watch(apiProvider).usageSuggestionsExplain());
/// The node's balancing thresholds; autoDispose so the Settings form reloads when it opens again.
/// `GET /storage/usage`: sizes per category and the clean-up preview (walks the data dir; refetched by Settings → Storage).
final storageUsageProvider = FutureProvider.autoDispose<StorageUsage>((ref) => ref.watch(apiProvider).storageUsage());
final balanceSettingsProvider = FutureProvider.autoDispose<BalanceSettings>((ref) => ref.watch(apiProvider).balanceSettings());
final providerInfosProvider = FutureProvider<List<ProviderInfo>>((ref) => ref.watch(apiProvider).providers());
/// This node's pairing key info `{enabled, key}`.
final pairingProvider = FutureProvider.autoDispose<Map<String, dynamic>>((ref) => ref.watch(apiProvider).pairing());
/// The node's general instructions text (saved value; reloads when the settings are opened again).
final generalContextProvider = FutureProvider.autoDispose<String>((ref) => ref.watch(apiProvider).generalContext());
/// The node's keep-awake switch; read when the Cat Trees tab opens, saved by its switch.
final keepAwakeProvider = FutureProvider.autoDispose<KeepAwakeSettings>((ref) => ref.watch(apiProvider).keepAwakeSettings());
final nodesProvider = FutureProvider<List<MNode>>((ref) => ref.watch(apiProvider).nodes());
/// Memory sync state per paired peer; refetched on `sync.updated` and by "Sync now".
final syncStatusProvider = FutureProvider.autoDispose<SyncStatus>((ref) => ref.watch(apiProvider).syncStatus());
final accountsProvider = FutureProvider<List<Account>>((ref) => ref.watch(apiProvider).accounts());
final commandsProvider = FutureProvider.autoDispose.family<List<Command>, String>((ref, agentId) => ref.watch(apiProvider).commands(agent: agentId));
final changesProvider = FutureProvider.autoDispose.family<ChangeSet, String>((ref, id) => ref.watch(apiProvider).changes(id));
final tasksProvider = FutureProvider.autoDispose.family<List<TaskInfo>, String>((ref, id) => ref.watch(apiProvider).tasks(id));
/// Node-wide running and queued tasks (the heavy queue view); refetched on every `task.*` event in `ui/home.dart`.
final nodeTasksProvider = FutureProvider.autoDispose<List<TaskInfo>>((ref) => ref.watch(apiProvider).nodeTasks());
final taskSlotsProvider = FutureProvider.autoDispose<TaskSlots>((ref) => ref.watch(apiProvider).taskSlots());
final taskLimitsProvider = FutureProvider.autoDispose<TaskLimits>((ref) => ref.watch(apiProvider).taskLimits());
/// This node's worker opt-in (the Litter box dialog "Work for other nodes"); read when the dialog opens, saved by its form.
final workerSettingsProvider = FutureProvider.autoDispose<WorkerSettings>((ref) => ref.watch(apiProvider).workerSettings());
/// The snapshot excludes of one project (project settings); read when the section opens, saved by its editor.
final snapshotExcludeProvider = FutureProvider.autoDispose.family<List<String>, String>((ref, id) => ref.watch(apiProvider).snapshotExclude(id));
/// Loaded when the Context tab opens (autoDispose: leaving the tab drops it); Refresh invalidates it.
final agentContextProvider = FutureProvider.autoDispose.family<AgentContext, String>((ref, id) => ref.watch(apiProvider).agentContext(id));
/// A cat's assignments. 404 means the backend has no assignments for it (older backend): none, not an error.
final assignmentsProvider = FutureProvider.autoDispose.family<List<Assignment>, String>((ref, id) async {
  try {
    return await ref.watch(apiProvider).assignments(id);
  } on ApiException catch (e) {
    if (e.status == 404) return const [];
    rethrow;
  }
});
/// Verification of a cat's active assignment, derived on the backend. 404 means no verification endpoint: `none`.
final verificationProvider = FutureProvider.autoDispose.family<Verification, String>((ref, id) async {
  try {
    return await ref.watch(apiProvider).verification(id);
  } on ApiException catch (e) {
    if (e.status == 404) return const Verification();
    rethrow;
  }
});
/// The verdict of one of the cat's assignments (`?assignment=`), so a superseded card shows its own. Keyed by (cat, assignment id).
final assignmentVerificationProvider = FutureProvider.autoDispose.family<Verification, (String, String)>((ref, key) async {
  try {
    return await ref.watch(apiProvider).verification(key.$1, assignmentId: key.$2);
  } on ApiException catch (e) {
    if (e.status == 404) return const Verification();
    rethrow;
  }
});
final attachmentProvider = FutureProvider.autoDispose.family<Uint8List, String>((ref, id) => ref.watch(apiProvider).attachment(id));

/// One diff: a path (empty = whole diff) in one layer (`all`, `uncommitted`, `committed`).
class DiffQuery {
  final String agentId, path, layer;
  const DiffQuery(this.agentId, this.path, [this.layer = 'all']);
  @override
  bool operator ==(Object other) => other is DiffQuery && other.agentId == agentId && other.path == path && other.layer == layer;
  @override
  int get hashCode => Object.hash(agentId, path, layer);
}

final diffProvider = FutureProvider.autoDispose.family<DiffResult, DiffQuery>((ref, q) => ref.watch(apiProvider).diffResult(q.agentId, path: q.path, layer: q.layer));

final gitRefsProvider = FutureProvider.autoDispose.family<GitRefs, String>((ref, id) => ref.watch(apiProvider).gitRefs(id));

/// Events of the live connection; a provider of its own so tests can feed it.
final eventStreamProvider = Provider<Stream<ApiEvent>>((ref) => ref.watch(eventBusProvider).stream);
/// Connection up (true) or down (false) changes of the live connection; tests feed it.
final wsStatusProvider = Provider<Stream<bool>>((ref) => ref.watch(eventBusProvider).statusStream);
