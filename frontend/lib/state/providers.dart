import 'dart:async';
import 'dart:typed_data';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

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
final purrsProvider = FutureProvider<List<FeedItem>>((ref) => ref.watch(apiProvider).purrs());
/// Purr ids the app has marked read this session, ahead of the server's answer (optimistic unread badge).
final purrsReadLocallyProvider = NotifierProvider<_IdSetNotifier, Set<String>>(_IdSetNotifier.new);
final usageProvider = FutureProvider<List<Usage>>((ref) => ref.watch(apiProvider).usage());
final providerInfosProvider = FutureProvider<List<ProviderInfo>>((ref) => ref.watch(apiProvider).providers());
/// This node's pairing key info `{enabled, key}`.
final pairingProvider = FutureProvider.autoDispose<Map<String, dynamic>>((ref) => ref.watch(apiProvider).pairing());
/// The node's general instructions text (saved value; reloads when the settings are opened again).
final generalContextProvider = FutureProvider.autoDispose<String>((ref) => ref.watch(apiProvider).generalContext());
final nodesProvider = FutureProvider<List<MNode>>((ref) => ref.watch(apiProvider).nodes());
final accountsProvider = FutureProvider<List<Account>>((ref) => ref.watch(apiProvider).accounts());
final commandsProvider = FutureProvider.autoDispose.family<List<Command>, String>((ref, agentId) => ref.watch(apiProvider).commands(agent: agentId));
final changesProvider = FutureProvider.autoDispose.family<List<FileChange>, String>((ref, id) => ref.watch(apiProvider).changes(id));
final tasksProvider = FutureProvider.autoDispose.family<List<TaskInfo>, String>((ref, id) => ref.watch(apiProvider).tasks(id));
/// Loaded when the Context tab opens (autoDispose: leaving the tab drops it); Refresh invalidates it.
final agentContextProvider = FutureProvider.autoDispose.family<AgentContext, String>((ref, id) => ref.watch(apiProvider).agentContext(id));
final attachmentProvider = FutureProvider.autoDispose.family<Uint8List, String>((ref, id) => ref.watch(apiProvider).attachment(id));

class DiffQuery {
  final String agentId, path;
  const DiffQuery(this.agentId, this.path);
  @override
  bool operator ==(Object other) => other is DiffQuery && other.agentId == agentId && other.path == path;
  @override
  int get hashCode => Object.hash(agentId, path);
}

final diffProvider = FutureProvider.autoDispose.family<String, DiffQuery>((ref, q) => ref.watch(apiProvider).diff(q.agentId, path: q.path));

// ---- selection ---------------------------------------------------------

enum AppView { empty, hairballs, purrs, boops, project, projectFiles, projectGit, agent, settings, projectSettings, newPurrvisor, addProject, spawn }

class Selection {
  final AppView view;
  final String id; // project / agent id
  final String feedId; // feed item that triggered the selection (for diff)
  final String diffPath;
  final bool forceDiff; // e.g. /diff typed in the composer
  const Selection(this.view, {this.id = '', this.feedId = '', this.diffPath = '', this.forceDiff = false});
}

/// Views that are remembered across restarts; forms and one-off screens (new Purrvisor, add project, spawn) are not.
const _restorable = {AppView.hairballs, AppView.purrs, AppView.boops, AppView.project, AppView.projectFiles, AppView.projectGit, AppView.agent, AppView.settings, AppView.projectSettings};
const _lastViewKey = 'last_view', _lastIdKey = 'last_id';

class SelectionNotifier extends Notifier<Selection> {
  bool _navigated = false;

  @override
  Selection build() {
    listenSelf((_, next) {
      if (_restorable.contains(next.view)) _save(next);
    });
    _restore();
    return const Selection(AppView.empty);
  }

