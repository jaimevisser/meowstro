import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/assignment_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/center/agent/assignment_tab.dart';

/// A general assignment on its second submission: the first was returned by the supervisor, so its review is stale now.
Map<String, dynamic> _asg() => {
      'id': 'a1',
      'agent_id': 'k',
      'seq': 1,
      'goal': 'Write the migration guide',
      'kind': 'general',
      'state': 'active',
      'submission': 2,
      'requirements': [
        {'id': 'ev', 'type': 'evidence', 'label': 'Evidence'},
        {'id': 'pr', 'type': 'peer_review', 'label': 'Peer review', 'params': {'reviewer': 'rev'}},
        {'id': 'sup', 'type': 'supervisor_review', 'label': 'Supervisor review'},
        {'id': 'sign', 'type': 'human_signoff', 'label': 'Sign-off'},
      ],
      'evidence': [
        {'kind': 'file', 'ref': 'docs/migration.md'},
        {'kind': 'commit', 'ref': 'abc1234'},
      ],
      'reviews': [
        {'assignment_id': 'a1', 'submission': 1, 'requirement': 'sup', 'decision': 'return', 'by': 'Whiskers', 'note': 'add the table', 'at': 1},
      ],
    };

Map<String, dynamic> _req(String id, String type, String state, {String by = '', String reason = '', int submission = 2}) =>
    {'id': id, 'type': type, 'label': id, 'state': state, 'submission': submission, 'by': by, 'reason': reason, 'at': 0};

Map<String, dynamic> _verif({String completion = 'incomplete', List<Map<String, dynamic>> reqs = const []}) => {
      'state': 'unverified',
      'assignment_id': 'a1',
      'reasons': const <String>[],
      'checks': const <Map<String, dynamic>>[],
      'completion': {'state': completion, 'submission': 2, 'requirements': reqs, 'reasons': const <String>[], 'path': 'review'},
    };

/// The mixed set on submission 2: evidence satisfied, the other three open.
Map<String, dynamic> _mixed({String completion = 'incomplete'}) => _verif(completion: completion, reqs: [
      _req('ev', 'evidence', 'satisfied'),
      _req('pr', 'peer_review', 'pending'),
      _req('sup', 'supervisor_review', 'pending'),
      _req('sign', 'human_signoff', 'pending'),
    ]);

class _Api extends ApiClient {
  _Api({required this.verificationBody, Map<String, dynamic>? assignmentBody}) : assignmentBody = assignmentBody ?? _asg(), super('http://127.0.0.1:1', 'x');
  final Map<String, dynamic> verificationBody, assignmentBody;
  final reviews = <(String, String, int, String, String, String)>[];
  final signoffs = <(String, String, int, String, String, String)>[];

  @override
  Future<List<Assignment>> assignments(String id) async => [Assignment.fromJson(assignmentBody)];

  @override
  Future<Verification> verification(String id, {String? assignmentId}) async {
    if (assignmentId != null) return Verification.fromJson({'state': 'none'});
    return Verification.fromJson(verificationBody);
  }

  @override
  Future<ReviewResult> reviewAssignment(String agentId, String assignmentId, {required int submission, required String requirement, required String decision, String note = ''}) async {
    reviews.add((agentId, assignmentId, submission, requirement, decision, note));
    return ReviewResult.fromJson({'changed': true});
  }

  @override
  Future<ReviewResult> signoffAssignment(String agentId, String assignmentId, {required int submission, required String requirement, required String decision, String note = ''}) async {
    signoffs.add((agentId, assignmentId, submission, requirement, decision, note));
    return ReviewResult.fromJson({'changed': true});
  }
}

