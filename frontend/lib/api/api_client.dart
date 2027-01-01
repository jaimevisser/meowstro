import 'dart:typed_data';

import 'package:dio/dio.dart';

import 'package:meowstro/models/models.dart';

class ApiException implements Exception {
  final int? status;
  final String code, message;
  ApiException(this.message, {this.status, this.code = ''});
  @override
  String toString() => message;
}

/// Message to show for a failed call.
String apiErrorText(Object e) => e is ApiException ? e.message : '$e';

/// Typed client for docs/api.md. All UI talks to the backend through this.
/// Cancels an in-flight request (keeps dio out of the UI layer).
class ApiCancel {
  final CancelToken _t = CancelToken();
  void cancel() => _t.cancel();
}

class ApiClient {
  final String baseUrl;
  final String token;
  final Dio _dio;

  ApiClient(String url, this.token, {Dio? dio})
      : baseUrl = url.replaceAll(RegExp(r'/+$'), ''),
        _dio = dio ?? Dio() {
    _dio.options
      ..baseUrl = '${url.replaceAll(RegExp(r'/+$'), '')}/api/v1'
      ..connectTimeout = const Duration(seconds: 8)
      ..receiveTimeout = const Duration(seconds: 60)
      ..headers = {if (token.isNotEmpty) 'Authorization': 'Bearer $token'};
  }

  Uri eventsUri({String? after}) {
    final u = Uri.parse(baseUrl);
    return Uri(
      scheme: u.scheme == 'https' ? 'wss' : 'ws',
      host: u.host,
      port: u.hasPort ? u.port : null,
      path: '${u.path}/ws/events'.replaceAll('//', '/'),
      queryParameters: {if (after != null && after.isNotEmpty) 'after': after, if (token.isNotEmpty) 'token': token},
    );
  }

  Future<dynamic> _req(String method, String path, {Object? body, Map<String, dynamic>? query, String? contentType, CancelToken? cancel, Duration? receiveTimeout}) async =>
      (await _send(method, path, body: body, query: query, contentType: contentType, cancel: cancel, receiveTimeout: receiveTimeout)).data;

  /// Like [_req] but returns the whole response (for headers).
  Future<Response<dynamic>> _send(String method, String path, {Object? body, Map<String, dynamic>? query, String? contentType, CancelToken? cancel, Duration? receiveTimeout}) async {
    try {
      return await _dio.request<dynamic>(path, data: body, queryParameters: query, cancelToken: cancel, options: Options(method: method, contentType: contentType, receiveTimeout: receiveTimeout));
    } on DioException catch (e) {
      final d = e.response?.data;
      // the knowledge routes answer `{error: "<sentence>"}`; the rest `{error: {code, message}}`
      if (d is Map && d['error'] is String) throw ApiException(d['error'] as String, status: e.response?.statusCode);
      if (d is Map && d['error'] is Map) {
        final er = d['error'] as Map;
        throw ApiException('${er['message'] ?? e.message}', status: e.response?.statusCode, code: '${er['code'] ?? ''}');
      }
      throw ApiException(e.response != null ? 'HTTP ${e.response!.statusCode}' : (e.message ?? 'network error'), status: e.response?.statusCode);
    }
  }

  List<T> _l<T>(dynamic d, T Function(Json) f) => d is List ? d.whereType<Map>().map((e) => f(Map<String, dynamic>.from(e))).toList() : <T>[];
  Json _m(dynamic d) => d is Map ? Map<String, dynamic>.from(d) : <String, dynamic>{};

