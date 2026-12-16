// Hand-written models mirroring docs/api.md. All keys are snake_case.
typedef Json = Map<String, dynamic>;

String _s(dynamic v, [String d = '']) => v == null ? d : v.toString();
int _i(dynamic v, [int d = 0]) => v is num ? v.toInt() : (int.tryParse(_s(v)) ?? d);
double _d(dynamic v, [double d = 0]) => v is num ? v.toDouble() : (double.tryParse(_s(v)) ?? d);
List<T> _list<T>(dynamic v, T Function(Json) f) =>
    v is List ? v.whereType<Map>().map((e) => f(Map<String, dynamic>.from(e))).toList() : <T>[];
List<String> _strs(dynamic v) => v is List ? v.map((e) => e.toString()).toList() : <String>[];
Json _map(dynamic v) => v is Map ? Map<String, dynamic>.from(v) : <String, dynamic>{};

class NodeCaps {
  final String os, arch, dockerMode;
  final bool inContainer, git, gh, browser;
  const NodeCaps({this.os = '', this.arch = '', this.dockerMode = 'none', this.inContainer = false, this.git = false, this.gh = false, this.browser = false});
  factory NodeCaps.fromJson(Json j) => NodeCaps(
        os: _s(j['os']),
        arch: _s(j['arch']),
        dockerMode: _s(_map(j['docker'])['mode'], 'none'),
        inContainer: j['in_container'] == true,
        git: j['git'] == true,
        gh: j['gh'] == true,
        browser: j['browser'] == true,
      );
}

class MNode {
  final String id, name, url, status;
  final bool isSelf;
  final NodeCaps caps;
  final int lastSeenAt;
  const MNode({required this.id, required this.name, this.url = '', this.status = 'offline', this.isSelf = false, this.caps = const NodeCaps(), this.lastSeenAt = 0});
  bool get online => status == 'online';
  factory MNode.fromJson(Json j) => MNode(
        id: _s(j['id']),
        name: _s(j['name']),
        url: _s(j['url']),
        status: _s(j['status'], 'offline'),
        isSelf: j['is_self'] == true,
        caps: NodeCaps.fromJson(_map(j['capabilities'])),
        lastSeenAt: _i(j['last_seen_at']),
      );
}

class AccountNode {
  final String nodeId, nodeName, status;
  const AccountNode(this.nodeId, this.nodeName, this.status);
  factory AccountNode.fromJson(Json j) => AccountNode(_s(j['node_id']), _s(j['node_name']), _s(j['status']));
}

class Account {
  final String id, provider, protocol, label, command, credentialKind;
  final List<AccountNode> nodes;
  const Account({required this.id, required this.provider, this.protocol = '', required this.label, this.command = '', this.credentialKind = 'token', this.nodes = const []});
  factory Account.fromJson(Json j) => Account(
        id: _s(j['id']),
        provider: _s(j['provider']),
        protocol: _s(j['protocol']),
        label: _s(j['label']),
        command: _s(j['command']),
        credentialKind: _s(j['credential_kind'], 'token'),
        nodes: _list(j['nodes'], AccountNode.fromJson),
      );
}

class LoginMethod {
  final String id, name, description;
  final bool isDefault;
  const LoginMethod({required this.id, this.name = '', this.description = '', this.isDefault = false});
  factory LoginMethod.fromJson(Json j) => LoginMethod(id: _s(j['id']), name: _s(j['name'], _s(j['id'])), description: _s(j['description']), isDefault: j['default'] == true);
}

class ModelOption {
  /// Empty id = the provider default.
  final String id, name;
  const ModelOption(this.id, this.name);
  factory ModelOption.fromJson(Json j) => ModelOption(_s(j['id']), _s(j['name'], _s(j['id'])));
}

class ProviderInfo {
  final String id, name, description, cliPath, installHint;
  final bool dev, installed;
  final List<LoginMethod> methods;
  final List<ModelOption> models, efforts, contexts;
  /// kind ('agent' | 'purrvisor') -> {model, effort, context_size}
  final Map<String, Map<String, String>> defaults;
  const ProviderInfo({required this.id, this.name = '', this.description = '', this.dev = false, this.installed = true, this.cliPath = '', this.installHint = '', this.methods = const [], this.models = const [], this.efforts = const [], this.contexts = const [], this.defaults = const {}});
  factory ProviderInfo.fromJson(Json j) => ProviderInfo(
        id: _s(j['id']),
        name: _s(j['name'], _s(j['id'])),
        description: _s(j['description']),
        dev: j['dev'] == true,
        installed: j['installed'] != false,
        cliPath: _s(j['cli_path']),
        installHint: _s(j['install_hint']),
        methods: _list(j['methods'], LoginMethod.fromJson),
        models: _list(j['models'], ModelOption.fromJson),
        efforts: _list(j['efforts'], ModelOption.fromJson),
        contexts: _list(j['contexts'], ModelOption.fromJson),
        defaults: {
          for (final e in _map(j['defaults']).entries) e.key: {for (final f in _map(e.value).entries) f.key: _s(f.value)}
        },
      );