  Future<void> _save(Selection s) async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(_lastViewKey, s.view.name);
    await prefs.setString(_lastIdKey, s.id);
  }

  /// Reopens where the user left off, once the first-run steps (account, project, Purrvisor) are done and the remembered
  /// project/agent still exists. Never overrides a choice the user has already made.
  Future<void> _restore() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      final view = AppView.values.where((v) => v.name == prefs.getString(_lastViewKey)).firstOrNull;
      final id = prefs.getString(_lastIdKey) ?? '';
      if (view == null || !_restorable.contains(view)) return;
      final accounts = await ref.read(accountsProvider.future);
      final projects = await ref.read(projectsProvider.future);
      final agents = await ref.read(agentsProvider.future);
      if (accounts.isEmpty || projects.isEmpty || !agents.any((a) => a.isPurrvisor)) return;
      final exists = switch (view) {
        AppView.project || AppView.projectFiles || AppView.projectGit || AppView.projectSettings => projects.any((p) => p.id == id),
        AppView.agent => agents.any((a) => a.id == id),
        _ => true,
      };
      if (!exists || _navigated || !ref.mounted) return;
      state = Selection(view, id: id);
    } catch (_) {
      // Remembering the last view is a convenience; the empty state is the fallback.
    }
  }

  void go(AppView v, {String id = '', String feedId = '', String diffPath = '', bool forceDiff = false}) {
    _navigated = true;
    state = Selection(v, id: id, feedId: feedId, diffPath: diffPath, forceDiff: forceDiff);
  }

  void setDiffPath(String p) => state = Selection(state.view, id: state.id, feedId: state.feedId, diffPath: p, forceDiff: state.forceDiff);
}

final selectionProvider = NotifierProvider<SelectionNotifier, Selection>(SelectionNotifier.new);

/// Drops a removed project from the app: the project and cat lists refetch, and if the project was open the
/// selection moves to another project (the first left) or to the empty state.
void forgetProject(WidgetRef ref, String id) {
  final sel = ref.read(selectionProvider);
  final remaining = (ref.read(projectsProvider).value ?? const <Project>[]).where((p) => p.id != id);
  ref.invalidate(projectsProvider);
  ref.invalidate(agentsProvider);
  final inProject = sel.view == AppView.project || sel.view == AppView.projectFiles || sel.view == AppView.projectGit || sel.view == AppView.projectSettings;
  if (sel.id != id || !inProject) return;
  final nav = ref.read(selectionProvider.notifier);
  if (remaining.isEmpty) {
    nav.go(AppView.empty);
  } else {
    nav.go(AppView.project, id: remaining.first.id);
  }
}

/// Agent id whose diff the right pane should show, or null (pane hidden).
final rightPaneAgentProvider = Provider<String?>((ref) {
  final sel = ref.watch(selectionProvider);
  final agents = ref.watch(agentsProvider).value ?? const <Agent>[];
  final feed = ref.watch(feedProvider).value ?? const <FeedItem>[];
  if (sel.feedId.isNotEmpty) {
    for (final f in feed) {
      if (f.id == sel.feedId && f.diffRef.isNotEmpty) return f.agentId;
    }
  }
  if (sel.view == AppView.agent && sel.forceDiff) return sel.id;
  if (sel.view == AppView.agent) {
    for (final a in agents) {
      if (a.id == sel.id && a.changes.files > 0) return a.id;
    }
  }
  return null;
});

// ---- messages ----------------------------------------------------------

class MessagesState {
  final List<Message> messages;
  final String streaming;
  /// Older messages exist before the first one loaded (`X-Has-More-Before`).
  final bool hasMoreBefore;
  /// A page of older messages is being fetched (the chat shows "Loading earlier messages").
  final bool loadingEarlier;
  const MessagesState(this.messages, [this.streaming = '', this.hasMoreBefore = false, this.loadingEarlier = false]);

  MessagesState copyWith({List<Message>? messages, String? streaming, bool? hasMoreBefore, bool? loadingEarlier}) => MessagesState(
        messages ?? this.messages,
        streaming ?? this.streaming,
        hasMoreBefore ?? this.hasMoreBefore,
        loadingEarlier ?? this.loadingEarlier,
      );
}

/// Messages per page: the first load and each page back.
const pageSize = 200;

/// How long an unwatched transcript stays in memory, so switching between cats stays instant.
const messagesGrace = Duration(seconds: 60);