  // --- info / nodes / accounts
  Future<MNode> info() async => MNode.fromJson(_m(_m(await _req('GET', '/info'))['node']));
  Future<List<MNode>> nodes() async => _l(await _req('GET', '/nodes'), MNode.fromJson);
  Future<Json> storage() async => _m(await _req('GET', '/storage'));
  Future<StorageUsage> storageUsage() async => StorageUsage.fromJson(_m(await _req('GET', '/storage/usage', receiveTimeout: const Duration(minutes: 2))));
  Future<StorageCleanup> cleanupStorage() async => StorageCleanup.fromJson(_m(await _req('POST', '/storage/cleanup', receiveTimeout: const Duration(minutes: 5))));
  Future<StorageSettings> setStorageSettings(StorageSettings s) async => StorageSettings.fromJson(_m(await _req('PUT', '/storage/settings', body: s.toJson())));
  Future<void> moveStorage({String? path, bool reset = false}) => _req('POST', '/storage', body: {'path': ?path, 'reset': reset});
  Future<void> renameNode(String id, String name) => _req('PATCH', '/nodes/$id', body: {'name': name});
  Future<void> addNode(String url, {String? key}) => _req('POST', '/nodes', body: {'url': url, if (key != null && key.isNotEmpty) 'key': key});
  /// Unpairs a peer here. It keeps the secrets it already received (see [unpairWarning]).
  Future<void> removeNode(String id) => _req('DELETE', '/nodes/$id');
  /// URL and pairing key of a paired peer, for a client that talks to it directly (local token only; 403 for this
  /// node, 404 unknown, 409 paired without a key). Keep the result in memory only.
  Future<NodeCredential> nodeCredential(String id) async => NodeCredential.fromJson(_m(await _req('GET', '/nodes/$id/credential')));
  /// This node's pairing key (what other nodes need to pair with it): `{enabled, key}`.
  Future<Json> pairing() async => _m(await _req('GET', '/pairing'));
  Future<Json> rotatePairing() async => _m(await _req('POST', '/pairing/rotate'));
  /// Memory repo sync state of every paired peer.
  Future<SyncStatus> syncStatus() async => SyncStatus.fromJson(_m(await _req('GET', '/sync/status')));
  /// One memory pull against every reachable peer; answers like [syncStatus].
  Future<SyncStatus> syncRun() async => SyncStatus.fromJson(_m(await _req('POST', '/sync/run')));
  Future<List<Account>> accounts() async => _l(await _req('GET', '/accounts'), Account.fromJson);
  /// Repo credentials (GitHub / GitLab personal access tokens). The token is never returned.
  Future<List<GitCredential>> gitCredentials() async => _l(await _req('GET', '/git-credentials'), GitCredential.fromJson);
  /// Validates the token on the host; the backend answers 400 with a sentence when it is rejected.
  Future<GitCredential> createGitCredential(Json body) async => GitCredential.fromJson(_m(await _req('POST', '/git-credentials', body: body)));
  Future<GitCredential> patchGitCredential(String id, Json body) async => GitCredential.fromJson(_m(await _req('PATCH', '/git-credentials/$id', body: body)));
  Future<void> deleteGitCredential(String id) => _req('DELETE', '/git-credentials/$id');
  /// Creates a provider account without a login (the local model). Returns the account.
  Future<Account> createAccount({required String provider, required String protocol, required String label, Json settings = const {}}) async =>
      Account.fromJson(_m(await _req('POST', '/accounts', body: {'provider': provider, 'protocol': protocol, 'label': label, 'settings': settings})));

  Future<LocalSetup> localModelSetup() async => LocalSetup.fromJson(_m(await _req('GET', '/local-model/setup')));
  Future<LocalModelStatus> localModel() async => LocalModelStatus.fromJson(_m(await _req('GET', '/local-model')));
  Future<void> localModelStart() => _req('POST', '/local-model/start');
  Future<void> localModelStop() => _req('POST', '/local-model/stop');
  /// Starts a download (202); progress comes as WS `local_model.pull`.
  Future<void> localModelPull(String model) => _req('POST', '/local-model/pull', body: {'model': model});
  Future<void> localModelPullCancel() => _req('DELETE', '/local-model/pull');
  Future<void> patchAccount(String id, Json body) => _req('PATCH', '/accounts/$id', body: body);
  Future<void> deleteAccount(String id) => _req('DELETE', '/accounts/$id');
  Future<List<ProviderInfo>> providers() async => _l(await _req('GET', '/providers'), ProviderInfo.fromJson);
  /// Runs the node's fixed install command for a provider CLI; resolves when it finishes (can take minutes).
  /// Cancelling [cancel] closes the request, which stops the install on the node.
  Future<InstallResult> installProvider(String id, {ApiCancel? cancel}) async =>
      InstallResult.fromJson(_m(await _req('POST', '/providers/$id/install', body: const {}, cancel: cancel?._t, receiveTimeout: const Duration(minutes: 25))));
  Future<Login> startLogin(Json body) async => Login.fromJson(_m(await _req('POST', '/logins', body: body)));
  Future<Login> login(String id) async => Login.fromJson(_m(await _req('GET', '/logins/$id')));
  Future<void> loginInput(String id, String text) => _req('POST', '/logins/$id/input', body: {'text': text});
  Future<void> cancelLogin(String id) => _req('DELETE', '/logins/$id');
  Uri wsUri(String path) {
    final base = Uri.parse(baseUrl);
    return Uri(scheme: base.scheme == 'https' ? 'wss' : 'ws', host: base.host, port: base.hasPort ? base.port : null, path: path, queryParameters: {if (token.isNotEmpty) 'token': token});
  }
  Future<String> canvasTerminal(String itemId) async => (_m(await _req('POST', '/canvas/items/$itemId/terminal'))['ws'] ?? '').toString();
  Future<List<Boop>> boops() async => _l(await _req('GET', '/boops'), Boop.fromJson);
  Future<Boop> createBoop(Json body) async => Boop.fromJson(_m(await _req('POST', '/boops', body: body)));
  Future<void> patchBoop(String id, Json body) => _req('PATCH', '/boops/$id', body: body);
  Future<void> deleteBoop(String id) => _req('DELETE', '/boops/$id');
  Future<void> fireBoop(String id) => _req('POST', '/boops/$id/fire');