  LoginMethod? get defaultMethod => methods.isEmpty ? null : (methods.where((m) => m.isDefault).firstOrNull ?? methods.first);
  /// Default for [kind] and [field] (model | effort | context_size); empty when unset.
  String defaultFor(String kind, String field) => defaults[kind]?[field] ?? '';
  List<LoginMethod> get otherMethods => methods.where((m) => m != defaultMethod).toList();
}

class LoginAction {
  /// open_url | device_code | paste_code | install
  final String type, url, code, prompt, hint;
  final bool paste;
  const LoginAction({required this.type, this.url = '', this.code = '', this.prompt = '', this.hint = '', this.paste = false});
  factory LoginAction.fromJson(Json j) => LoginAction(
        type: _s(j['type']),
        url: _s(j['url']),
        code: _s(j['code']),
        prompt: _s(j['prompt']),
        hint: _s(j['hint']),
        paste: j['paste'] == true || _s(j['type']) == 'paste_code',
      );
}

class Login {
  final String id, provider, method, label, accountId, state, step, message, error, ws;
  final LoginAction? action;
  const Login({required this.id, this.provider = '', this.method = '', this.label = '', this.accountId = '', this.state = 'starting', this.step = '', this.message = '', this.error = '', this.ws = '', this.action});
  factory Login.fromJson(Json j) => Login(
        id: _s(j['id']),
        provider: _s(j['provider']),
        method: _s(j['method']),
        label: _s(j['label']),
        accountId: _s(j['account_id']),
        state: _s(j['state'], 'starting'),
        step: _s(j['step']),
        message: _s(j['message']),
        error: _s(j['error']),
        ws: _s(j['ws']),
        action: j['action'] is Map ? LoginAction.fromJson(_map(j['action'])) : null,
      );
  bool get terminal => state == 'done' || state == 'failed' || state == 'cancelled';
}

class Replica {
  final String nodeId, nodeName;
  final int syncedAt;
  const Replica(this.nodeId, this.nodeName, this.syncedAt);
  factory Replica.fromJson(Json j) => Replica(_s(j['node_id']), _s(j['node_name']), _i(j['synced_at']));
}

class Project {
  final String id, name, upstreamKind, upstreamUrl, defaultBranch, context;
  final Json settings;
  final int agentCount;
  final List<Replica> replicas;
  const Project({required this.id, required this.name, this.upstreamKind = 'none', this.upstreamUrl = '', this.defaultBranch = 'main', this.context = '', this.settings = const {}, this.agentCount = 0, this.replicas = const []});
  factory Project.fromJson(Json j) => Project(
        id: _s(j['id']),
        name: _s(j['name']),
        upstreamKind: _s(j['upstream_kind'], 'none'),
        upstreamUrl: _s(j['upstream_url']),
        defaultBranch: _s(j['default_branch'], 'main'),
        context: _s(j['context']),
        settings: _map(j['settings']),
        agentCount: _i(j['agent_count']),
        replicas: _list(j['replicas'], Replica.fromJson),
      );
}

class Changes {
  final int files, added, removed;
  const Changes([this.files = 0, this.added = 0, this.removed = 0]);
  factory Changes.fromJson(Json j) => Changes(_i(j['files']), _i(j['added']), _i(j['removed']));
}

class Agent {
  final String id, name, kind, avatarSeed, projectId, parentId, parentName, nodeId, nodeName, accountId, accountLabel, status, statusText, branch, worktreePath, context;
  final List<String> projectIds;
  /// False when the cat's provider cannot take images; true when the backend does not say (older backends).
  final bool supportsImages;
  final Json settings;
  final Changes changes;
  final int tasksRunning, createdAt;
  /// Tokens of the cat's last model call (its context size); 0 = unknown.
  final int contextTokens;
  /// AI credits of the cat's recorded turns (last 90 days; Copilot only); null when no turn reported credits.
  final double? creditsTotal;
  /// The model's context window in tokens; 0 = unknown (clients assume [kContextWindowTokens]).
  final int contextWindow;
  const Agent({required this.id, required this.name, this.kind = 'agent', String? avatarSeed, this.projectId = '', this.projectIds = const [], this.parentId = '', this.parentName = '', this.supportsImages = true, this.nodeId = '', this.nodeName = '', this.accountId = '', this.accountLabel = '', this.status = 'idle', this.statusText = '', this.branch = '', this.worktreePath = '', this.context = '', this.settings = const {}, this.changes = const Changes(), this.tasksRunning = 0, this.createdAt = 0, this.contextTokens = 0, this.creditsTotal, this.contextWindow = 0})
      : avatarSeed = avatarSeed ?? id;
  bool get isPurrvisor => kind == 'purrvisor';
  /// Started without a project: works in a scratch dir and can attach to any project later.
  bool get isScratch => !isPurrvisor && settings['cwd'] == 'scratch';
  String get model => (settings['model'] ?? '').toString();
  String get effort => (settings['effort'] ?? '').toString();
  String get contextSize => (settings['context_size'] ?? '').toString();
  /// Allow-list chosen when a Purrvisor spawned this kitten (null = not set; then [disabledToys] or the Toybox defaults apply).
  Set<String>? get enabledToys => settings['enabled_toys'] is List ? _strs(settings['enabled_toys']).toSet() : null;
  Set<String>? get disabledToys => settings['disabled_toys'] is List ? _strs(settings['disabled_toys']).toSet() : null;
  factory Agent.fromJson(Json j) => Agent(
        id: _s(j['id']),
        name: _s(j['name']),
        kind: _s(j['kind'], 'agent'),
        avatarSeed: _s(j['avatar_seed']).isEmpty ? _s(j['id']) : _s(j['avatar_seed']),
        projectId: _s(j['project_id']),
        projectIds: _strs(j['project_ids']),
        parentId: _s(j['parent_id']),
        parentName: _s(j['parent_name']),
        supportsImages: j['supports_images'] != false,
        nodeId: _s(j['node_id']),
        nodeName: _s(j['node_name']),
        accountId: _s(j['account_id']),
        accountLabel: _s(j['account_label']),
        status: _s(j['status'], 'idle'),
        statusText: _s(j['status_text']),
        branch: _s(j['branch']),
        worktreePath: _s(j['worktree_path']),
        context: _s(j['context']),
        settings: _map(j['settings']),
        changes: Changes.fromJson(_map(j['changes'])),
        tasksRunning: _i(j['tasks_running']),
        createdAt: _i(j['created_at']),
        contextTokens: _i(j['context_tokens']),
        creditsTotal: j['credits_total'] is num ? (j['credits_total'] as num).toDouble() : null,
        contextWindow: _i(j['context_window']),
      );
}

