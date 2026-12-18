import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';

/// What a log list shows: [project] is a project id ('' = any project), [scope] is `project`, `general` or '' (both).
class LogQuery {
  final String project, scope, cat, q;
  const LogQuery({
    this.project = '',
    this.scope = '',
    this.cat = '',
    this.q = '',
  });
  @override
  bool operator ==(Object other) =>
      other is LogQuery &&
      other.project == project &&
      other.scope == scope &&
      other.cat == cat &&
      other.q == q;
  @override
  int get hashCode => Object.hash(project, scope, cat, q);
}

class LogFeedState {
  final List<LogEntry> entries; // newest first
  final String? next;
  final bool loadingMore;
  const LogFeedState(this.entries, this.next, {this.loadingMore = false});
  LogFeedState copyWith({bool? loadingMore}) =>
      LogFeedState(entries, next, loadingMore: loadingMore ?? this.loadingMore);
}

/// The last `knowledge.updated` log event: [project] is the project id ('' = general). [seq] changes on every event,
/// so a repeated project still fires.
class KnowledgeBump {
  final int seq;
  final String project;
  const KnowledgeBump(this.seq, this.project);
}

class KnowledgeEventsNotifier extends Notifier<KnowledgeBump> {
  @override
  KnowledgeBump build() => const KnowledgeBump(0, '');
  void logWritten(String project) =>
      state = KnowledgeBump(state.seq + 1, project);
}

final knowledgeEventsProvider =
    NotifierProvider<KnowledgeEventsNotifier, KnowledgeBump>(
      KnowledgeEventsNotifier.new,
    );

/// The first page is refetched on live events; later pages are kept until then. Loading older pages is [loadMore].
class LogFeedNotifier extends AsyncNotifier<LogFeedState> {
  LogFeedNotifier(this.q);
  final LogQuery q;

  @override
  Future<LogFeedState> build() async {
    ref.listen(knowledgeEventsProvider, (_, e) {
      // a general note never shows on a project's page; a project note only on that project's (and on the all-projects) list
      if (q.project.isEmpty || e.project == q.project) _reloadFirst();
    });
    final page = await _fetch();
    return LogFeedState(page.entries, page.next);
  }

  Future<LogPage> _fetch({String before = ''}) => ref
      .read(apiProvider)
      .knowledgeLogs(
        project: q.project,
        scope: q.scope,
        cat: q.cat,
        q: q.q,
        before: before,
      );

  Future<void> _reloadFirst() async {
    try {
      final page = await _fetch();
      if (ref.mounted) state = AsyncData(LogFeedState(page.entries, page.next));
    } catch (_) {
      // keep the list on screen; the next event or open tries again
    }
  }

  /// Appends the next (older) page. Rethrows on failure so the view can say so.
  Future<void> loadMore() async {
    final cur = state.value;
    if (cur == null || cur.next == null || cur.loadingMore) return;
    state = AsyncData(cur.copyWith(loadingMore: true));
    try {
      final page = await _fetch(before: cur.next!);
      final ids = cur.entries.map((e) => e.id).toSet();
      state = AsyncData(
        LogFeedState([
          ...cur.entries,
          ...page.entries.where((e) => !ids.contains(e.id)),
        ], page.next),
      );
    } catch (_) {
      state = AsyncData(cur.copyWith(loadingMore: false));
      rethrow;
    }
  }
}

final logFeedProvider = AsyncNotifierProvider.autoDispose
    .family<LogFeedNotifier, LogFeedState, LogQuery>(LogFeedNotifier.new);

/// Cat names that logged (for the filter chips), for a project id or '' for all.
final knowledgeCatsProvider = FutureProvider.autoDispose
    .family<List<String>, String>(
      (ref, project) => ref.watch(apiProvider).knowledgeCats(project: project),
    );

final manualsProvider = FutureProvider.autoDispose<List<ManualSummary>>(
  (ref) => ref.watch(apiProvider).manuals(),
);

/// A manual with its body. The README may not exist yet: that reads as an empty index rather than an error.
final manualProvider = FutureProvider.autoDispose.family<Manual, String>((
  ref,
  name,
) async {
  try {
    return await ref.watch(apiProvider).manual(name);
  } on ApiException catch (e) {
    if (name == 'README' && e.status == 404) {
      return const Manual(name: 'README');
    }
    rethrow;
  }
});