  // Work queue of a Purrvisor (docs/api.md "Work queue")
  Future<WorkQueue> workQueue(String agentId) async => WorkQueue.fromJson(_m(await _req('GET', '/agents/$agentId/work')));
  Future<WorkItem> enqueueWork(String agentId, String text, {String intent = 'do', String mode = 'queue', Json? sourceRef}) async =>
      WorkItem.fromJson(_m(await _req('POST', '/agents/$agentId/work', body: {'text': text, 'intent': intent, 'mode': mode, 'source_ref': ?sourceRef})));
  Future<void> patchWork(String id, Json body) => _req('PATCH', '/work/$id', body: body);
  Future<void> deleteWork(String id) => _req('DELETE', '/work/$id');
  Future<WorkQueue> reorderWork(String agentId, List<String> ids) async => WorkQueue.fromJson(_m(await _req('POST', '/agents/$agentId/work/reorder', body: {'ids': ids})));
  Future<void> transferWork(String id, String toAgentId) => _req('POST', '/work/$id/transfer', body: {'agent_id': toAgentId});
  Future<void> pauseWork(String agentId) => _req('POST', '/agents/$agentId/work/pause');
  Future<void> resumeWork(String agentId) => _req('POST', '/agents/$agentId/work/resume');
  /// `{item, queued}`: `queued` is whether the dispatch message was queued again.
  Future<({WorkItem item, bool queued})> redeliverWork(String id) async {
    final m = _m(await _req('POST', '/work/$id/redeliver'));
    return (item: WorkItem.fromJson(_m(m['item'])), queued: m['queued'] == true);
  }
  Future<void> startNextWork(String agentId) => _req('POST', '/agents/$agentId/work/next');
  Future<void> completeWork(String id, {Json? receipt}) => _req('POST', '/work/$id/complete', body: {'receipt': ?receipt});
  Future<void> blockWork(String id, String reason) => _req('POST', '/work/$id/block', body: {'reason': reason});

  // --- issue sync (docs/api.md "Issue sync"); upstream failures land in `last_error`, not in an HTTP error
  Future<IssueSync> issueSync(String projectId) async => IssueSync.fromJson(_m(await _req('GET', '/projects/$projectId/issue-sync')));
  Future<IssueSync> putIssueSync(String projectId, Json body) async => IssueSync.fromJson(_m(await _req('PUT', '/projects/$projectId/issue-sync', body: body)));
  Future<IssueSync> runIssueSync(String projectId) async => IssueSync.fromJson(_m(await _req('POST', '/projects/$projectId/issue-sync/run')));

