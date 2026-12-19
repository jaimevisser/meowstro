import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/assignment_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/center/agent/assignment_tab.dart';

Map<String, dynamic> _asg({String kind = 'general', List<Map<String, dynamic>> checks = const [], String constraints = '', int submission = 1}) => {
      'id': 'a1',
      'submission': submission,
      'agent_id': 'k',
      'seq': 1,
      'goal': 'Draft the release notes',
      'scope': 'docs/',
      'acceptance': 'reviewed by the supervisor',
      'constraints': constraints,
      'deliverables': ['RELEASE.md', 'CHANGELOG entry'],
      'kind': kind,
      'state': 'active',
      'checks': checks,
    };

Map<String, dynamic> _req(String id, String state, {String type = 'supervisor_review', String reason = '', String by = '', int at = 0}) =>
    {'id': id, 'type': type, 'label': id == 'review' ? 'Supervisor review' : id, 'state': state, 'reason': reason, 'by': by, 'at': at};

Map<String, dynamic> _verif({
  String state = 'unverified',
  String completion = 'incomplete',
  int submission = 1,
  List<Map<String, dynamic>> reqs = const [],
  List<Map<String, dynamic>> checks = const [],
  List<String> reasons = const [],
  String path = 'review',
  String assignmentId = 'a1',
}) =>
    {
      'state': state,
      'assignment_id': assignmentId,
      'reasons': reasons,
      'checks': checks,
      'completion': {'state': completion, 'submission': submission, 'requirements': reqs, 'reasons': const [], if (path.isNotEmpty) 'path': path},
    };

class _Api extends ApiClient {
  _Api({required this.assignmentsBody, required this.verificationBody, this.reviewError, this.reviewBody = const {}}) : super('http://127.0.0.1:1', 'x');
  final Map<String, dynamic> reviewBody;
  List<Map<String, dynamic>> assignmentsBody;
  Map<String, dynamic> verificationBody;
  final Object? reviewError;
  final reviews = <(String, String, int, String, String, String)>[];
  int assignmentCalls = 0, verificationCalls = 0;

  @override
  Future<List<Assignment>> assignments(String id) async {
    assignmentCalls++;
    return assignmentsBody.map(Assignment.fromJson).toList();
  }

  @override
  Future<Verification> verification(String id, {String? assignmentId}) async {
    if (assignmentId != null) return Verification.fromJson({'state': 'none'});
    verificationCalls++;
    return Verification.fromJson(verificationBody);
  }

  @override
  Future<ReviewResult> reviewAssignment(String agentId, String assignmentId, {required int submission, required String requirement, required String decision, String note = ''}) async {
    reviews.add((agentId, assignmentId, submission, requirement, decision, note));
    if (reviewError != null) throw reviewError!;
    return ReviewResult.fromJson(reviewBody);
  }
}