class ContentPart {
  final String type, text, name, attachmentId;
  final Json input;
  const ContentPart({required this.type, this.text = '', this.name = '', this.attachmentId = '', this.input = const {}});
  factory ContentPart.fromJson(Json j) => ContentPart(
        type: _s(j['type'], 'text'),
        text: _s(j['text']),
        name: _s(j['name']),
        attachmentId: _s(j['attachment_id']),
        input: _map(j['input']),
      );
}

/// A cat as named in a message (resolved by the backend at read time, also for ended cats).
class CatRef {
  final String id, name, avatarSeed, kind;
  const CatRef({required this.id, this.name = '', String? avatarSeed, this.kind = 'agent'}) : avatarSeed = avatarSeed ?? id;
  bool get isPurrvisor => kind == 'purrvisor';
  static CatRef? maybe(dynamic v) => v is Map && _s(v['id']).isNotEmpty ? CatRef.fromJson(Map<String, dynamic>.from(v)) : null;
  factory CatRef.fromJson(Json j) => CatRef(id: _s(j['id']), name: _s(j['name']), avatarSeed: _s(j['avatar_seed']).isEmpty ? _s(j['id']) : _s(j['avatar_seed']), kind: _s(j['kind'], 'agent'));
}

/// One cat-to-cat message (docs/messaging.md).
class CatMessage {
  final String id, kind, text, replyTo, chatMessageId;
  final CatRef from, to;
  /// Cats that see a copy (their supervising Purrvisor), not the recipient.
  final List<CatRef> cc;
  final int createdAt;
  const CatMessage({required this.id, required this.from, required this.to, this.cc = const [], this.kind = 'prompt', this.text = '', this.replyTo = '', this.chatMessageId = '', this.createdAt = 0});
  /// The other end, seen from [agentId].
  CatRef counterpart(String agentId) => from.id == agentId ? to : from;
  bool outgoing(String agentId) => from.id == agentId;
  /// [agentId] only sees this as a supervisor's copy: it is in cc and neither sender nor recipient.
  bool isCopyFor(String agentId) => from.id != agentId && to.id != agentId && cc.any((c) => c.id == agentId);
  /// Every cat on this message except [agentId] (both ends of a copy, the counterpart of a direct message).
  List<CatRef> others(String agentId) => isCopyFor(agentId) ? [from, to] : [counterpart(agentId)];
  factory CatMessage.fromJson(Json j) => CatMessage(
        id: _s(j['id']),
        from: CatRef.maybe(j['from']) ?? const CatRef(id: ''),
        to: CatRef.maybe(j['to']) ?? const CatRef(id: ''),
        cc: j['cc'] is List ? (j['cc'] as List).map(CatRef.maybe).whereType<CatRef>().toList() : const [],
        kind: _s(j['kind'], 'prompt'),
        text: _s(j['text']),
        replyTo: _s(j['reply_to']),
        chatMessageId: _s(j['chat_message_id']),
        createdAt: _i(j['created_at']),
      );
}

class CatMessagePage {
  final List<CatMessage> items; // newest first, as the API sends them
  final bool hasMore;
  const CatMessagePage(this.items, this.hasMore);
}

class Message {
  final String id, sessionId, agentId, role;
  final int seq, createdAt;
  final List<ContentPart> content;
  /// The cat that wrote this, when it was not the user or the model itself (absent on older backends).
  final CatRef? from;
  /// Set on a `usage` row: the tokens of the cat's turn that ends here.
  final TurnUsage? usage;
  const Message({required this.id, this.sessionId = '', this.agentId = '', this.seq = 0, required this.role, this.content = const [], this.createdAt = 0, this.from, this.usage});
  String get plainText => content.where((c) => c.type == 'text' || c.type == 'tool_result').map((c) => c.text).join('\n');
  factory Message.fromJson(Json j) => Message(
        id: _s(j['id']),
        sessionId: _s(j['session_id']),
        agentId: _s(j['agent_id']),
        seq: _i(j['seq']),
        role: _s(j['role'], 'assistant'),
        content: _list(j['content'], ContentPart.fromJson),
        createdAt: _i(j['created_at']),
        from: CatRef.maybe(j['from']),
        usage: _s(j['role']) == 'usage' ? TurnUsage.fromContent(j['content']) : null,
      );
}