  // --- shared backlog (docs/api.md "Shared backlog")
  Future<Backlog> backlog(String projectId, {String? status, int? history}) async =>
      Backlog.fromJson(_m(await _req('GET', '/projects/$projectId/backlog', query: {'status': ?status, 'history': ?history})));
  Future<BacklogItem> createBacklogItem(String projectId, {String title = '', String text = '', String intent = 'do', String assigneeAgentId = '', int priority = 0, List<String> labels = const [], List<String> dependsOn = const []}) async =>
      BacklogItem.fromJson(_m(await _req('POST', '/projects/$projectId/backlog', body: {
        if (title.isNotEmpty) 'title': title,
        if (text.isNotEmpty || title.isEmpty) 'text': text,
        'intent': intent,
        if (assigneeAgentId.isNotEmpty) 'assignee_agent_id': assigneeAgentId,
        'priority': priority,
        if (labels.isNotEmpty) 'labels': labels,
        if (dependsOn.isNotEmpty) 'depends_on': dependsOn,
      })));
  Future<BacklogItem> backlogItem(String id) async => BacklogItem.fromJson(_m(await _req('GET', '/backlog/$id')));
  Future<BacklogItem> patchBacklogItem(String id, Json body) async => BacklogItem.fromJson(_m(await _req('PATCH', '/backlog/$id', body: body)));
  /// The board drag in one step: place the item before/after another open one and/or change its intent (docs/api.md `POST /backlog/{id}/move`).
  Future<BacklogItem> moveBacklogItem(String id, {String? before, String? after, String? intent}) async =>
      BacklogItem.fromJson(_m(await _req('POST', '/backlog/$id/move', body: {'before': ?before, 'after': ?after, 'intent': ?intent})));
  Future<void> deleteBacklogItem(String id) => _req('DELETE', '/backlog/$id');
  Future<BacklogItem> addBacklogDep(String id, String dependsOn) async => BacklogItem.fromJson(_m(await _req('POST', '/backlog/$id/deps', body: {'depends_on': dependsOn})));
  Future<BacklogItem> removeBacklogDep(String id, String dep) async => BacklogItem.fromJson(_m(await _req('DELETE', '/backlog/$id/deps/$dep')));
  /// An explicit claim for the Purrvisor [agentId]; `409`/`403`/`400` come back as an [ApiException] with the node's reason.
  Future<BacklogClaim> claimBacklogItem(String id, String agentId) async => BacklogClaim.fromJson(_m(await _req('POST', '/backlog/$id/claim', body: {'agent_id': agentId})));
  /// What this Purrvisor could take next. A suggestion only: it never claims.
  Future<BacklogNext> backlogNext(String agentId) async => BacklogNext.fromJson(_m(await _req('GET', '/agents/$agentId/backlog/next')));
  Future<ToyCatalog> toys() async => ToyCatalog.fromJson(_m(await _req('GET', '/toys')));
  Future<void> setToyDefaults(String kind, List<String> disabled) => _req('PUT', '/toys/defaults', body: {'kind': kind, 'disabled': disabled});
  Future<List<McpServer>> mcpServers() async => _l(await _req('GET', '/mcp-servers'), McpServer.fromJson);
  /// [reveal] returns the real env and header values (the edit form); otherwise they come back masked.
  Future<McpServer> mcpServer(String name, {bool reveal = false}) async => McpServer.fromJson(_m(await _req('GET', '/mcp-servers/$name', query: reveal ? {'reveal': 'true'} : null)));
  Future<McpServer> putMcpServer(String name, Json body) async => McpServer.fromJson(_m(await _req('PUT', '/mcp-servers/$name', body: body)));
  Future<void> deleteMcpServer(String name) => _req('DELETE', '/mcp-servers/$name');
  /// Node-wide instructions sent to every cat after the built-in layers. Empty means unset.
  Future<String> generalContext() async => (_m(await _req('GET', '/settings/general-context'))['text'] ?? '').toString();
  /// Saves the text (max 32 KB; the server answers 400 when it is longer) and returns the stored text.
  Future<String> setGeneralContext(String text) async => (_m(await _req('PUT', '/settings/general-context', body: {'text': text}))['text'] ?? '').toString();
  Future<List<Usage>> usage() async => _l(await _req('GET', '/usage'), Usage.fromJson);
  /// Balancing suggestions (docs/api.md "Balancing suggestions"); the array form.
  Future<List<BalanceSuggestion>> usageSuggestions() async => _l(await _req('GET', '/usage/suggestions'), BalanceSuggestion.fromJson);
  /// The same with `?explain=1`: the suggestions plus the accounts skipped and why.
  Future<BalanceExplain> usageSuggestionsExplain() async => BalanceExplain.fromJson(_m(await _req('GET', '/usage/suggestions', query: {'explain': 1})));
  Future<BalanceSettings> balanceSettings() async => BalanceSettings.fromJson(_m(await _req('GET', '/settings/balance')));
  /// Saves the thresholds; the node answers 400 with a sentence when they are out of range.
  Future<BalanceSettings> setBalanceSettings(BalanceSettings s) async => BalanceSettings.fromJson(_m(await _req('PUT', '/settings/balance', body: s.toJson())));
  Future<KeepAwakeSettings> keepAwakeSettings() async => KeepAwakeSettings.fromJson(_m(await _req('GET', '/settings/keep-awake')));
  Future<KeepAwakeSettings> setKeepAwake(bool on) async => KeepAwakeSettings.fromJson(_m(await _req('PUT', '/settings/keep-awake', body: KeepAwakeSettings(keepAwake: on).toJson())));
  /// [sort] is `calls`, `result_bytes` or `input_bytes` (empty = the server's default, by calls).
  Future<ToolStats> toolStats({int days = 30, String? agentId, String? kind, String sort = ''}) async =>
      ToolStats.fromJson(_m(await _req('GET', '/stats/tools', query: {'days': days, 'agent': ?agentId, 'kind': ?kind, if (sort.isNotEmpty) 'sort': sort})));