void main() {
  group('models and logic', () {
    test('general is a kind, constraints and deliverables are read, and unknown kinds count as code', () {
      final a = Assignment.fromJson(_asg());
      expect(a.kind, 'general');
      expect(a.acknowledgeable, isFalse, reason: 'general is decided by requirements, not by ack');
      expect(a.constraints, '');
      expect(a.deliverables, ['RELEASE.md', 'CHANGELOG entry']);
      expect(Assignment.fromJson(_asg(kind: 'weird')).kind, 'code');
    });

    test('an unknown requirement state reads as pending, never as satisfied', () {
      expect(RequirementState.fromJson({'id': 'r', 'state': 'approved?'}).state, RequirementStatus.pending);
      expect(RequirementState.fromJson({'id': 'r', 'state': 'returned'}).state, RequirementStatus.returned);
    });

    test('an unknown completion state reads as incomplete; the verification carries it', () {
      expect(Completion.fromJson({'state': 'done'}).state, 'incomplete');
      final v = Verification.fromJson(_verif(completion: 'satisfied', submission: 3, reqs: [_req('review', 'satisfied')]));
      expect(v.completion.submission, 3);
      expect(v.completion.requirements.single.state, RequirementStatus.satisfied);
    });

    test('an open requirement downgrades the shown state: nothing reads as verified while one is pending', () {
      final v = Verification.fromJson(_verif(state: 'verified', reqs: [_req('review', 'pending'), _req('unit', 'satisfied', type: 'check')]));
      expect(displayVerificationState(v), 'unverified');
      final done = Verification.fromJson(_verif(state: 'reviewed', completion: 'satisfied', reqs: [_req('review', 'satisfied')]));
      expect(displayVerificationState(done), 'reviewed');
    });

    test('an empty requirement set is never complete', () {
      expect(completionSatisfied(const Completion(state: 'satisfied')), isFalse);
      expect(completionText(const Completion(state: 'satisfied')), 'Incomplete');
    });

    test('a returned submission reads as waiting for resubmission', () {
      final c = Completion.fromJson({'state': 'returned', 'submission': 2, 'requirements': [_req('review', 'returned')]});
      expect(completionText(c), 'Returned for changes, waiting for resubmission');
    });

    test('a decision needs one snapshot: the same assignment and submission on the report and the completion', () {
      final active = Assignment.fromJson(_asg(submission: 2));
      final pending = RequirementState.fromJson(_req('review', 'pending'));
      final same = Verification.fromJson(_verif(submission: 2, reqs: [_req('review', 'pending')]));
      expect(canDecide(active, same, pending), isTrue);
      expect(awaitingSnapshot(active, same, pending), isFalse);

      final newerCompletion = Verification.fromJson(_verif(submission: 3, reqs: [_req('review', 'pending')]));
      expect(canDecide(active, newerCompletion, pending), isFalse, reason: 'the report shown is N, the completion N+1');
      expect(awaitingSnapshot(active, newerCompletion, pending), isTrue);

      final otherAssignment = Verification.fromJson({..._verif(submission: 2, reqs: [_req('review', 'pending')]), 'assignment_id': 'a9'});
      expect(canDecide(active, otherAssignment, pending), isFalse, reason: 'a different assignment id is not this snapshot');

      final noId = Verification.fromJson({..._verif(submission: 2, reqs: [_req('review', 'pending')]), 'assignment_id': ''});
      expect(canDecide(active, noId, pending), isFalse, reason: 'an unlabelled verdict is never a decision snapshot');
      expect(canDecide(Assignment.fromJson(_asg(submission: 0)), same, pending), isFalse, reason: 'nothing reported yet');
    });

    test('only a pending supervisor review on the review path can be decided; G2 types are not decided yet', () {
      final active = Assignment.fromJson(_asg(submission: 2));
      final pending = RequirementState.fromJson(_req('review', 'pending'));
      final review = Verification.fromJson(_verif(submission: 2, reqs: [_req('review', 'pending')]));
      expect(canDecide(active, review, RequirementState.fromJson(_req('review', 'returned'))), isFalse);
      expect(canDecide(active, review, RequirementState.fromJson(_req('unit', 'pending', type: 'check'))), isFalse);
      expect(canDecide(active, review, RequirementState.fromJson(_req('peer', 'pending', type: 'peer_review'))), isFalse);
      final ack = Verification.fromJson(_verif(submission: 2, path: 'ack', reqs: [_req('review', 'pending')]));
      expect(canDecide(active, ack, pending), isFalse, reason: 'the ack path has only the Ack button');
      expect(canDecide(Assignment.fromJson(_asg(submission: 2)..['state'] = 'closed'), review, pending), isFalse);
      expect(canDecide(null, review, pending), isFalse);
    });

    test('the Ack is offered only on the ack path; review and absent paths never get it', () {
      final review = Assignment.fromJson(_asg(kind: 'review'));
      expect(canAcknowledge(review, Verification.fromJson(_verif(path: 'ack'))), isTrue);
      expect(canAcknowledge(review, Verification.fromJson(_verif(path: 'review'))), isFalse);
      expect(canAcknowledge(review, Verification.fromJson(_verif(path: ''))), isFalse);
      expect(canAcknowledge(review, Verification.fromJson(_verif(path: 'ack', state: 'reviewed'))), isFalse);
      expect(Completion.fromJson({'path': 'maybe'}).path, '', reason: 'an unknown path is no path');
    });
  });

  group('review result', () {
    test('a plain result is typed and reads as success', () {
      final r = ReviewResult.fromJson({'decision': 'approve', 'requirement': 'review', 'submission': 2, 'changed': true});
      expect(r.changed, isTrue);
      expect(r.delivered, isNull);
      expect(r.warning, '');
      final o = reviewOutcome(r, 'approve');
      expect(o.warning, isFalse);
      expect(o.text, 'Approved');
    });

    test('a return with delivered false is a warning, with the server text', () {
      final r = ReviewResult.fromJson({'changed': true, 'delivered': false, 'warning': 'decision saved, message not delivered: offline'});
      expect(r.delivered, isFalse);
      final o = reviewOutcome(r, 'return');
      expect(o.warning, isTrue);
      expect(o.text, 'decision saved, message not delivered: offline');
    });

    test('a repeat is a warning even without server text; delivered true is plain', () {
      final repeat = ReviewResult.fromJson({'changed': false});
      expect(repeat.changed, isFalse);
      final o = reviewOutcome(repeat, 'approve');
      expect(o.warning, isTrue);
      expect(o.text, 'Already recorded; delivery not retried');
      final delivered = ReviewResult.fromJson({'changed': true, 'delivered': true});
      expect(delivered.delivered, isTrue);
      expect(reviewOutcome(delivered, 'return').warning, isFalse);
      expect(reviewOutcome(delivered, 'return').text, 'Returned for changes');
    });

    test('an empty body is a plain result, and a non-bool delivered is not read', () {
      expect(ReviewResult.fromJson({}).changed, isTrue);
      expect(ReviewResult.fromJson({'delivered': 'no'}).delivered, isNull);
    });
  });

  group('assignment tab', () {
    Future<_Api> pump(WidgetTester t, _Api api) async {
      t.view.physicalSize = const Size(1000, 1100);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      await t.pumpWidget(ProviderScope(
        overrides: [apiProvider.overrideWithValue(api)],
        child: const MaterialApp(home: Scaffold(body: AssignmentTab(Agent(id: 'k', name: 'Kit', status: 'idle')))),
      ));
      await t.pumpAndSettle();
      return api;
    }

    testWidgets('pending review: constraints, deliverables and a waiting requirement, with Approve and Return; never verified', (t) async {
      final api = await pump(
        t,
        _Api(
          assignmentsBody: [_asg(constraints: 'no new dependencies', submission: 2)],
          // The API saying verified must not win while a requirement is open.
          verificationBody: _verif(state: 'verified', submission: 2, reqs: [_req('review', 'pending')]),
        ),
      );
      expect(find.textContaining('no new dependencies'), findsOneWidget);
      expect(find.text('· RELEASE.md'), findsOneWidget);
      expect(find.text('Verdict'), findsOneWidget);
      expect(find.text('Unverified'), findsOneWidget);
      expect(find.text('Verified'), findsNothing);
      expect(find.text('Incomplete'), findsOneWidget);
      expect(find.text('Submission #2'), findsOneWidget);
      expect(find.text('Waiting for review'), findsOneWidget);
      expect(find.byKey(const ValueKey('approve-review')), findsOneWidget);
      expect(find.byKey(const ValueKey('return-review')), findsOneWidget);
      expect(api.reviews, isEmpty);
    });

    testWidgets('Return needs a note; approve sends the submission the reviewer saw', (t) async {
      final api = await pump(t, _Api(assignmentsBody: [_asg(submission: 2)], verificationBody: _verif(submission: 2, reqs: [_req('review', 'pending')])));

      await t.tap(find.byKey(const ValueKey('return-review')));
      await t.pumpAndSettle();
      expect(t.widget<FilledButton>(find.byKey(const ValueKey('return-confirm'))).onPressed, isNull, reason: 'no note, no return');
      await t.enterText(find.byType(TextField), '  add the changelog  ');
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('return-confirm')));
      await t.pumpAndSettle();
      expect(api.reviews, [('k', 'a1', 2, 'review', 'return', 'add the changelog')]);

      await t.tap(find.byKey(const ValueKey('approve-review')));
      await t.pumpAndSettle();
      expect(api.reviews.last, ('k', 'a1', 2, 'review', 'approve', ''));
    });

    testWidgets('returned reads as waiting for resubmission, with no review buttons', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg()],
          verificationBody: _verif(
            completion: 'returned',
            submission: 2,
            reqs: [_req('review', 'returned', reason: 'add the changelog', by: 'user', at: 1)],
          ),
        ),
      );
      expect(find.text('Returned for changes, waiting for resubmission'), findsOneWidget);
      expect(find.text('Returned for changes'), findsOneWidget);
      expect(find.text('add the changelog'), findsOneWidget);
      expect(find.byKey(const ValueKey('approve-review')), findsNothing);
      expect(find.byKey(const ValueKey('return-review')), findsNothing);
    });

    testWidgets('satisfied shows Complete and Verified only when every requirement is satisfied', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg()],
          verificationBody: _verif(state: 'reviewed', completion: 'satisfied', submission: 1, reqs: [_req('review', 'satisfied', by: 'user', at: 1)]),
        ),
      );
      expect(find.byKey(const ValueKey('completion-chip')), findsOneWidget);
      expect(find.text('Complete'), findsOneWidget);
      expect(find.text('Satisfied'), findsOneWidget);
      expect(find.text('Reviewed'), findsOneWidget);
      expect(find.byKey(const ValueKey('approve-review')), findsNothing);
    });

    testWidgets('legacy non-code checks are informational only, never required', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg(kind: 'research', checks: [{'label': 'unit', 'command': 'go test ./parser'}])],
          verificationBody: _verif(
            state: 'unverified',
            reqs: [_req('review', 'pending')],
            checks: [{'label': 'unit', 'command': 'go test ./parser', 'state': 'missing', 'informational': true}],
          ),
        ),
      );
      expect(find.text('Reference checks (informational, not required)'), findsOneWidget);
      expect(find.text('None required.'), findsOneWidget, reason: 'the card has no required check');
      expect(find.text('Reference only, not required'), findsOneWidget);
      expect(find.textContaining('missing'), findsNothing, reason: 'an informational check has no required state');
      expect(find.textContaining('go test ./parser'), findsNWidgets(2));
    });

    testWidgets('a stale review is refused, the tab refetches and shows the current state', (t) async {
      final api = await pump(
        t,
        _Api(
          assignmentsBody: [_asg(submission: 2)],
          verificationBody: _verif(submission: 2, reqs: [_req('review', 'pending')]),
          reviewError: ApiException('stale review: the assignment is no longer active or its current submission is #3, not #2', status: 400),
        ),
      );
      final assignmentsBefore = api.assignmentCalls, verificationBefore = api.verificationCalls;
      await t.tap(find.byKey(const ValueKey('approve-review')));
      await t.pumpAndSettle();
      expect(api.reviews, [('k', 'a1', 2, 'review', 'approve', '')]);
      expect(api.assignmentCalls, greaterThan(assignmentsBefore));
      expect(api.verificationCalls, greaterThan(verificationBefore));
      expect(find.textContaining('stale review'), findsOneWidget);
    });

    testWidgets('a general assignment has no Ack button; Approve and Return decide it', (t) async {
      await pump(t, _Api(assignmentsBody: [_asg()], verificationBody: _verif(submission: 1, reqs: [_req('review', 'pending')])));
      expect(find.byKey(const ValueKey('ack-button')), findsNothing);
      expect(find.byKey(const ValueKey('approve-review')), findsOneWidget);
      expect(find.byKey(const ValueKey('return-review')), findsOneWidget);
    });

    testWidgets('the ack path shows only the Ack button, never Approve or Return', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg(kind: 'research')],
          verificationBody: _verif(path: 'ack', reqs: [_req('review', 'pending')]),
        ),
      );
      expect(find.byKey(const ValueKey('ack-button')), findsOneWidget);
      expect(find.byKey(const ValueKey('approve-review')), findsNothing);
      expect(find.byKey(const ValueKey('return-review')), findsNothing);
    });

    testWidgets('without a path a pending review shows neither Ack nor Approve/Return', (t) async {
      await pump(
        t,
        _Api(assignmentsBody: [_asg()], verificationBody: _verif(path: '', submission: 1, reqs: [_req('review', 'pending')])),
      );
      expect(find.byKey(const ValueKey('ack-button')), findsNothing);
      expect(find.byKey(const ValueKey('approve-review')), findsNothing);
      expect(find.byKey(const ValueKey('return-review')), findsNothing);
    });

    testWidgets('after a return the same submission cannot be approved or returned again', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg()],
          verificationBody: _verif(completion: 'returned', submission: 1, reqs: [_req('review', 'returned', reason: 'fix it')]),
        ),
      );
      expect(find.byKey(const ValueKey('approve-review')), findsNothing);
      expect(find.byKey(const ValueKey('return-review')), findsNothing);
      expect(find.text('Returned for changes, waiting for resubmission'), findsOneWidget);
    });

    testWidgets('required checks and reference commands are separate lists', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg(kind: 'code', checks: [{'label': 'unit', 'command': 'go test ./parser'}, {'label': 'lint', 'command': 'golangci-lint run'}])],
          verificationBody: _verif(
            state: 'unverified',
            completion: 'incomplete',
            reqs: [_req('unit', 'pending', type: 'check')],
            checks: [
              {'label': 'unit', 'command': 'go test ./parser', 'state': 'failed'},
              {'label': 'lint', 'command': 'golangci-lint run', 'state': 'missing', 'informational': true},
            ],
          ),
        ),
      );
      expect(find.text('unit · failed'), findsOneWidget, reason: 'the required check shows its state');
      expect(find.textContaining('lint'), findsNWidgets(2), reason: 'the card and the reference list show it; neither as required');
      expect(find.text('Reference only, not required'), findsOneWidget);
      expect(find.textContaining('lint · missing'), findsNothing);
      expect(find.byKey(const ValueKey('approve-unit')), findsNothing, reason: 'a check is never approved by hand');
    });

    testWidgets('a report of N with a completion of N+1 shows no decision, says refreshing and refetches once', (t) async {
      final api = await pump(
        t,
        _Api(assignmentsBody: [_asg(submission: 1)], verificationBody: _verif(submission: 2, reqs: [_req('review', 'pending')])),
      );
      expect(find.byKey(const ValueKey('approve-review')), findsNothing);
      expect(find.byKey(const ValueKey('return-review')), findsNothing);
      expect(find.byKey(const ValueKey('decision-refreshing')), findsOneWidget);
      // A mismatch that persists refetches once for that snapshot, not in a loop.
      expect(api.assignmentCalls, lessThan(10));
    });

    testWidgets('a verdict for another assignment id gives no decision', (t) async {
      await pump(
        t,
        _Api(assignmentsBody: [_asg(submission: 2)], verificationBody: _verif(submission: 2, assignmentId: 'a9', reqs: [_req('review', 'pending')])),
      );
      expect(find.byKey(const ValueKey('approve-review')), findsNothing);
      expect(find.byKey(const ValueKey('return-review')), findsNothing);
      expect(find.byKey(const ValueKey('completion-section')), findsNothing, reason: 'another assignment completion is not shown here');
    });

    testWidgets('the card lists required checks and reference commands apart', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [
            _asg(kind: 'code', checks: [
              {'label': 'unit', 'command': 'go test ./parser'},
              {'label': 'lint', 'command': 'golangci-lint run'},
            ]),
          ],
          verificationBody: _verif(
            state: 'unverified',
            reqs: [_req('unit', 'pending', type: 'check')],
            checks: [
              {'label': 'unit', 'command': 'go test ./parser', 'state': 'missing'},
              {'label': 'lint', 'command': 'golangci-lint run', 'state': 'missing', 'informational': true},
            ],
          ),
        ),
      );
      final card = find.byKey(const ValueKey('assignment-card'));
      expect(find.descendant(of: card, matching: find.byKey(const ValueKey('card-reference-heading'))), findsOneWidget);
      expect(find.descendant(of: card, matching: find.textContaining('lint  golangci-lint run')), findsOneWidget);
      expect(find.descendant(of: card, matching: find.textContaining('unit  go test ./parser')), findsOneWidget);
    });

    testWidgets('a legacy card with only reference checks says none are required', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg(kind: 'research', checks: [{'label': 'unit', 'command': 'go test ./parser'}])],
          verificationBody: _verif(checks: [{'label': 'unit', 'command': 'go test ./parser', 'state': 'missing', 'informational': true}]),
        ),
      );
      final card = find.byKey(const ValueKey('assignment-card'));
      expect(find.descendant(of: card, matching: find.text('None required.')), findsOneWidget);
      expect(find.descendant(of: card, matching: find.byKey(const ValueKey('card-reference-heading'))), findsOneWidget);
    });

    testWidgets('a returned completion hides every decision control, and a resubmission reopens them', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg(submission: 2)],
          verificationBody: _verif(
            completion: 'returned',
            submission: 2,
            reqs: [_req('review', 'returned', reason: 'fix it'), _req('second', 'pending')],
          ),
        ),
      );
      expect(find.byKey(const ValueKey('approve-second')), findsNothing, reason: 'the other pending row is hidden too');
      expect(find.byKey(const ValueKey('return-second')), findsNothing);
      expect(find.byKey(const ValueKey('approve-review')), findsNothing);
      expect(find.byKey(const ValueKey('decision-refreshing')), findsNothing, reason: 'a return is not a snapshot mismatch');
    });

    testWidgets('after the cat resubmits, the open review is decidable again', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg(submission: 3)],
          verificationBody: _verif(submission: 3, reqs: [_req('review', 'pending')]),
        ),
      );
      expect(find.byKey(const ValueKey('approve-review')), findsOneWidget);
      expect(find.byKey(const ValueKey('return-review')), findsOneWidget);
    });

    testWidgets('a return whose message did not reach the cat shows a warning, not success', (t) async {
      final api = await pump(
        t,
        _Api(
          assignmentsBody: [_asg(submission: 2)],
          verificationBody: _verif(submission: 2, reqs: [_req('review', 'pending')]),
          reviewBody: {'decision': 'return', 'requirement': 'review', 'submission': 2, 'changed': true, 'delivered': false, 'warning': 'decision saved, message not delivered: offline'},
        ),
      );
      await t.tap(find.byKey(const ValueKey('return-review')));
      await t.pumpAndSettle();
      await t.enterText(find.byType(TextField), 'add the changelog');
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('return-confirm')));
      await t.pumpAndSettle();
      expect(api.reviews.single.$5, 'return');
      expect(find.text('decision saved, message not delivered: offline'), findsOneWidget);
      expect(find.text('Returned for changes'), findsNothing, reason: 'no success text for a warning');
    });

    testWidgets('a repeat of a recorded decision says so and does not show success', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg(submission: 2)],
          verificationBody: _verif(submission: 2, reqs: [_req('review', 'pending')]),
          reviewBody: {'decision': 'approve', 'requirement': 'review', 'submission': 2, 'changed': false, 'warning': 'already recorded; delivery not retried'},
        ),
      );
      await t.tap(find.byKey(const ValueKey('approve-review')));
      await t.pumpAndSettle();
      expect(find.text('already recorded; delivery not retried'), findsOneWidget);
      expect(find.text('Approved'), findsNothing);
    });

    testWidgets('a plain result shows success', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [_asg(submission: 2)],
          verificationBody: _verif(submission: 2, reqs: [_req('review', 'pending')]),
          reviewBody: {'decision': 'approve', 'requirement': 'review', 'submission': 2, 'changed': true},
        ),
      );
      await t.tap(find.byKey(const ValueKey('approve-review')));
      await t.pumpAndSettle();
      expect(find.text('Approved'), findsOneWidget);
    });

    testWidgets('no submission yet on the same assignment shows no controls and does not refetch', (t) async {
      final api = await pump(
        t,
        _Api(assignmentsBody: [_asg(submission: 0)], verificationBody: _verif(submission: 0, reqs: [_req('review', 'pending')])),
      );
      expect(find.text('No submission yet'), findsOneWidget);
      expect(find.byKey(const ValueKey('decision-refreshing')), findsNothing, reason: 'nothing to wait for');
      expect(find.byKey(const ValueKey('approve-review')), findsNothing);
      expect(find.byKey(const ValueKey('return-review')), findsNothing);
      expect(api.assignmentCalls, 1, reason: 'no snapshot mismatch, so no refetch');
    });

    testWidgets('two checks with the same command are each classified by their own verdict entry', (t) async {
      await pump(
        t,
        _Api(
          assignmentsBody: [
            _asg(kind: 'code', checks: [
              {'label': 'unit', 'command': 'go test ./...'},
              {'label': 'race', 'command': 'go test ./...'},
            ]),
          ],
          verificationBody: _verif(
            state: 'unverified',
            reqs: [_req('unit', 'pending', type: 'check')],
            checks: [
              {'label': 'unit', 'command': 'go test ./...', 'state': 'missing'},
              {'label': 'race', 'command': 'go test ./...', 'state': 'missing', 'informational': true},
            ],
          ),
        ),
      );
      final card = find.byKey(const ValueKey('assignment-card'));
      final required = find.descendant(of: card, matching: find.textContaining('unit  go test ./...'));
      final reference = find.descendant(of: card, matching: find.textContaining('race  go test ./...'));
      expect(required, findsOneWidget);
      expect(reference, findsOneWidget);
      expect(find.descendant(of: card, matching: find.byKey(const ValueKey('card-reference-heading'))), findsOneWidget);
      final refY = t.getTopLeft(find.byKey(const ValueKey('card-reference-heading'))).dy;
      expect(t.getTopLeft(required).dy, lessThan(refY), reason: 'unit is required, listed above the reference heading');
      expect(t.getTopLeft(reference).dy, greaterThan(refY), reason: 'race is reference, listed below the heading');
    });
  });
}
