import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/assignment_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/center/agent/assignment_tab.dart';
import 'package:meowstro/ui/home.dart';

Map<String, dynamic> _assignment({String id = 'a1', int seq = 1, String kind = 'code', String state = 'active', Map<String, dynamic>? ack, String reportedSummary = '', int reportedAt = 0}) => {
  'id': id,
  'agent_id': 'k',
  'seq': seq,
  'goal': 'Fix the parser',
  'scope': 'parser/',
  'acceptance': 'tests pass',
  'kind': kind,
  'state': state,
  'checks': [
    {'label': 'unit', 'command': 'go test ./parser'},
  ],
  'ack': ack,
  'reported_summary': reportedSummary,
  'reported_at': reportedAt,
};

class _FakeApi extends ApiClient {
  _FakeApi({this.assignmentsBody, this.verificationBody, this.verificationError, this.assignmentsError}) : super('http://127.0.0.1:1', 'x');
  List<Map<String, dynamic>>? assignmentsBody;
  Map<String, dynamic>? verificationBody;
  final Object? verificationError, assignmentsError;
  final acks = <(String, String, String)>[];
  final verificationCalls = <String>[];
  /// Verdicts of superseded assignments, served for `?assignment=<id>`; an unknown id answers `none`.
  final assignmentVerdicts = <String, Map<String, dynamic>>{};
  final verificationOfCalls = <String>[];
  final assignmentCalls = <String>[];

  @override
  Future<List<Assignment>> assignments(String id) async {
    assignmentCalls.add(id);
    if (assignmentsError != null) throw assignmentsError!;
    return (assignmentsBody ?? const []).map(Assignment.fromJson).toList();
  }

  @override
  Future<Verification> verification(String id, {String? assignmentId}) async {
    if (assignmentId != null) {
      verificationOfCalls.add(assignmentId);
      return Verification.fromJson(assignmentVerdicts[assignmentId] ?? {'state': 'none'});
    }
    verificationCalls.add(id);
    if (verificationError != null) throw verificationError!;
    return Verification.fromJson(verificationBody ?? {'state': 'none'});
  }

  @override
  Future<void> ackAssignment(String agentId, String assignmentId, {String note = ''}) async => acks.add((agentId, assignmentId, note));
}