  // --- projects
  Future<List<Project>> projects() async => _l(await _req('GET', '/projects'), Project.fromJson);
  Future<Project> createProject(Json body) async => Project.fromJson(_m(await _req('POST', '/projects', body: body)));
  /// One folder level of the project's replica on this node (lazy; ask again per folder).
  Future<List<TreeEntry>> projectTree(String id, {String path = '', String ref = ''}) async =>
      _l(_m(await _req('GET', '/projects/$id/tree', query: {if (path.isNotEmpty) 'path': path, if (ref.isNotEmpty) 'ref': ref}))['entries'], TreeEntry.fromJson);

  Future<ProjectFile> projectFile(String id, String path, {String ref = ''}) async =>
      ProjectFile.fromJson(_m(await _req('GET', '/projects/$id/file', query: {'path': path, if (ref.isNotEmpty) 'ref': ref})));

  Future<GitGraph> gitGraph(String id, {int limit = 200}) async => GitGraph.fromJson(_m(await _req('GET', '/projects/$id/git/graph', query: {'limit': limit})));

  Future<GitRefs> gitRefs(String id) async => GitRefs.fromJson(_m(await _req('GET', '/projects/$id/git/refs')));

  Future<CommitDetail> commitDetail(String id, String sha) async => CommitDetail.fromJson(_m(await _req('GET', '/projects/$id/git/commits/$sha')));

  Future<CommitDiff> commitDiff(String id, String sha, {String path = ''}) async =>
      CommitDiff.fromJson(_m(await _req('GET', '/projects/$id/git/commits/$sha/diff', query: {if (path.isNotEmpty) 'path': path})));

  /// mode: `files` (names) or `content`. Throws ApiException on 400/404.
  Future<ProjectSearchResult> projectSearch(String id, String q, {String mode = 'files', String ref = '', int limit = 100}) async =>
      ProjectSearchResult.fromJson(_m(await _req('GET', '/projects/$id/search', query: {'q': q, 'mode': mode, if (ref.isNotEmpty) 'ref': ref, 'limit': limit})));

  Future<Project> project(String id) async => Project.fromJson(_m(await _req('GET', '/projects/$id')));
  Future<void> patchProject(String id, Json body) => _req('PATCH', '/projects/$id', body: body);
  Future<void> deleteProject(String id) => _req('DELETE', '/projects/$id');
  Future<List<GithubRepo>> githubRepos(String q) async => _l(await _req('GET', '/github/repos', query: {'q': q}), GithubRepo.fromJson);
  /// Repos a repo credential can see (Add project sheet). Errors (a host that rejects the token) come as [ApiException].
  Future<List<GithubRepo>> gitCredentialRepos(String id, String q) async => _l(await _req('GET', '/git-credentials/$id/repos', query: {'q': q}), GithubRepo.fromJson);

  // --- canvas
  Future<CanvasData> canvas(String projectId) async => CanvasData.fromJson(_m(await _req('GET', '/projects/$projectId/canvas')));
  Future<CanvasItem> addCanvasItem(String projectId, Json body) async => CanvasItem.fromJson(_m(await _req('POST', '/projects/$projectId/canvas/items', body: body)));
  Future<void> patchCanvasItem(String id, Json body) => _req('PATCH', '/canvas/items/$id', body: body);
  Future<void> deleteCanvasItem(String id) => _req('DELETE', '/canvas/items/$id');
  Future<CanvasEdge> addCanvasEdge(String projectId, Json body) async => CanvasEdge.fromJson(_m(await _req('POST', '/projects/$projectId/canvas/edges', body: body)));
  Future<void> deleteCanvasEdge(String id) => _req('DELETE', '/canvas/edges/$id');

  // --- knowledge: memory logs and manuals (docs/api.md "Knowledge")
  /// [scope] is `project` or `general` (empty = both); [before] is the `next` cursor of the previous page.
  Future<LogPage> knowledgeLogs({String project = '', String scope = '', String cat = '', String q = '', String before = '', int limit = 50}) async {
    final m = _m(await _req('GET', '/knowledge/logs', query: {
      if (project.isNotEmpty) 'project': project,
      if (scope.isNotEmpty) 'scope': scope,
      if (cat.isNotEmpty) 'cat': cat,
      if (q.isNotEmpty) 'q': q,
      if (before.isNotEmpty) 'before': before,
      'limit': limit,
    }));
    final next = jStr(m['next']);
    return LogPage(_l(m['entries'], LogEntry.fromJson), next.isEmpty ? null : next);
  }