void main() {
  group('logic', () {
    final a = Assignment.fromJson(_asg());
    final signoff = RequirementState.fromJson(_req('sign', 'human_signoff', 'pending'));
    final peer = RequirementState.fromJson(_req('pr', 'peer_review', 'pending'));

    test('a human sign-off is decided on the current snapshot, a peer review never is', () {
      final v = Verification.fromJson(_mixed());
      expect(canDecide(a, v, signoff), isTrue);
      expect(isSignoff(signoff.type), isTrue);
      expect(canDecide(a, v, peer), isFalse, reason: 'a peer decides over MCP only');
    });

    test('a return closes the sign-off too: no decision on it while the completion is returned', () {
      final v = Verification.fromJson(_mixed(completion: 'returned'));
      expect(canDecide(a, v, signoff), isFalse);
      expect(awaitingSnapshot(a, v, signoff), isFalse, reason: 'closed is not waiting for a refetch');
    });

    test('a sign-off on another submission is waiting for the snapshot, never decided', () {
      final v = Verification.fromJson({..._mixed(), 'completion': {'state': 'incomplete', 'submission': 3, 'requirements': [_req('sign', 'human_signoff', 'pending')], 'path': 'review'}});
      expect(canDecide(a, v, signoff), isFalse);
      expect(awaitingSnapshot(a, v, signoff), isTrue);
    });

    test('a row that names another submission is not decidable and waits for a refetch; a row without one is not compared', () {
      final v = Verification.fromJson(_mixed());
      final stale = RequirementState.fromJson(_req('sign', 'human_signoff', 'pending', submission: 1));
      expect(canDecide(a, v, stale), isFalse);
      expect(awaitingSnapshot(a, v, stale), isTrue);
      final unnamed = RequirementState.fromJson(_req('sign', 'human_signoff', 'pending', submission: 0));
      expect(canDecide(a, v, unnamed), isTrue, reason: 'legacy rows without a submission are not compared');
    });

    test('labels: a closed requirement, waiting states, and a stale review', () {
      expect(requirementStatusText(signoff), 'Waiting for sign-off');
      expect(requirementStatusText(peer), 'Waiting for peer review');
      expect(requirementStatusText(signoff, closed: true), 'Closed by return');
      expect(evidenceKindText('commit'), 'Commit');
      final c = Completion.fromJson({'submission': 2});
      expect(isStaleReview(a.reviews.single, c), isTrue, reason: 'decided on submission 1, the completion is on 2');
    });

    test('the reviewer is shown by name when the cat is known, else as declared', () {
      expect(designatedReviewer(a, 'pr'), 'rev');
      expect(reviewerLabel('rev', [const Agent(id: 'rev', name: 'Reviewer Cat', status: 'idle')]), 'Reviewer Cat');
      expect(reviewerLabel('rev', const []), 'rev');
    });

    test('note is a claim kind of its own; an unknown kind is labelled unknown, never shown as its raw value', () {
      expect(evidenceKindText('note'), 'Note');
      expect(evidenceKindText('video'), 'Unknown kind');
    });

    test('evidence-only completion never reads as reviewed, even if the API says so; decided sets keep the API state', () {
      final evidenceOnly = Verification.fromJson({
        'state': 'reviewed',
        'completion': {'state': 'satisfied', 'submission': 2, 'requirements': [_req('ev', 'evidence', 'satisfied')]},
      });
      expect(displayVerificationState(evidenceOnly), 'unverified');
      final decided = Verification.fromJson({
        'state': 'reviewed',
        'completion': {'state': 'satisfied', 'submission': 2, 'requirements': [_req('sup', 'supervisor_review', 'satisfied'), _req('ev', 'evidence', 'satisfied')]},
      });
      expect(displayVerificationState(decided), 'reviewed');
    });
  });

  group('assignment tab, evidence kinds and reasons', () {
    testWidgets('a note claim shows its kind; an unknown kind is labelled unknown; the completion reason is shown', (t) async {
      t.view.physicalSize = const Size(1000, 1400);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      final body = _asg()
        ..['evidence'] = [
          {'kind': 'note', 'ref': 'checked by hand', 'note': 'only the diff was read'},
          {'kind': 'video', 'ref': 'clip.mp4'},
        ];
      final verification = {
        'state': 'unverified',
        'assignment_id': 'a1',
        'reasons': const <String>[],
        'checks': const <Map<String, dynamic>>[],
        'completion': {
          'state': 'satisfied',
          'submission': 2,
          'requirements': [_req('ev', 'evidence', 'satisfied')],
          'reasons': ['only evidence was claimed; nothing is verified'],
          'path': '',
        },
      };
      await t.pumpWidget(ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(_Api(verificationBody: verification, assignmentBody: body)),
          agentsProvider.overrideWith((ref) async => const []),
        ],
        child: const MaterialApp(home: Scaffold(body: AssignmentTab(Agent(id: 'k', name: 'Kit', status: 'idle')))),
      ));
      await t.pumpAndSettle();
      expect(find.text('Note'), findsOneWidget);
      expect(find.text('checked by hand'), findsOneWidget);
      expect(find.text('Unknown kind'), findsOneWidget);
      expect(find.text('clip.mp4'), findsOneWidget);
      expect(find.text('Note: only the diff was read'), findsOneWidget);
      expect(find.text('Claimed by the cat, not verified.'), findsOneWidget);
      expect(find.text('· only evidence was claimed; nothing is verified'), findsOneWidget);
      expect(find.text('Reviewed'), findsNothing);
      expect(find.text('Unverified'), findsOneWidget);
    });
  });

  group('assignment tab', () {
    Future<_Api> pump(WidgetTester t, Map<String, dynamic> verification) async {
      t.view.physicalSize = const Size(1000, 1400);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      final api = _Api(verificationBody: verification);
      await t.pumpWidget(ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(api),
          agentsProvider.overrideWith((ref) async => const [Agent(id: 'rev', name: 'Reviewer Cat', status: 'idle')]),
        ],
        child: const MaterialApp(home: Scaffold(body: AssignmentTab(Agent(id: 'k', name: 'Kit', status: 'idle')))),
      ));
      await t.pumpAndSettle();
      return api;
    }

    testWidgets('mixed evidence, peer and human assignment on a resubmission: claims, read-only peer, sign-off decidable', (t) async {
      final api = await pump(t, _mixed());

      expect(find.byKey(const ValueKey('evidence-list')), findsOneWidget);
      expect(find.text('Claimed by the cat, not verified.'), findsOneWidget);
      expect(find.text('File'), findsOneWidget);
      expect(find.text('docs/migration.md'), findsOneWidget);
      expect(find.text('Commit'), findsOneWidget);

      expect(find.text('Waiting for peer review'), findsOneWidget);
      expect(t.widget<Text>(find.byKey(const ValueKey('reviewer-pr'))).data, contains('Reviewer Cat'));
      expect(find.byKey(const ValueKey('approve-pr')), findsNothing, reason: 'the peer decides over MCP, not here');
      expect(find.byKey(const ValueKey('return-pr')), findsNothing);

      expect(find.text('Waiting for sign-off'), findsOneWidget);
      expect(find.text('Sign off'), findsOneWidget);
      expect(find.text('Approve'), findsOneWidget, reason: 'only the supervisor review says Approve');

      expect(find.byKey(const ValueKey('review-stale')), findsOneWidget, reason: 'the submission 1 return does not count');
      expect(find.textContaining('submission #1'), findsOneWidget);
      expect(api.reviews, isEmpty);
      expect(api.signoffs, isEmpty);
    });

    testWidgets('Sign off goes to the sign-off endpoint with the current submission, never to /review', (t) async {
      final api = await pump(t, _mixed());
      await t.tap(find.byKey(const ValueKey('approve-sign')));
      await t.pumpAndSettle();
      expect(api.signoffs, [('k', 'a1', 2, 'sign', 'approve', '')]);
      expect(api.reviews, isEmpty);
    });

    testWidgets('Return on a sign-off needs a note and goes to the sign-off endpoint', (t) async {
      final api = await pump(t, _mixed());
      await t.tap(find.byKey(const ValueKey('return-sign')));
      await t.pumpAndSettle();
      expect(t.widget<FilledButton>(find.byKey(const ValueKey('return-confirm'))).onPressed, isNull, reason: 'no note, no return');
      await t.enterText(find.byType(TextField), '  name the reviewer  ');
      await t.pumpAndSettle();
      await t.tap(find.byKey(const ValueKey('return-confirm')));
      await t.pumpAndSettle();
      expect(api.signoffs, [('k', 'a1', 2, 'sign', 'return', 'name the reviewer')]);
      expect(api.reviews, isEmpty);
    });

    testWidgets('the supervisor review still decides on /review, and only it', (t) async {
      final api = await pump(t, _mixed());
      await t.tap(find.byKey(const ValueKey('approve-sup')));
      await t.pumpAndSettle();
      expect(api.reviews, [('k', 'a1', 2, 'sup', 'approve', '')]);
      expect(api.signoffs, isEmpty);
    });

    testWidgets('a return closes the submission: no sign-off or approve control, open rows read as closed', (t) async {
      await pump(t, _verif(completion: 'returned', reqs: [
        _req('ev', 'evidence', 'satisfied'),
        _req('pr', 'peer_review', 'pending'),
        _req('sup', 'supervisor_review', 'returned', reason: 'add the table'),
        _req('sign', 'human_signoff', 'pending'),
      ]));
      expect(find.byKey(const ValueKey('approve-sign')), findsNothing);
      expect(find.byKey(const ValueKey('approve-sup')), findsNothing);
      expect(find.text('Closed by return'), findsNWidgets(2), reason: 'the open peer review and sign-off');
      expect(find.text('Returned for changes, waiting for resubmission'), findsOneWidget);
    });

    testWidgets('a row on another submission hides its controls and says Refreshing', (t) async {
      final api = await pump(t, _verif(reqs: [
        _req('ev', 'evidence', 'satisfied'),
        _req('pr', 'peer_review', 'pending'),
        _req('sup', 'supervisor_review', 'pending'),
        _req('sign', 'human_signoff', 'pending', submission: 1),
      ]));
      expect(find.byKey(const ValueKey('approve-sign')), findsNothing);
      expect(find.byKey(const ValueKey('decision-refreshing')), findsOneWidget);
      expect(api.signoffs, isEmpty);
    });
  });
}