/// Token use of one cat turn (the `usage` block of a `usage` transcript row). Copilot turns carry [credits] instead of tokens.
class TurnUsage {
  final int input, output, cacheRead, cacheWrite, context;
  final String model;
  /// AI credits of the turn (Copilot); null for other providers and when Copilot's figure is unknown.
  final double? credits;
  const TurnUsage({this.input = 0, this.output = 0, this.cacheRead = 0, this.cacheWrite = 0, this.context = 0, this.model = '', this.credits});
  /// Tokens the turn is charged for: input, cache writes and output (cache reads are left out).
  int get billed => input + cacheWrite + output;
  /// Whether any token count was reported.
  bool get hasTokens => input + output + cacheRead + cacheWrite > 0;
  /// The usage block in a row's content, or null when there is none.
  static TurnUsage? fromContent(dynamic content) {
    if (content is! List) return null;
    for (final b in content) {
      if (b is Map && b['type'] == 'usage') {
        return TurnUsage(
          input: _i(b['input']),
          output: _i(b['output']),
          cacheRead: _i(b['cache_read']),
          cacheWrite: _i(b['cache_write']),
          context: _i(b['context']),
          model: _s(b['model']),
          credits: b['credits'] is num ? (b['credits'] as num).toDouble() : null,
        );
      }
    }
    return null;
  }
}

/// One page of the transcript (`GET /agents/{id}/messages` with `limit`): [hasMoreBefore] is the
/// `X-Has-More-Before` header, whether messages older than the first one exist.
class MessagePage {
  final List<Message> items;
  final bool hasMoreBefore;
  const MessagePage(this.items, {this.hasMoreBefore = false});
}

/// The local model (Ollama) as the setup endpoint describes it (docs/local-models.md, "Adding it").
class LocalSetup {
  final bool found;
  final String path, installHint, state;
  final List<LocalInstalled> models;
  final List<LocalSuggestion> suggested;
  const LocalSetup({this.found = false, this.path = '', this.installHint = 'brew install ollama', this.state = 'stopped', this.models = const [], this.suggested = const []});
  factory LocalSetup.fromJson(Json j) {
    final b = _map(j['binary']);
    return LocalSetup(
      found: b['found'] == true,
      path: _s(b['path']),
      installHint: _s(b['install_hint'], 'brew install ollama'),
      state: _s(j['state'], 'stopped'),
      models: _list(j['models'], LocalInstalled.fromJson),
      suggested: _list(j['suggested'], LocalSuggestion.fromJson),
    );
  }
}

class LocalInstalled {
  final String name;
  final int sizeBytes;
  final bool installed;
  const LocalInstalled({required this.name, this.sizeBytes = 0, this.installed = true});
  factory LocalInstalled.fromJson(Json j) => LocalInstalled(name: _s(j['name']), sizeBytes: _i(j['size_bytes']), installed: j['installed'] != false);
}

class LocalSuggestion {
  final String name, note;
  final double sizeGb;
  final bool installed;
  const LocalSuggestion({required this.name, this.sizeGb = 0, this.note = '', this.installed = false});
  factory LocalSuggestion.fromJson(Json j) => LocalSuggestion(name: _s(j['name']), sizeGb: _d(j['size_gb']), note: _s(j['note']), installed: j['installed'] == true);
}

/// `GET /local-model`: state of the server for the account that holds it (accountId null: no local-llm account).
class LocalModelStatus {
  final String accountId, state, model, error;
  final bool startedByUs;
  final int idleStopInSecs;
  const LocalModelStatus({this.accountId = '', this.state = 'stopped', this.model = '', this.error = '', this.startedByUs = false, this.idleStopInSecs = 0});
  factory LocalModelStatus.fromJson(Json j) => LocalModelStatus(
        accountId: _s(j['account_id']),
        state: _s(j['state'], 'stopped'),
        model: _s(j['model']),
        error: _s(j['error']),
        startedByUs: j['started_by_us'] == true,
        idleStopInSecs: _i(j['idle_stop_in_secs']),
      );
}

/// WS `local_model.pull` payload.
class LocalPullEvent {
  final String model, state, error;
  final int completed, total;
  const LocalPullEvent({required this.model, required this.state, this.completed = 0, this.total = 0, this.error = ''});
  factory LocalPullEvent.fromJson(Json j) => LocalPullEvent(model: _s(j['model']), state: _s(j['state']), completed: _i(j['completed']), total: _i(j['total']), error: _s(j['error']));
}

class MergeResult {
  final bool merged, nothingToMerge;
  const MergeResult({this.merged = true, this.nothingToMerge = false});
  /// Tolerates older backends: `{merged: true}`, an empty body, or `{merged:false, nothing_to_merge:true}`.
  factory MergeResult.fromBody(dynamic r) {
    final m = r is Map ? r : const {};
    final nothing = m['nothing_to_merge'] == true;
    return MergeResult(merged: !nothing && m['merged'] != false, nothingToMerge: nothing);
  }
}