  /// The user's note (written as cat `User`). [scope] is `general` or `project` (then [project] is required).
  Future<LogWrite> addKnowledgeLog({required String text, required String scope, String project = ''}) async {
    final m = _m(await _req('POST', '/knowledge/logs', body: {'text': text, 'scope': scope, if (project.isNotEmpty) 'project': project}));
    return LogWrite(LogEntry.fromJson(_m(m['entry'])), m['truncated'] == true);
  }

  Future<List<String>> knowledgeCats({String project = ''}) async => jStrs(await _req('GET', '/knowledge/cats', query: {if (project.isNotEmpty) 'project': project}));
  Future<List<ManualSummary>> manuals() async => _l(await _req('GET', '/knowledge/manuals'), ManualSummary.fromJson);
  Future<Manual> manual(String name) async => Manual.fromJson(_m(await _req('GET', '/knowledge/manuals/$name')));
  /// Creates or replaces a manual. The server answers 400 for a bad name or empty body, 413 when it is over 64 KB.
  Future<Manual> putManual(String name, String body) async => Manual.fromJson(_m(await _req('PUT', '/knowledge/manuals/$name', body: {'body': body})));
  Future<void> deleteManual(String name) => _req('DELETE', '/knowledge/manuals/$name');

  // --- agents
  Future<List<Agent>> agents({String? kind, String? projectId}) async =>
      _l(await _req('GET', '/agents', query: {'kind': ?kind, 'project_id': ?projectId}), Agent.fromJson);
  Future<Agent> spawnAgent(Json body) async => Agent.fromJson(_m(await _req('POST', '/agents', body: body)));
  Future<Agent> agent(String id) async => Agent.fromJson(_m(await _req('GET', '/agents/$id')));
  Future<AgentContext> agentContext(String id) async => AgentContext.fromJson(_m(await _req('GET', '/agents/$id/context')));
  Future<String> suggestName() async => (_m(await _req('GET', '/agents/suggest-name'))['name'] ?? '').toString();
  Future<Agent> setAgentProject(String id, String projectId) async => Agent.fromJson(_m(await _req('POST', '/agents/$id/project', body: {'project_id': projectId})));
  Future<void> setProviderDefaults(String provider, String kind, Json d) => _req('PUT', '/providers/$provider/defaults', body: {'kind': kind, ...d});
  Future<void> patchAgent(String id, Json body) => _req('PATCH', '/agents/$id', body: body);
  Future<void> deleteAgent(String id) => _req('DELETE', '/agents/$id');
  Future<List<Message>> messages(String id, {int afterSeq = 0}) async =>
      _l(await _req('GET', '/agents/$id/messages', query: {'after_seq': afterSeq}), Message.fromJson);
  /// A page of the transcript, `limit` 1..500. Without [beforeSeq] it is the newest [limit] messages, oldest first;
  /// [beforeSeq] pages back to the messages just before that seq.
  Future<MessagePage> messagePage(String id, {required int limit, int? beforeSeq}) async {
    final r = await _send('GET', '/agents/$id/messages', query: {'limit': limit, 'before_seq': ?beforeSeq});
    return MessagePage(_l(r.data, Message.fromJson), hasMoreBefore: r.headers.value('x-has-more-before') == 'true');
  }
  /// Cat-to-cat messages to and from [id], newest first; [before] is the id of the oldest one already loaded.
  Future<CatMessagePage> catMessages(String id, {String with_ = '', String kind = '', String before = '', int limit = 50}) async {
    final r = _m(await _req('GET', '/agents/$id/cat-messages', query: {if (with_.isNotEmpty) 'with': with_, if (kind.isNotEmpty) 'kind': kind, if (before.isNotEmpty) 'before': before, 'limit': limit}));
    return CatMessagePage(_l(r['items'], CatMessage.fromJson), r['has_more'] == true);
  }

  /// Raw upload of one image; returns the attachment id to send with a message.
  Future<String> uploadAttachment(Uint8List bytes, String contentType) async => '${_m(await _req('POST', '/attachments', body: bytes, contentType: contentType))['id'] ?? ''}';

