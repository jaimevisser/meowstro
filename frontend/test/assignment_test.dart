import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/assignment_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/center/agent/assignment_tab.dart';

Map<String, dynamic> _assignment({String id = 'a1', int seq = 1, String kind = 'code', String state = 'active', Map<String, dynamic>? ack}) => {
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
};

class _FakeApi extends ApiClient {
  _FakeApi({this.assignmentsBody, this.verificationBody, this.verificationError, this.assignmentsError}) : super('http://127.0.0.1:1', 'x');
  final List<Map<String, dynamic>>? assignmentsBody;
  final Map<String, dynamic>? verificationBody;
  final Object? verificationError, assignmentsError;
  final acks = <(String, String, String)>[];

  @override
  Future<List<Assignment>> assignments(String id) async {
    if (assignmentsError != null) throw assignmentsError!;
    return (assignmentsBody ?? const []).map(Assignment.fromJson).toList();
  }

  @override
  Future<Verification> verification(String id) async {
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

    test('only an open review or research that is not yet reviewed can be acknowledged', () {
      final review = Assignment.fromJson(_assignment(kind: 'review'));
      const unverified = Verification(state: 'unverified');
      expect(canAcknowledge(review, unverified), isTrue);
      expect(canAcknowledge(Assignment.fromJson(_assignment()), unverified), isFalse, reason: 'code verifies on checks only');
      expect(canAcknowledge(review, const Verification(state: 'reviewed')), isFalse);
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
      expect(find.text('idle · Done with the parser'), findsOneWidget);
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
      final api = await pump(t, kind: 'review', verification: {'state': 'unverified'});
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
}
