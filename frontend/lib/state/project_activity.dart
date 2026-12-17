import 'package:meowstro/models/models.dart';

/// What a project's row in the left pane shows: the most urgent activity of the cats assigned to it.
enum ProjectActivity {
  /// A cat waits for the user (orange, a hairball).
  waiting,

  /// A cat is thinking or working (green).
  working,

  /// A background task runs in the project (blue).
  tasks,

  /// Nothing is going on (greyed out).
  idle;

  /// The cat status the project row hands to the status dot.
  String get dotStatus => switch (this) { waiting => 'waiting', working => 'working', _ => 'idle' };

  /// Whether the status dot pulses blue for running tasks.
  bool get showsTasks => this == tasks;
}

/// The activity of [projectId] over the cats assigned to it (`project_ids`, or `project_id` when that list is empty).
/// First match wins: a waiting cat, then a working cat, then a running task, else idle. Done cats count for nothing.
ProjectActivity projectActivity(String projectId, List<Agent> agents) {
  final mine = agents.where((a) => a.status != 'done' && _inProject(a, projectId)).toList();
  if (mine.any((a) => a.status == 'waiting')) return ProjectActivity.waiting;
  if (mine.any((a) => a.status == 'working')) return ProjectActivity.working;
  if (mine.any((a) => a.tasksRunning > 0)) return ProjectActivity.tasks;
  return ProjectActivity.idle;
}

bool _inProject(Agent a, String projectId) => (a.projectIds.isEmpty ? [a.projectId] : a.projectIds).contains(projectId);