  Future<void> sendMessage(String id, String text, {List<String> attachments = const []}) =>
      _req('POST', '/agents/$id/messages', body: {'text': text, if (attachments.isNotEmpty) 'attachments': attachments});
  Future<void> cancel(String id) => _req('POST', '/agents/$id/cancel');
  /// The cat's changes: the net list plus the uncommitted and committed layers (absent on older backends, see [ChangeSet]).
  Future<ChangeSet> changes(String id) async => ChangeSet.fromJson(_m(await _req('GET', '/agents/$id/changes')));
  /// Unified diff of [path] (whole diff when empty) in one [layer]: `all` (net, the default), `uncommitted` or `committed`.
  Future<String> diff(String id, {String? path, String layer = 'all'}) async => (await diffResult(id, path: path, layer: layer)).unified;
  /// Same call as [diff], with the truncation flags (see [DiffResult]).
  Future<DiffResult> diffResult(String id, {String? path, String layer = 'all'}) async => DiffResult.fromJson(_m(await _req('GET', '/agents/$id/diff', query: {
        if (path != null && path.isNotEmpty) 'path': path,
        if (layer != 'all') 'layer': layer,
      })));
  /// Older backends answer `{merged: true}` (or nothing): that counts as merged.
  Future<MergeResult> merge(String id, {String? strategy}) async {
    return MergeResult.fromBody(await _req('POST', '/agents/$id/merge', body: {'strategy': ?strategy}));
  }
  /// The cat's assignments, newest first.
  Future<List<Assignment>> assignments(String id) async => _l(_m(await _req('GET', '/agents/$id/assignments'))['assignments'], Assignment.fromJson);
  /// Verification of the active assignment, or of [assignmentId] (`?assignment=`, its own verdict). A cat without one answers `none`.
  Future<Verification> verification(String id, {String? assignmentId}) async =>
      Verification.fromJson(_m(await _req('GET', '/agents/$id/verification', query: {if (assignmentId != null && assignmentId.isNotEmpty) 'assignment': assignmentId})));
  /// Acknowledges a review or research assignment (the note is optional).
  Future<void> ackAssignment(String agentId, String assignmentId, {String note = ''}) =>
      _req('POST', '/agents/$agentId/assignments/$assignmentId/ack', body: {if (note.trim().isNotEmpty) 'note': note.trim()});
  /// Approves or returns (`return`, with a note) one supervisor_review requirement. [submission] is the submission the reviewer saw;
  /// a stale one is refused with `400`.
  Future<ReviewResult> reviewAssignment(String agentId, String assignmentId, {required int submission, required String requirement, required String decision, String note = ''}) async =>
      ReviewResult.fromJson(_m(await _req('POST', '/agents/$agentId/assignments/$assignmentId/review', body: {
        'submission': submission,
        'requirement': requirement,
        'decision': decision,
        if (note.trim().isNotEmpty) 'note': note.trim(),
      })));
  /// The user's sign-off of one `human_signoff` requirement of the current submission (the only decider of that type; `/review` refuses it).
  /// Same rules and result as [reviewAssignment]: a stale submission is `400`; a `return` needs a note.
  Future<ReviewResult> signoffAssignment(String agentId, String assignmentId, {required int submission, required String requirement, required String decision, String note = ''}) async =>
      ReviewResult.fromJson(_m(await _req('POST', '/agents/$agentId/assignments/$assignmentId/signoff', body: {
        'submission': submission,
        'requirement': requirement,
        'decision': decision,
        if (note.trim().isNotEmpty) 'note': note.trim(),
      })));
  /// Commits the uncommitted layer. Answers `committed: false` when the worktree was already clean (a race with another commit);
  /// an answer without the field counts as committed.
  Future<bool> commit(String id, {String? message}) async {
    final r = _m(await _req('POST', '/agents/$id/commit', body: {if (message != null && message.isNotEmpty) 'message': message}));
    return r['committed'] != false;
  }

  // --- tasks
  Future<List<TaskInfo>> tasks(String agentId) async => _l(await _req('GET', '/agents/$agentId/tasks'), TaskInfo.fromJson);

  /// Returns (text, nextOffset). Tolerant of `{output|text|data, next|offset|size}` or a bare string.
  Future<(String, int)> taskOutput(String id, {int since = 0}) async {
    final d = await _req('GET', '/tasks/$id/output', query: {'since': since});
    if (d is String) return (d, since + d.length);
    final m = _m(d);
    final t = (m['output'] ?? m['text'] ?? m['data'] ?? '').toString();
    final next = m['next'] ?? m['offset'] ?? m['size'];
    return (t, next is num ? next.toInt() : since + t.length);
  }