class FeedItem {
  final String id, agentId, agentName, avatarSeed, kind, title, body, diffRef, state, answer;
  final List<String> options, attachments;
  final int createdAt;
  const FeedItem({required this.id, this.agentId = '', this.agentName = '', this.avatarSeed = '', this.kind = 'message', this.title = '', this.body = '', this.options = const [], this.diffRef = '', this.attachments = const [], this.state = 'open', this.answer = '', this.createdAt = 0});
  factory FeedItem.fromJson(Json j) => FeedItem(
        id: _s(j['id']),
        agentId: _s(j['agent_id']),
        agentName: _s(j['agent_name']),
        avatarSeed: _s(j['avatar_seed']).isEmpty ? _s(j['agent_id']) : _s(j['avatar_seed']),
        kind: _s(j['kind'], 'message'),
        title: _s(j['title']),
        body: _s(j['body']),
        options: _strs(j['options']),
        diffRef: _s(j['diff_ref']),
        attachments: _strs(j['attachments']),
        state: _s(j['state'], 'open'),
        answer: _s(j['answer']),
        createdAt: _i(j['created_at']),
      );
}

class CanvasItem {
  final String id, projectId, type;
  final double x, y, w, h;
  final int z;
  final Json data;
  const CanvasItem({required this.id, this.projectId = '', required this.type, this.x = 0, this.y = 0, this.w = 260, this.h = 160, this.z = 0, this.data = const {}});
  CanvasItem copyWith({double? x, double? y, double? w, double? h, Json? data}) =>
      CanvasItem(id: id, projectId: projectId, type: type, x: x ?? this.x, y: y ?? this.y, w: w ?? this.w, h: h ?? this.h, z: z, data: data ?? this.data);
  factory CanvasItem.fromJson(Json j) => CanvasItem(
        id: _s(j['id']),
        projectId: _s(j['project_id']),
        type: _s(j['type'], 'note'),
        x: _d(j['x']),
        y: _d(j['y']),
        w: _d(j['w'], 260),
        h: _d(j['h'], 160),
        z: _i(j['z']),
        data: _map(j['data']),
      );
}

class CanvasEdge {
  final String id, projectId, from, to, label;
  const CanvasEdge({required this.id, this.projectId = '', required this.from, required this.to, this.label = ''});
  factory CanvasEdge.fromJson(Json j) => CanvasEdge(id: _s(j['id']), projectId: _s(j['project_id']), from: _s(j['from_item']), to: _s(j['to_item']), label: _s(j['label']));
}

class CanvasData {
  final List<CanvasItem> items;
  final List<CanvasEdge> edges;
  const CanvasData(this.items, this.edges);
  factory CanvasData.fromJson(Json j) => CanvasData(_list(j['items'], CanvasItem.fromJson), _list(j['edges'], CanvasEdge.fromJson));
}

class TaskInfo {
  final String id, agentId, name, command, cwd, state;
  final int? exitCode;
  final int startedAt, endedAt;
  const TaskInfo({required this.id, this.agentId = '', this.name = '', this.command = '', this.cwd = '', this.state = 'running', this.exitCode, this.startedAt = 0, this.endedAt = 0});
  bool get running => state == 'running';
  factory TaskInfo.fromJson(Json j) => TaskInfo(
        id: _s(j['id']),
        agentId: _s(j['agent_id']),
        name: _s(j['name']),
        command: _s(j['command']),
        cwd: _s(j['cwd']),
        state: _s(j['state'], 'running'),
        exitCode: j['exit_code'] == null ? null : _i(j['exit_code']),
        startedAt: _i(j['started_at']),
        endedAt: _i(j['ended_at']),
      );
}

class UsageWindow {
  final String window;
  final double used, quota, percent;
  final int resetsAt;
  const UsageWindow(this.window, this.used, this.quota, this.percent, this.resetsAt);
  factory UsageWindow.fromJson(Json j) {
    final used = _d(j['used']), quota = _d(j['quota']);
    final pct = j['percent'] != null ? _d(j['percent']) : (quota > 0 ? used / quota * 100 : 0.0);
    return UsageWindow(_s(j['window']), used, quota, pct, _i(j['resets_at']));
  }
}

class Usage {
  final String accountId, label, error;
  final List<UsageWindow> windows;
  const Usage(this.accountId, this.label, this.windows, {this.error = ''});
  factory Usage.fromJson(Json j) => Usage(_s(j['account_id']), _s(j['label']), _list(j['windows'], UsageWindow.fromJson), error: _s(j['error']));
}

