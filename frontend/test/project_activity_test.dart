import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/project_activity.dart';

Agent _cat(String id, {String status = 'idle', int tasks = 0, String project = 'p1', List<String>? projects}) => Agent(id: id, name: id, status: status, tasksRunning: tasks, projectId: project, projectIds: projects ?? [project]);

void main() {
  group('projectActivity', () {
    test('no cats and no tasks: idle', () {
      expect(projectActivity('p1', const []), ProjectActivity.idle);
    });

    test('a waiting cat (hairball) makes the project waiting', () {
      expect(projectActivity('p1', [_cat('a', status: 'waiting')]), ProjectActivity.waiting);
    });

    test('a working cat makes the project working', () {
      expect(projectActivity('p1', [_cat('a', status: 'working')]), ProjectActivity.working);
    });

    test('a running task alone makes the project show tasks', () {
      expect(projectActivity('p1', [_cat('a', tasks: 2)]), ProjectActivity.tasks);
    });

    test('precedence: waiting beats working beats tasks', () {
      final cats = [_cat('a', tasks: 1), _cat('b', status: 'working'), _cat('c', status: 'waiting')];
      expect(projectActivity('p1', cats), ProjectActivity.waiting);
      expect(projectActivity('p1', [_cat('a', tasks: 1), _cat('b', status: 'working')]), ProjectActivity.working);
    });

    test('cats of other projects do not count', () {
      expect(projectActivity('p2', [_cat('a', status: 'waiting'), _cat('b', tasks: 1)]), ProjectActivity.idle);
    });

    test('a cat in several projects counts for each of them', () {
      final shared = _cat('a', status: 'working', projects: ['p1', 'p2']);
      expect(projectActivity('p2', [shared]), ProjectActivity.working);
    });

    test('done cats count for nothing', () {
      expect(projectActivity('p1', [_cat('a', status: 'done', tasks: 3)]), ProjectActivity.idle);
      expect(projectActivity('p1', [_cat('a', status: 'done'), _cat('b', tasks: 1)]), ProjectActivity.tasks);
    });
  });
}