  Future<void> taskInput(String id, String text) => _req('POST', '/tasks/$id/input', body: {'text': text});
  Future<void> taskStop(String id) => _req('POST', '/tasks/$id/stop');
  /// Node-wide running and queued tasks (newest first), each with `agent_name`; filter `heavy` for the heavy queue.
  Future<List<TaskInfo>> nodeTasks({String states = 'queued,running'}) async => _l(await _req('GET', '/tasks', query: {'state': states}), TaskInfo.fromJson);
  Future<TaskSlots> taskSlots() async => TaskSlots.fromJson(_m(await _req('GET', '/node/task-slots')));
  Future<TaskLimits> taskLimits() async => TaskLimits.fromJson(_m(await _req('GET', '/settings/task-limits')));
  /// Saves the heavy slot count; the node answers 400 outside 1..64. Raising it starts queued tasks at once.
  Future<TaskLimits> setTaskLimits(TaskLimits l) async => TaskLimits.fromJson(_m(await _req('PUT', '/settings/task-limits', body: l.toJson())));
  /// Retries a placed task whose outcome is unknown or that failed. Answers the NEW task (a replacement, `retryOf` = this one).
  /// 409 (worker unconfirmed, job still queued or running, or the task is not retryable) comes as [ApiException] with the node's sentence.
  Future<TaskInfo> retryTask(String id) async => TaskInfo.fromJson(_m(await _req('POST', '/tasks/$id/retry')));

  // --- worker settings (docs/api.md "Worker settings"): this node runs jobs of paired nodes for the chosen projects
  Future<WorkerSettings> workerSettings() async => WorkerSettings.fromJson(_m(await _req('GET', '/settings/worker')));
  /// Saves the worker opt-in; `projects` must exist on this node (else 400 with a sentence).
  Future<WorkerSettings> setWorkerSettings(WorkerSettings w) async => WorkerSettings.fromJson(_m(await _req('PUT', '/settings/worker', body: w.toJson())));
  /// Extra glob patterns left out of this node's snapshots of the project (on top of the built-in secret excludes).
  Future<List<String>> snapshotExclude(String projectId) async => jStrs(_m(await _req('GET', '/projects/$projectId/snapshot-exclude'))['exclude']);
  Future<List<String>> setSnapshotExclude(String projectId, List<String> exclude) async =>
      jStrs(_m(await _req('PUT', '/projects/$projectId/snapshot-exclude', body: {'exclude': exclude}))['exclude']);

  // --- vault (docs/api.md "Vault"): `project` null = the global secrets, else that project's own. Values are write-only.
  Future<List<VaultSecret>> secrets({String? project}) async =>
      _l(await _req('GET', '/secrets', query: project == null ? null : {'project': project}), VaultSecret.fromJson);
  /// Creates a secret. `body`: {name, description?, expose?, mode?, kittens?, value?}. 400 (bad or reserved name) and 409 (name taken) come as [ApiException] with the node's sentence.
  Future<VaultSecret> createSecret(Json body, {String? project}) async =>
      VaultSecret.fromJson(_m(await _req('POST', '/secrets', body: body, query: project == null ? null : {'project': project})));
  /// Updates a secret; every field of `body` is optional (an omitted field is unchanged, an omitted `value` keeps the stored one).
  Future<VaultSecret> updateSecret(String id, Json body) async => VaultSecret.fromJson(_m(await _req('PUT', '/secrets/$id', body: body)));
  Future<void> deleteSecret(String id) => _req('DELETE', '/secrets/$id');
  /// The newest access-log entries of a secret (on-demand fetches by cats on this node), newest first.
  Future<List<VaultAccess>> secretAccess(String id, {int limit = 20}) async =>
      _l(await _req('GET', '/secrets/$id/access', query: {'limit': '$limit'}), VaultAccess.fromJson);

  // --- feed
  Future<List<FeedItem>> feed({String state = 'open'}) async => _l(await _req('GET', '/feed', query: {'state': state}), FeedItem.fromJson);
  Future<List<FeedItem>> purrs() async => _l(await _req('GET', '/feed', query: {'kind': 'purr'}), FeedItem.fromJson);
  Future<void> answerFeed(String id, String answer, {List<String> attachments = const []}) =>
      _req('POST', '/feed/$id/answer', body: {'answer': answer, if (attachments.isNotEmpty) 'attachments': attachments});
  Future<void> dismissFeed(String id) => _req('POST', '/feed/$id/dismiss');

  // --- misc
  Future<Uint8List> attachment(String id) async {
    final r = await _dio.get<List<int>>('/attachments/$id', options: Options(responseType: ResponseType.bytes));
    return Uint8List.fromList(r.data ?? const []);
  }

  Future<List<SearchHit>> search(String q) async => _l(await _req('GET', '/search', query: {'q': q}), SearchHit.fromJson);
  Future<List<Command>> commands({String? agent}) async => _l(await _req('GET', '/commands', query: {'agent': ?agent}), Command.fromJson);
}