class MessagesNotifier extends AsyncNotifier<MessagesState> {
  MessagesNotifier(this.agentId);
  final String agentId;
  StreamSubscription<ApiEvent>? _sub;

  @override
  Future<MessagesState> build() async {
    final api = ref.watch(apiProvider);
    _sub = ref.watch(eventStreamProvider).listen(_onEvent);
    Timer? grace;
    final link = ref.keepAlive();
    // keep the transcript for a while after the last listener goes; a new listener cancels the timer
    ref.onCancel(() => grace = Timer(messagesGrace, link.close));
    ref.onResume(() => grace?.cancel());
    ref.onDispose(() {
      grace?.cancel();
      _sub?.cancel();
    });
    final page = await api.messagePage(agentId, limit: pageSize);
    return MessagesState(page.items, '', page.hasMoreBefore);
  }

  /// Fetches the page just before the oldest loaded message and prepends it. No-op unless the server said there is more.
  Future<void> loadEarlier() async {
    final cur = state.value;
    if (cur == null || !cur.hasMoreBefore || cur.loadingEarlier || cur.messages.isEmpty) return;
    state = AsyncData(cur.copyWith(loadingEarlier: true));
    try {
      final page = await ref.read(apiProvider).messagePage(agentId, limit: pageSize, beforeSeq: cur.messages.first.seq);
      if (!ref.mounted) return;
      final now = state.value ?? cur;
      final ids = now.messages.map((m) => m.id).toSet();
      state = AsyncData(now.copyWith(
        messages: [...page.items.where((m) => !ids.contains(m.id)), ...now.messages],
        hasMoreBefore: page.hasMoreBefore,
        loadingEarlier: false,
      ));
    } catch (_) {
      if (ref.mounted) state = AsyncData((state.value ?? cur).copyWith(loadingEarlier: false));
    }
  }

  Future<void> _onEvent(ApiEvent e) async {
    if (e.agentId != agentId) return;
    final cur = state.value ?? const MessagesState([]);
    if (e.type == 'message.delta') {
      state = AsyncData(cur.copyWith(streaming: cur.streaming + (e.payload['text']?.toString() ?? '')));
    } else if (e.type == 'message.created') {
      final after = cur.messages.isEmpty ? 0 : cur.messages.last.seq;
      try {
        final fresh = await ref.read(apiProvider).messages(agentId, afterSeq: after);
        if (!ref.mounted) return;
        // read again: an older page may have been prepended while we waited
        final now = state.value ?? cur;
        final ids = now.messages.map((m) => m.id).toSet();
        final hasAssistant = fresh.any((m) => m.role == 'assistant');
        state = AsyncData(now.copyWith(
          messages: [...now.messages, ...fresh.where((m) => !ids.contains(m.id))],
          streaming: hasAssistant ? '' : now.streaming,
        ));
      } catch (_) {}
    }
  }

  Future<void> send(String text, {List<String> attachments = const []}) async {
    await ref.read(apiProvider).sendMessage(agentId, text, attachments: attachments);
    // Optimistic echo; server copy arrives via message.created (deduped by refetch of seq > last).
  }
}

final messagesProvider = AsyncNotifierProvider.autoDispose.family<MessagesNotifier, MessagesState, String>(MessagesNotifier.new);

// ---- canvas ------------------------------------------------------------

class CanvasNotifier extends AsyncNotifier<CanvasData> {
  CanvasNotifier(this.projectId);
  final String projectId;
  StreamSubscription<ApiEvent>? _sub;
  bool dragging = false;

  @override
  Future<CanvasData> build() async {
    final api = ref.watch(apiProvider);
    _sub = ref.watch(eventBusProvider).stream.listen((e) async {
      if (e.type == 'canvas.changed' && (e.projectId == projectId || e.projectId.isEmpty) && !dragging) {
        try {
          state = AsyncData(await ref.read(apiProvider).canvas(projectId));
        } catch (_) {}
      }
    });
    ref.onDispose(() => _sub?.cancel());
    return api.canvas(projectId);
  }

  CanvasData get _cur => state.value ?? const CanvasData([], []);