/// An automation that activates ("boops") a cat. Today the only source is a schedule.
class Boop {
  final String id, name, agentId, agentName, avatarSeed, source, prompt, lastError;
  final Json config;
  final bool enabled;
  final int nextFireAt, lastFiredAt, fireCount;
  const Boop({required this.id, this.name = '', this.agentId = '', this.agentName = '', this.avatarSeed = '', this.source = 'schedule', this.prompt = '', this.lastError = '', this.config = const {}, this.enabled = true, this.nextFireAt = 0, this.lastFiredAt = 0, this.fireCount = 0});
  factory Boop.fromJson(Json j) => Boop(
        id: _s(j['id']),
        name: _s(j['name']),
        agentId: _s(j['agent_id']),
        agentName: _s(j['agent_name']),
        avatarSeed: _s(j['avatar_seed']).isEmpty ? _s(j['agent_id']) : _s(j['avatar_seed']),
        source: _s(j['source'], 'schedule'),
        prompt: _s(j['prompt']),
        lastError: _s(j['last_error']),
        config: _map(j['config']),
        enabled: j['enabled'] == true,
        nextFireAt: _i(j['next_fire_at']),
        lastFiredAt: _i(j['last_fired_at']),
        fireCount: _i(j['fire_count']),
      );

  /// Human summary of the boop's trigger ("Weekdays at 09:00", "Every time the node starts"). Unknown sources show their name.
  bool get isNodeStart => source == 'node_start';
  String get when {
    if (isNodeStart) return 'Every time the node starts';
    if (source != 'schedule') return source;
    final k = _s(config['kind']);
    final time = _s(config['time']);
    final days = [for (final d in (config['days'] is List ? config['days'] as List : const [])) _i(d)]..sort();
    const names = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
    String dayList() => days.map((d) => names[d % 7]).join(', ');
    switch (k) {
      case 'once':
        final t = DateTime.fromMillisecondsSinceEpoch(_i(config['at']));
        const mon = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
        return 'Once · ${mon[t.month - 1]} ${t.day}, ${t.hour.toString().padLeft(2, '0')}:${t.minute.toString().padLeft(2, '0')}';
      case 'interval':
        final m = _i(config['every_mins']);
        return m % 60 == 0 ? 'Every ${m ~/ 60} h' : 'Every $m min';
      case 'weekly':
        return 'Every ${dayList()} at $time';
      default:
        if (days.isEmpty || days.length == 7) return 'Every day at $time';
        if (days.join() == '12345') return 'Weekdays at $time';
        return '${dayList()} at $time';
    }
  }
}

/// A toy = one Meowstro MCP tool an agent can use.
class Toy {
  final String name, description, group;
  final bool purrvisorOnly, locked, builtin;
  final String providers; // for built-in toys: which providers have it
  const Toy({required this.name, this.description = '', this.group = 'Other', this.purrvisorOnly = false, this.locked = false, this.builtin = false, this.providers = ''});
  factory Toy.fromJson(Json j) => Toy(
      name: _s(j['name']), description: _s(j['description']), group: _s(j['group'], 'Other'), purrvisorOnly: j['purrvisor_only'] == true, locked: j['locked'] == true, builtin: j['builtin'] == true, providers: _s(j['providers']));
  /// Built-in toys carry "Label: description"; MCP toys show their tool name.
  String get title => builtin ? description.split(': ').first : name;
  String get blurb => builtin ? description.split(': ').skip(1).join(': ') : description;
}

class ToyCatalog {
  final List<Toy> toys;
  /// kind ('agent' | 'purrvisor') -> toys turned off by default
  final Map<String, Set<String>> disabled;
  const ToyCatalog(this.toys, this.disabled);
  factory ToyCatalog.fromJson(Json j) => ToyCatalog(_list(j['toys'], Toy.fromJson), {
        for (final e in _map(j['defaults']).entries) e.key: _strs(e.value).toSet(),
      });
  List<Toy> forKind(String kind) => [for (final t in toys) if (kind == 'purrvisor' || !t.purrvisorOnly) t];
}

class Command {
  final String name, args, description, scope, handler;
  const Command({required this.name, this.args = '', this.description = '', this.scope = 'both', this.handler = 'node'});
  String get bare => name.startsWith('/') ? name.substring(1) : name;
  factory Command.fromJson(Json j) => Command(name: _s(j['name']), args: _s(j['args']), description: _s(j['description']), scope: _s(j['scope'], 'both'), handler: _s(j['handler'], 'node'));
}

class SearchHit {
  final String kind, refId, title, snippet;
  const SearchHit(this.kind, this.refId, this.title, this.snippet);
  factory SearchHit.fromJson(Json j) => SearchHit(_s(j['kind']), _s(j['ref_id']), _s(j['title']), _s(j['snippet']));
}

class FileChange {
  final String path, status;
  final int added, removed;
  const FileChange(this.path, this.status, this.added, this.removed);
  factory FileChange.fromJson(Json j) => FileChange(_s(j['path']), _s(j['status']), _i(j['added']), _i(j['removed']));
}

class GithubRepo {
  final String name, url, description;
  const GithubRepo(this.name, this.url, this.description);
  /// The node lists repos as `owner/name` and clones GitHub projects from that same string, so it doubles as the URL.
  factory GithubRepo.fromJson(Json j) {
    final name = _s(j['name'] ?? j['full_name'] ?? j['nameWithOwner']);
    final url = _s(j['url'] ?? j['clone_url'] ?? j['html_url']);
    return GithubRepo(name, url.isEmpty ? name : url, _s(j['description']));
  }
}