void main() {
  group('models', () {
    test('an unknown assignment kind counts as code, and reviews carry their ack', () {
      expect(Assignment.fromJson(_assignment(kind: 'weird')).kind, 'code');
      final r = Assignment.fromJson(_assignment(kind: 'review', ack: {'by': 'user', 'at': 5, 'note': 'looks fine'}));
      expect(r.acknowledgeable, isTrue);
      expect(r.ack!.by, 'user');
      expect(r.ack!.note, 'looks fine');
      expect(r.checks.single.command, 'go test ./parser');
    });

    test('an unknown verification state reads as unverified, never as verified', () {
      expect(Verification.fromJson({'state': 'verified'}).state, 'verified');
      expect(Verification.fromJson({'state': 'probably-fine'}).state, 'unverified');
      expect(Verification.fromJson({}).state, 'none');
      expect(Verification.fromJson({'state': 'maybe'}).state, isNot('verified'));
    });

    test('an unknown check state counts as missing, not as passing', () {
      final c = VerificationCheck.fromJson({'label': 'unit', 'state': 'green?', 'task_id': 't9'});
      expect(c.state, CheckState.missing);
      expect(c.taskId, 't9');
      expect(VerificationCheck.fromJson({'state': 'passed'}).state, CheckState.passed);
    });
  });

  group('logic', () {
    test('the active assignment is the newest open one', () {
      final all = [
        Assignment.fromJson(_assignment(id: 'a2', seq: 2, state: 'closed')),
        Assignment.fromJson(_assignment(id: 'a1', seq: 1)),
      ];
      expect(activeAssignment(all)!.id, 'a1');
      expect(activeAssignment(const []), isNull);
    });

    test('the chip only says Verified for the verified state', () {
      expect(verificationChipText('verified'), 'Verified');
      expect(verificationChipText('reviewed'), 'Reviewed');
      expect(verificationChipText('unverified'), 'Unverified');
      expect(verificationChipText('none'), 'No assignment');
      expect(verificationChipText('garbage'), 'Unverified');
    });

    test('a verdict belongs only to the assignment the API labels it with', () {
      final a1 = Assignment.fromJson(_assignment(id: 'a1', seq: 1, state: 'closed'));
      final a2 = Assignment.fromJson(_assignment(id: 'a2', seq: 2));
      const labelledA2 = Verification(state: 'verified', assignmentId: 'a2');
      expect(verdictFor(a2, labelledA2), same(labelledA2));
      expect(verdictFor(a1, labelledA2), isNull, reason: 'a superseded assignment never shows the newer verdict');
      expect(verdictFor(a1, const Verification(state: 'unverified', assignmentId: 'a1')), isNotNull);
      expect(verdictFor(a2, const Verification(state: 'unverified')), isNotNull, reason: 'unlabelled (older API) belongs to the active one');
      expect(verdictFor(a1, const Verification(state: 'unverified')), isNull, reason: 'unlabelled is not for a closed one');
      expect(verdictFor(a2, const Verification()), isNull, reason: 'none is not a verdict');
      expect(latestClosed([a1, a2])!.id, 'a1');
    });

    test('only events of one cat that can change its work refresh its assignments', () {
      ApiEvent ev(String type, [String agent = 'k']) => ApiEvent(id: '1', type: type, agentId: agent);
      expect(affectsAssignments(ev('task.updated')), isTrue);
      expect(affectsAssignments(ev('agent.updated')), isTrue);
      expect(affectsAssignments(ev('cat_message.created')), isTrue);
      expect(affectsAssignments(ev('assignment.updated')), isTrue);
      expect(affectsAssignments(ev('task.updated', '')), isFalse, reason: 'no cat, nothing to refetch');
      expect(affectsAssignments(ev('sync.updated', 'k')), isFalse);
    });

    test('only an open review or research on the ack path, not yet reviewed, can be acknowledged', () {
      final review = Assignment.fromJson(_assignment(kind: 'review'));
      const unverified = Verification(state: 'unverified', completion: Completion(path: 'ack'));
      expect(canAcknowledge(review, unverified), isTrue);
      expect(canAcknowledge(Assignment.fromJson(_assignment()), unverified), isTrue, reason: 'the API path decides, not the kind');
      expect(canAcknowledge(review, const Verification(state: 'unverified', completion: Completion(path: 'review'))), isFalse);
      expect(canAcknowledge(review, const Verification(state: 'unverified')), isFalse, reason: 'no path, no Ack');
      expect(canAcknowledge(review, const Verification(state: 'reviewed', completion: Completion(path: 'ack'))), isFalse);
      expect(canAcknowledge(Assignment.fromJson(_assignment(kind: 'review', state: 'closed')), unverified), isFalse);
      expect(canAcknowledge(null, unverified), isFalse);
    });
  });

  group('providers', () {
    test('404 from an older backend means no assignments and no verification', () async {
      final api = _FakeApi(verificationError: ApiException('not found', status: 404), assignmentsError: ApiException('not found', status: 404));
      final c = ProviderContainer(overrides: [apiProvider.overrideWithValue(api)]);
      addTearDown(c.dispose);
      expect(await c.read(assignmentsProvider('k').future), isEmpty);
      expect((await c.read(verificationProvider('k').future)).state, 'none');
    });

    test('other errors still reach the screen', () async {
      final api = _FakeApi(verificationError: ApiException('boom', status: 500));
      final c = ProviderContainer(overrides: [apiProvider.overrideWithValue(api)]);
      addTearDown(c.dispose);
      final sub = c.listen(verificationProvider('k'), (_, _) {});
      addTearDown(sub.close);
      for (var i = 0; i < 20 && !c.read(verificationProvider('k')).hasError; i++) {
        await Future<void>.delayed(Duration.zero);
      }
      final state = c.read(verificationProvider('k'));
      expect(state.hasError, isTrue);
      expect(state.error, isA<ApiException>());
      expect((state.error as ApiException).status, 500);
    });
  });

  group('assignment tab', () {
    Future<_FakeApi> pump(WidgetTester t, {required Map<String, dynamic> verification, String kind = 'code', String state = 'active'}) async {
      final api = _FakeApi(assignmentsBody: [_assignment(kind: kind, state: state)], verificationBody: verification);
      t.view.physicalSize = const Size(1000, 900);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      await t.pumpWidget(ProviderScope(
        overrides: [apiProvider.overrideWithValue(api)],
        child: MaterialApp(
          home: Scaffold(
            body: AssignmentTab(const Agent(id: 'k', name: 'Kit', status: 'idle', statusText: 'Done with the parser')),
          ),
        ),
      ));
      await t.pumpAndSettle();
      return api;
    }

    testWidgets('Reported and Verified are separate sections; the chip shows the API state', (t) async {
      await pump(t, verification: {
        'state': 'unverified',
        'reasons': ['no check is bound to this revision'],
        'checks': [
          {'label': 'unit', 'command': 'go test ./parser', 'state': 'missing'},
        ],
      });
      expect(find.byKey(const ValueKey('reported-section')), findsOneWidget);
      expect(find.byKey(const ValueKey('verified-section')), findsOneWidget);
      expect(find.text('Verdict'), findsOneWidget, reason: 'the checked section is headed Verdict');
      expect(find.text('Not reported'), findsOneWidget, reason: 'the active assignment has no report yet');
      expect(find.text('idle · Done with the parser'), findsNothing, reason: 'the cat status is not a report');
      expect(find.text('Unverified'), findsOneWidget);
      expect(find.text('Verified'), findsNothing);
      expect(find.text('· no check is bound to this revision'), findsOneWidget);
      expect(find.textContaining('unit · missing'), findsOneWidget);
    });

    testWidgets('an unknown state from the API never shows as verified', (t) async {
      await pump(t, verification: {'state': 'trust-me'});
      expect(find.text('Unverified'), findsOneWidget);
      expect(find.text('Verified'), findsNothing);
    });

    testWidgets('a passing check shows the task id, not the task name', (t) async {
      await pump(t, verification: {
        'state': 'verified',
        'checks': [
          {'label': 'unit', 'command': 'go test ./parser', 'state': 'passed', 'task_id': 'task-42'},
        ],
      });
      expect(find.text('Verified'), findsOneWidget);
      expect(find.textContaining('task task-42'), findsOneWidget);
    });

    testWidgets('a review offers Acknowledge with an optional note that is sent', (t) async {
      final api = await pump(t, kind: 'review', verification: {'state': 'unverified', 'completion': {'path': 'ack'}});
      await t.tap(find.byKey(const ValueKey('ack-button')));
      await t.pumpAndSettle();
      await t.enterText(find.byType(TextField), '  reads fine  ');
      await t.tap(find.widgetWithText(FilledButton, 'Acknowledge'));
      await t.pumpAndSettle();
      expect(api.acks, [('k', 'a1', 'reads fine')]);
    });

    testWidgets('code assignments have no Acknowledge button', (t) async {
      await pump(t, verification: {'state': 'unverified'});
      expect(find.byKey(const ValueKey('ack-button')), findsNothing);
    });
  });

  group('events while the tab is open', () {
    Future<(_FakeApi, StreamController<ApiEvent>)> pumpLive(WidgetTester t, _FakeApi api) async {
      final events = StreamController<ApiEvent>.broadcast();
      final status = StreamController<bool>.broadcast();
      addTearDown(() {
        events.close();
        status.close();
      });
      t.view.physicalSize = const Size(1000, 900);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      await t.pumpWidget(ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(api),
          eventStreamProvider.overrideWithValue(events.stream),
          wsStatusProvider.overrideWithValue(status.stream),
        ],
        child: MaterialApp(
          home: LiveSync(child: const Scaffold(body: AssignmentTab(Agent(id: 'k', name: 'Kit', status: 'working')))),
        ),
      ));
      await t.pumpAndSettle();
      return (api, events);
    }

    testWidgets('a task event updates the verdict without reopening the tab', (t) async {
      final api = _FakeApi(assignmentsBody: [_assignment()], verificationBody: {'state': 'unverified', 'reasons': ['no check is bound to this revision']});
      final (_, events) = await pumpLive(t, api);
      expect(find.text('Unverified'), findsOneWidget);
      expect(find.text('Verified'), findsNothing);

      api.verificationBody = {
        'state': 'verified',
        'checks': [
          {'label': 'unit', 'command': 'go test ./parser', 'state': 'passed', 'task_id': 'task-42'},
        ],
      };
      events.add(const ApiEvent(id: '2', type: 'task.updated', agentId: 'k'));
      await t.pumpAndSettle();
      expect(find.text('Verified'), findsOneWidget);
      expect(find.text('Unverified'), findsNothing);
    });

    testWidgets('a cat message (its report) and an agent update refresh that cat only', (t) async {
      final api = _FakeApi(assignmentsBody: [_assignment()], verificationBody: {'state': 'unverified'});
      final (_, events) = await pumpLive(t, api);
      final before = api.verificationCalls.length;

      events.add(const ApiEvent(id: '3', type: 'cat_message.created', agentId: 'k'));
      events.add(const ApiEvent(id: '4', type: 'agent.updated', agentId: 'k'));
      await t.pumpAndSettle();
      expect(api.verificationCalls.length, greaterThan(before));
      expect(api.assignmentCalls, everyElement('k'));

      final after = api.verificationCalls.length;
      events.add(const ApiEvent(id: '5', type: 'task.updated', agentId: 'other'));
      events.add(const ApiEvent(id: '6', type: 'sync.updated', agentId: 'k'));
      await t.pumpAndSettle();
      expect(api.verificationCalls.length, after, reason: 'another cat or an unrelated event does not refetch');
    });

    testWidgets('a superseded assignment shows its own state, never the newer verdict', (t) async {
      final api = _FakeApi(
        assignmentsBody: [
          _assignment(id: 'a2', seq: 2),
          _assignment(id: 'a1', seq: 1, state: 'closed'),
        ],
        verificationBody: {'state': 'verified', 'assignment_id': 'a2', 'checks': const []},
      );
      await pumpLive(t, api);
      final old = find.byKey(const ValueKey('superseded-section'));
      expect(old, findsOneWidget);
      expect(find.descendant(of: old, matching: find.text('Verified')), findsNothing);
      expect(find.descendant(of: old, matching: find.textContaining('belongs to assignment 2')), findsOneWidget);
      expect(find.byKey(const ValueKey('verified-section')), findsOneWidget);
      expect(find.text('Verified'), findsOneWidget, reason: 'only the active assignment carries the verdict');
    });

    testWidgets('after switching A to B, each assignment shows only its own report', (t) async {
      final api = _FakeApi(
        assignmentsBody: [
          _assignment(id: 'a2', seq: 2),
          _assignment(id: 'a1', seq: 1, state: 'closed', reportedSummary: 'A is done', reportedAt: 5),
        ],
        verificationBody: {'state': 'unverified', 'assignment_id': 'a2'},
      );
      await pumpLive(t, api);
      final old = find.byKey(const ValueKey('superseded-reported'));
      expect(find.descendant(of: old, matching: find.text('A is done')), findsOneWidget);
      expect(find.descendant(of: find.byKey(const ValueKey('reported-section')), matching: find.text('Not reported')), findsOneWidget);
      expect(find.descendant(of: find.byKey(const ValueKey('reported-section')), matching: find.text('A is done')), findsNothing);
    });

    testWidgets('a late report on A, arriving after B opened, stays under A', (t) async {
      final api = _FakeApi(assignmentsBody: [_assignment()], verificationBody: {'state': 'unverified'});
      final (_, events) = await pumpLive(t, api);
      expect(find.text('Not reported'), findsOneWidget);

      api.assignmentsBody = [
        _assignment(id: 'a2', seq: 2),
        _assignment(id: 'a1', seq: 1, state: 'closed'),
      ];
      events.add(const ApiEvent(id: '7', type: 'assignment.updated', agentId: 'k'));
      await t.pumpAndSettle();
      expect(find.descendant(of: find.byKey(const ValueKey('reported-section')), matching: find.text('Not reported')), findsOneWidget);

      api.assignmentsBody = [
        _assignment(id: 'a2', seq: 2),
        _assignment(id: 'a1', seq: 1, state: 'closed', reportedSummary: 'late A report', reportedAt: 9),
      ];
      events.add(const ApiEvent(id: '8', type: 'cat_message.created', agentId: 'k'));
      await t.pumpAndSettle();
      expect(find.descendant(of: find.byKey(const ValueKey('superseded-reported')), matching: find.text('late A report')), findsOneWidget);
      expect(find.descendant(of: find.byKey(const ValueKey('reported-section')), matching: find.text('late A report')), findsNothing);
      expect(find.descendant(of: find.byKey(const ValueKey('reported-section')), matching: find.text('Not reported')), findsOneWidget);
    });

    testWidgets('a superseded card shows the verdict fetched for its own assignment, not the active one', (t) async {
      final api = _FakeApi(
        assignmentsBody: [
          _assignment(id: 'a2', seq: 2),
          _assignment(id: 'a1', seq: 1, state: 'closed'),
        ],
        verificationBody: {'state': 'verified', 'assignment_id': 'a2', 'checks': const []},
      );
      api.assignmentVerdicts['a1'] = {
        'state': 'unverified',
        'assignment_id': 'a1',
        'assignment_seq': 1,
        'superseded': true,
        'reasons': ['uncommitted changes'],
        'checks': const [],
      };
      await pumpLive(t, api);
      final old = find.byKey(const ValueKey('superseded-section'));
      expect(api.verificationOfCalls, contains('a1'));
      expect(find.descendant(of: old, matching: find.byKey(const ValueKey('superseded-verdict'))), findsOneWidget);
      expect(find.descendant(of: old, matching: find.text('Unverified')), findsOneWidget);
      expect(find.descendant(of: old, matching: find.text('· uncommitted changes')), findsOneWidget);
      expect(find.text('Verified'), findsOneWidget, reason: 'the active verdict stays on the active assignment');
    });
  });

  group('reports', () {
    test('an assignment shows its own report, or Not reported when it has none or an empty one', () {
      final reported = Assignment.fromJson(_assignment(reportedSummary: 'done', reportedAt: 3));
      expect(reported.reportedSummary, 'done');
      expect(reported.reportedAt, 3);
      expect(reportedSummary(reported), 'done');
      expect(reportedSummary(Assignment.fromJson(_assignment())), 'Not reported');
      expect(reportedSummary(Assignment.fromJson(_assignment(reportedSummary: '  ', reportedAt: 3))), 'Not reported');
    });
  });
}