  void updateLocal(CanvasItem it) =>
      state = AsyncData(CanvasData([for (final i in _cur.items) i.id == it.id ? it : i], _cur.edges));

  Future<void> persist(CanvasItem it) async {
    try {
      await ref.read(apiProvider).patchCanvasItem(it.id, {'x': it.x, 'y': it.y, 'w': it.w, 'h': it.h, 'data': it.data});
    } catch (_) {}
  }

  Future<CanvasItem> add(String type, double x, double y, Json data, {double w = 260, double h = 170}) async {
    final it = await ref.read(apiProvider).addCanvasItem(projectId, {'type': type, 'x': x, 'y': y, 'w': w, 'h': h, 'data': data});
    state = AsyncData(CanvasData([..._cur.items, it], _cur.edges));
    return it;
  }

  Future<void> remove(String id) async {
    await ref.read(apiProvider).deleteCanvasItem(id);
    state = AsyncData(CanvasData(_cur.items.where((i) => i.id != id).toList(), _cur.edges.where((e) => e.from != id && e.to != id).toList()));
  }

  Future<void> connectItems(String a, String b) async {
    final e = await ref.read(apiProvider).addCanvasEdge(projectId, {'from_item': a, 'to_item': b, 'label': ''});
    state = AsyncData(CanvasData(_cur.items, [..._cur.edges, e]));
  }

  Future<void> removeEdge(String id) async {
    await ref.read(apiProvider).deleteCanvasEdge(id);
    state = AsyncData(CanvasData(_cur.items, _cur.edges.where((e) => e.id != id).toList()));
  }
}

final canvasProvider = AsyncNotifierProvider.family<CanvasNotifier, CanvasData, String>(CanvasNotifier.new);

/// Settings tab to show (index into the Settings tab bar); chips elsewhere set it before navigating.
class SettingsTabNotifier extends Notifier<int> {
  @override
  int build() => 0;
  void set(int v) => state = v;
}

final settingsTabProvider = NotifierProvider<SettingsTabNotifier, int>(SettingsTabNotifier.new);
const accountsTab = 0;
const catTreesTab = 2;

// ---- search ------------------------------------------------------------

final searchQueryProvider = NotifierProvider<_StringNotifier, String>(_StringNotifier.new);

class _IdSetNotifier extends Notifier<Set<String>> {
  @override
  Set<String> build() => {};
  void add(Iterable<String> ids) => state = {...state, ...ids};
  void remove(Iterable<String> ids) => state = state.difference(ids.toSet());
}

/// Marks purrs read: shows them read at once, then dismisses each on the server. Returns the ids that failed (they are
/// unmarked again). With [silent] false the first failure is thrown after the cleanup, for buttons that report errors.
Future<Set<String>> markPurrsRead(WidgetRef ref, Iterable<String> ids, {bool silent = true}) async {
  final list = ids.toList();
  if (list.isEmpty) return {};
  final api = ref.read(apiProvider);
  final local = ref.read(purrsReadLocallyProvider.notifier);
  local.add(list);
  final failed = <String>{};
  Object? firstError;
  for (final id in list) {
    try {
      await api.dismissFeed(id);
    } catch (e) {
      failed.add(id);
      firstError ??= e;
    }
  }
  local.remove(failed);
  if (!silent && firstError != null) throw firstError;
  return failed;
}

class _StringNotifier extends Notifier<String> {
  @override
  String build() => '';
  void set(String v) => state = v;
}

final searchResultsProvider = FutureProvider<List<SearchHit>>((ref) async {
  final q = ref.watch(searchQueryProvider).trim();
  if (q.isEmpty) return const [];
  await Future<void>.delayed(const Duration(milliseconds: 250)); // debounce (provider is re-created on change)
  if (ref.read(searchQueryProvider).trim() != q) return const [];
  return ref.read(apiProvider).search(q);
});


/// The ref (branch, tag or commit id) the Files tab of a project shows; '' = the default branch. Lives in a provider so it
/// survives switching tabs and lets the Git tab open the files at a commit.
class FilesRefNotifier extends Notifier<String> {
  FilesRefNotifier(this.projectId);
  final String projectId;
  @override
  String build() => '';
  void set(String ref) => state = ref;
}