/// Frame from WS /ws/events.
class ApiEvent {
  final String id;
  final int at;
  final String type, agentId, projectId;
  final Json payload;
  const ApiEvent({required this.id, this.at = 0, required this.type, this.agentId = '', this.projectId = '', this.payload = const {}});
  factory ApiEvent.fromJson(Json j) => ApiEvent(
        id: _s(j['id']),
        at: _i(j['at']),
        type: _s(j['type']),
        agentId: _s(j['agent_id']),
        projectId: _s(j['project_id']),
        payload: _map(j['payload']),
      );
}


/// One entry of `GET /projects/{id}/tree`.
class TreeEntry {
  final String name, path, type; // type: dir | file | symlink | submodule
  final int size;
  const TreeEntry(this.name, this.path, this.type, this.size);
  bool get isDir => type == 'dir';
  factory TreeEntry.fromJson(Json j) => TreeEntry('${j['name'] ?? ''}', '${j['path'] ?? ''}', '${j['type'] ?? 'file'}', (j['size'] as num?)?.toInt() ?? 0);
}

/// `GET /projects/{id}/file`.
class ProjectFile {
  final String path, content;
  final int size;
  final bool binary, truncated;
  const ProjectFile(this.path, this.content, this.size, this.binary, this.truncated);
  factory ProjectFile.fromJson(Json j) =>
      ProjectFile('${j['path'] ?? ''}', '${j['content'] ?? ''}', (j['size'] as num?)?.toInt() ?? 0, j['binary'] == true, j['truncated'] == true);
}

class GitRef {
  final String name, type; // type: branch | tag
  const GitRef(this.name, this.type);
}

class GitCommit {
  final String id, short, author, subject;
  final List<String> parents;
  final int time; // unix ms
  final List<GitRef> refs;
  const GitCommit(this.id, this.short, this.parents, this.author, this.time, this.subject, this.refs);
  factory GitCommit.fromJson(Json j) => GitCommit(
        '${j['id'] ?? ''}',
        '${j['short'] ?? ''}',
        [for (final p in (j['parents'] as List? ?? const [])) '$p'],
        '${j['author'] ?? ''}',
        (j['time'] as num?)?.toInt() ?? 0,
        '${j['subject'] ?? ''}',
        [for (final r in (j['refs'] as List? ?? const [])) if (r is Map) GitRef('${r['name'] ?? ''}', '${r['type'] ?? 'branch'}')],
      );
}

/// `GET /projects/{id}/git/graph`: commits newest first, parents always after their children.
class GitGraph {
  final String defaultBranch, head;
  final List<GitCommit> commits;
  const GitGraph(this.defaultBranch, this.head, this.commits);
  factory GitGraph.fromJson(Json j) => GitGraph('${j['default_branch'] ?? ''}', '${j['head'] ?? ''}',
      [for (final c in (j['commits'] as List? ?? const [])) if (c is Map) GitCommit.fromJson(Map<String, dynamic>.from(c))]);
}


class BranchInfo {
  final String name, sha;
  final int time;
  final bool isDefault;
  const BranchInfo(this.name, this.sha, this.time, this.isDefault);
}

/// `GET /projects/{id}/git/refs`: every branch (default first) and tag.
class GitRefs {
  final String defaultBranch, head;
  final List<BranchInfo> branches, tags;
  const GitRefs(this.defaultBranch, this.head, this.branches, this.tags);
  factory GitRefs.fromJson(Json j) {
    List<BranchInfo> l(dynamic d) => [
          for (final e in (d as List? ?? const []))
            if (e is Map) BranchInfo('${e['name'] ?? ''}', '${e['sha'] ?? ''}', (e['time'] as num?)?.toInt() ?? 0, e['default'] == true)
        ];
    return GitRefs('${j['default_branch'] ?? ''}', '${j['head'] ?? ''}', l(j['branches']), l(j['tags']));
  }
}

class CommitFile {
  final String path, status; // A | M | D | T
  final int added, removed;
  final bool binary;
  const CommitFile(this.path, this.status, this.added, this.removed, this.binary);
}

/// `GET /projects/{id}/git/commits/{sha}`.
class CommitDetail {
  final String id, short, author, subject, body;
  final List<String> parents;
  final int time;
  final List<CommitFile> files;
  const CommitDetail(this.id, this.short, this.parents, this.author, this.time, this.subject, this.body, this.files);
  factory CommitDetail.fromJson(Json j) => CommitDetail(
        '${j['id'] ?? ''}',
        '${j['short'] ?? ''}',
        [for (final p in (j['parents'] as List? ?? const [])) '$p'],
        '${j['author'] ?? ''}',
        (j['time'] as num?)?.toInt() ?? 0,
        '${j['subject'] ?? ''}',
        '${j['body'] ?? ''}',
        [
          for (final f in (j['files'] as List? ?? const []))
            if (f is Map) CommitFile('${f['path'] ?? ''}', '${f['status'] ?? 'M'}', (f['added'] as num?)?.toInt() ?? 0, (f['removed'] as num?)?.toInt() ?? 0, f['binary'] == true)
        ],
      );
}

class CommitDiff {
  final String path, unified;
  final bool truncated;
  const CommitDiff(this.path, this.unified, this.truncated);
  factory CommitDiff.fromJson(Json j) => CommitDiff('${j['path'] ?? ''}', '${j['unified'] ?? ''}', j['truncated'] == true);
}

