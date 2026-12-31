import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';

/// The backlog split into its sections. Open and claimed items are ordered by priority (higher first), then oldest first;
/// finished ones (done, cancelled) keep the node's order (newest first).
class BacklogSections {
  final List<BacklogItem> open, claimed, finished;
  const BacklogSections(this.open, this.claimed, this.finished);
  bool get isEmpty => open.isEmpty && claimed.isEmpty && finished.isEmpty;
}

int _byPriority(BacklogItem a, BacklogItem b) {
  final p = b.priority.compareTo(a.priority);
  if (p != 0) return p;
  final r = a.rank.compareTo(b.rank); // the board order within one priority
  if (r != 0) return r;
  final t = a.createdAt.compareTo(b.createdAt);
  return t != 0 ? t : a.id.compareTo(b.id);
}

BacklogSections backlogSections(Backlog b) => BacklogSections(
  [
    for (final i in b.items)
      if (i.status == 'open') i,
  ]..sort(_byPriority),
  [
    for (final i in b.items)
      if (i.status == 'claimed') i,
  ]..sort(_byPriority),
  [
    for (final i in b.items)
      if (i.status == 'done' || i.status == 'cancelled') i,
  ],
);

/// The board's columns, left to right. Open items sit in Investigate / Discuss / Do by intent (a `review` item in Do),
/// claimed ones in In progress, done ones in Done. Cancelled items are on no column.
enum BoardColumn {
  investigate('Investigate'),
  discuss('Discuss'),
  doIt('Do'),
  inProgress('In progress'),
  done('Done');

  final String label;
  const BoardColumn(this.label);

  /// The columns an open item can be dragged between; its `intent` is what a drop here sets.
  bool get isIntent => index <= BoardColumn.doIt.index;
  String get intent => switch (this) {
    investigate => 'investigate',
    discuss => 'discuss',
    _ => 'do',
  };
}

BoardColumn columnOf(BacklogItem i) => switch (i.status) {
  'claimed' => BoardColumn.inProgress,
  'done' => BoardColumn.done,
  _ => switch (i.intent) {
    'investigate' => BoardColumn.investigate,
    'discuss' => BoardColumn.discuss,
    _ => BoardColumn.doIt,
  },
};

/// The items of each column in display order (open and claimed: priority, rank, oldest; done: the node's order).
/// Cancelled items are left out ([BacklogSections.finished] has them).
Map<BoardColumn, List<BacklogItem>> boardColumns(Backlog b) {
  final s = backlogSections(b);
  final m = {for (final c in BoardColumn.values) c: <BacklogItem>[]};
  for (final i in [...s.open, ...s.claimed]) {
    m[columnOf(i)]!.add(i);
  }
  for (final i in s.finished) {
    if (i.status == 'done') m[BoardColumn.done]!.add(i);
  }
  return m;
}

/// Open items that can still be claimed right now (the "N ready" count): open and not blocked.
int readyCount(Backlog b) =>
    b.items.where((i) => i.isOpen && !i.blocked).length;

const _maxName = 40;

/// A short name for an item in a sentence (the first line, cut).
String itemTitle(BacklogItem i) {
  final t = i.text.trim().split('\n').first;
  return t.length <= _maxName ? t : '${t.substring(0, _maxName - 1)}…';
}

/// "Blocked by “A”, “B”": the items still in the way, named. An id the list does not know (an old, trimmed one) is shown short.
String blockedLabel(BacklogItem i, Backlog b) {
  final byId = {for (final x in b.items) x.id: x};
  final names = [
    for (final id in i.blockedBy)
      byId[id] != null
          ? '“${itemTitle(byId[id]!)}”'
          : 'an item that is no longer listed',
  ];
  return names.isEmpty ? 'Blocked' : 'Blocked by ${names.join(', ')}';
}

/// Parses the labels field: comma separated, trimmed, no blanks, no repeats.
List<String> parseLabels(String s) => {
  for (final l in s.split(','))
    if (l.trim().isNotEmpty) l.trim(),
}.toList();

/// Parses a priority field: a whole number, blank = 0; null when it is not a number.
int? parsePriority(String s) => s.trim().isEmpty ? 0 : int.tryParse(s.trim());

/// Plain-language reason for a refused claim of [item] by [claimer]. The node says why in one sentence; this turns it
/// into what the person should do. Anything unexpected is shown as the node said it.
String claimErrorText(
  Object e, {
  required String claimer,
  required BacklogItem item,
  String Function(String agentId)? nameOf,
}) {
  if (e is! ApiException) return '$e';
  final m = e.message;
  final low = m.toLowerCase();
  switch (e.status) {
    case 409:
      if (low.contains('claimed by')) {
        final who =
            RegExp(
              r'claimed by (.+)$',
              caseSensitive: false,
            ).firstMatch(m)?.group(1)?.trim() ??
            'someone else';
        return 'Too late: this item was just claimed by $who. Nothing was changed.';
      }
      if (low.contains('blocked')) {
        return 'This item is blocked by unfinished items. Finish them (or remove the dependency) before claiming it.';
      }
      if (low.contains('paused') || low.contains('held')) {
        return "$claimer's work queue is paused or held. Resume it in its Work tab, then claim again.";
      }
      if (low.contains('not available')) {
        return '$claimer is busy right now (working, waiting for kittens, or has queued work). Try again when it is free, or pick another Purrvisor.';
      }
      if (low.contains('done') ||
          low.contains('cancelled') ||
          low.contains('not open')) {
        return 'This item is not open any more, so it cannot be claimed.';
      }
      return m;
    case 403:
      if (low.contains('access')) {
        return '$claimer has no access to this project.';
      }
      final to = item.assigneeAgentId.isEmpty
          ? ''
          : (nameOf?.call(item.assigneeAgentId) ?? 'another Purrvisor');
      return to.isEmpty
          ? 'This Purrvisor may not claim this item.'
          : 'This item is addressed to $to; only $to can claim it. Change the addressee to Anyone first to let others.';
    case 400:
      return 'Only a Purrvisor that is not archived can claim backlog items.';
    case 404:
      return 'This item no longer exists.';
  }
  return m;
}

/// The Purrvisors of this node that may take items of [projectId] (own node, access to the project). The node still decides.
List<Agent> projectPurrvisors(List<Agent> agents, String projectId) => [
  for (final a in agents)
    if (a.isPurrvisor &&
        !a.replica &&
        (a.projectIds.contains(projectId) || a.projectId == projectId))
      a,
];