final filesRefProvider = NotifierProvider.family<FilesRefNotifier, String, String>(FilesRefNotifier.new);
final gitRefsProvider = FutureProvider.autoDispose.family<GitRefs, String>((ref, id) => ref.watch(apiProvider).gitRefs(id));

/// Unsent composer text per cat (agent id). In memory: outlives the chat widget, so switching chats or views keeps each draft.
class DraftsNotifier extends Notifier<Map<String, String>> {
  @override
  Map<String, String> build() => const {};
  void set(String agentId, String text) {
    if ((state[agentId] ?? '') == text) return;
    final m = {...state};
    if (text.isEmpty) {
      m.remove(agentId);
    } else {
      m[agentId] = text;
    }
    state = m;
  }
}

final draftsProvider = NotifierProvider<DraftsNotifier, Map<String, String>>(DraftsNotifier.new);

// ---- cat-to-cat messages -----------------------------------------------------

/// Events of the live connection; a provider of its own so tests can feed it.
final eventStreamProvider = Provider<Stream<ApiEvent>>((ref) => ref.watch(eventBusProvider).stream);

enum AgentTab { chat, messages, tasks, stats, context, settings }

/// The selected tab of each cat screen, remembered while the app runs.
class AgentTabsNotifier extends Notifier<Map<String, AgentTab>> {
  @override
  Map<String, AgentTab> build() => const {};
  void set(String agentId, AgentTab t) => state = {...state, agentId: t};
}

final agentTabProvider = NotifierProvider<AgentTabsNotifier, Map<String, AgentTab>>(AgentTabsNotifier.new);

class CatMsgQuery {
  final String agentId, counterpart, kind;
  const CatMsgQuery(this.agentId, {this.counterpart = '', this.kind = ''});
  @override
  bool operator ==(Object other) => other is CatMsgQuery && other.agentId == agentId && other.counterpart == counterpart && other.kind == kind;
  @override
  int get hashCode => Object.hash(agentId, counterpart, kind);
  bool matches(CatMessage m) =>
      (m.from.id == agentId || m.to.id == agentId || m.cc.any((c) => c.id == agentId)) &&
      (counterpart.isEmpty || m.from.id == counterpart || m.to.id == counterpart) &&
      (kind.isEmpty || m.kind == kind);
}

class CatMessagesState {
  final List<CatMessage> items; // newest first
  final bool hasMore;
  const CatMessagesState(this.items, this.hasMore);
}

class CatMessagesNotifier extends AsyncNotifier<CatMessagesState> {
  CatMessagesNotifier(this.q);
  final CatMsgQuery q;

  @override
  Future<CatMessagesState> build() async {
    final sub = ref.watch(eventStreamProvider).listen(_onEvent);
    ref.onDispose(sub.cancel);
    final page = await ref.watch(apiProvider).catMessages(q.agentId, with_: q.counterpart, kind: q.kind);
    return CatMessagesState(page.items, page.hasMore);
  }

  void _onEvent(ApiEvent e) {
    if (e.type != 'cat_message.created') return;
    final m = CatMessage.fromJson(e.payload);
    final cur = state.value;
    if (cur == null || m.id.isEmpty || !q.matches(m) || cur.items.any((x) => x.id == m.id)) return;
    state = AsyncData(CatMessagesState([m, ...cur.items], cur.hasMore));
  }

  Future<void> loadOlder() async {
    final cur = state.value;
    if (cur == null || !cur.hasMore || cur.items.isEmpty) return;
    final page = await ref.read(apiProvider).catMessages(q.agentId, with_: q.counterpart, kind: q.kind, before: cur.items.last.id);
    final ids = cur.items.map((m) => m.id).toSet();
    state = AsyncData(CatMessagesState([...cur.items, ...page.items.where((m) => !ids.contains(m.id))], page.hasMore));
  }
}

final catMessagesProvider = AsyncNotifierProvider.family<CatMessagesNotifier, CatMessagesState, CatMsgQuery>(CatMessagesNotifier.new);