class ProjectHit {
  final String path, text;
  final int line; // 0 for a file-name hit
  const ProjectHit(this.path, {this.line = 0, this.text = ''});
}

class ProjectSearchResult {
  final List<ProjectHit> results;
  final bool truncated;
  const ProjectSearchResult(this.results, this.truncated);
  factory ProjectSearchResult.fromJson(Json j) => ProjectSearchResult([
        for (final e in (j['results'] as List? ?? const []))
          if (e is Map) ProjectHit('${e['path'] ?? ''}', line: (e['line'] as num?)?.toInt() ?? 0, text: '${e['text'] ?? ''}')
      ], j['truncated'] == true);
}

/// How often one MCP tool was called in the window of `GET /stats/tools`.
class ToolStat {
  final String name;
  final int calls, cats, avgResultChars, maxResultChars, lastUsed;
  /// Verbosity in UTF-8 bytes: the call's input JSON and the paired result text.
  final int totalInputBytes, avgInputBytes, maxInputBytes, totalResultBytes, avgResultBytes, maxResultBytes;
  /// Whether the toy is on for the cat (only sent when the request names one cat); null = not said.
  final bool? enabled;
  const ToolStat({
    required this.name,
    this.calls = 0,
    this.cats = 0,
    this.avgResultChars = 0,
    this.maxResultChars = 0,
    this.lastUsed = 0,
    this.totalInputBytes = 0,
    this.avgInputBytes = 0,
    this.maxInputBytes = 0,
    this.totalResultBytes = 0,
    this.avgResultBytes = 0,
    this.maxResultBytes = 0,
    this.enabled,
  });
  factory ToolStat.fromJson(Json j) => ToolStat(
        name: _s(j['name']),
        calls: _i(j['calls']),
        cats: _i(j['cats']),
        avgResultChars: _i(j['avg_result_chars']),
        maxResultChars: _i(j['max_result_chars']),
        lastUsed: _i(j['last_used']),
        totalInputBytes: _i(j['total_input_bytes']),
        avgInputBytes: _i(j['avg_input_bytes']),
        maxInputBytes: _i(j['max_input_bytes']),
        totalResultBytes: _i(j['total_result_bytes']),
        avgResultBytes: _i(j['avg_result_bytes']),
        maxResultBytes: _i(j['max_result_bytes']),
        enabled: j['enabled'] is bool ? j['enabled'] as bool : null,
      );
}

/// Tool use over the last `days` days: the tools that were called, and the ones never called.
/// Sums over the listed tools of `GET /stats/tools`.
class ToolTotals {
  final int calls, inputBytes, resultBytes;
  const ToolTotals({this.calls = 0, this.inputBytes = 0, this.resultBytes = 0});
  factory ToolTotals.fromJson(Json j) => ToolTotals(calls: _i(j['calls']), inputBytes: _i(j['input_bytes']), resultBytes: _i(j['result_bytes']));
}

class ToolStats {
  final int days;
  final List<ToolStat> tools;
  final ToolTotals totals;
  /// The `sort` the server applied (only when one was asked for).
  final String sort;
  final List<String> neverCalled;
  /// Toys enabled for the cat (one-cat requests) that it did not call in the window.
  final List<String> enabledUnused;
  const ToolStats({this.days = 0, this.tools = const [], this.totals = const ToolTotals(), this.sort = '', this.neverCalled = const [], this.enabledUnused = const []});
  factory ToolStats.fromJson(Json j) => ToolStats(
        days: _i(j['days']),
        tools: _list(j['tools'], ToolStat.fromJson),
        totals: j['totals'] is Map ? ToolTotals.fromJson(Map<String, dynamic>.from(j['totals'] as Map)) : const ToolTotals(),
        sort: _s(j['sort']),
        neverCalled: _strs(j['never_called']),
        enabledUnused: _strs(j['enabled_unused']),
      );
}

/// One piece of a cat's context, in the order the provider receives it (`GET /agents/{id}/context`).
class ContextLayer {
  final String id, title, kind, source, delivery, text;
  final int bytes;
  final bool truncated;
  const ContextLayer({required this.id, required this.title, this.kind = 'node', this.source = '', this.delivery = '', this.text = '', this.bytes = 0, this.truncated = false});
  factory ContextLayer.fromJson(Json j) => ContextLayer(
        id: _s(j['id']),
        title: _s(j['title']),
        kind: _s(j['kind'], 'node'),
        source: _s(j['source']),
        delivery: _s(j['delivery']),
        text: _s(j['text']),
        bytes: _i(j['bytes']),
        truncated: j['truncated'] == true,
      );
}

/// What feeds a cat's context: the layers, their total size and the estimated token count.
class AgentContext {
  final List<ContextLayer> layers;
  final int totalBytes, estTokens;
  const AgentContext({this.layers = const [], this.totalBytes = 0, this.estTokens = 0});
  factory AgentContext.fromJson(Json j) => AgentContext(
        layers: _list(j['layers'], ContextLayer.fromJson),
        totalBytes: _i(j['total_bytes']),
        estTokens: _i(j['est_tokens']),
      );
}
