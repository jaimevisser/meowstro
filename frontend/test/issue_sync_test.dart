import 'dart:async';
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/backlog/backlog_tab.dart';
import 'package:meowstro/ui/settings/issue_sync_section.dart';
import 'package:flutter/services.dart';
import 'package:meowstro/ui/theme.dart';

typedef J = Map<String, dynamic>;

J status({bool enabled = false, String gate = '', String gateNote = '', String lastError = '', bool truncated = false, int lastRun = 0, bool labelOnly = false, bool commentBack = false, String label = 'meowstro'}) => {
      'project_id': 'p1',
      'enabled': enabled,
      'label': label,
      'state': 'open',
      'assignee': '',
      'comment_back': commentBack,
      'provider': 'github',
      'host': 'github.com',
      'repo': 'acme/app',
      'last_run': lastRun,
      'last_ok': lastError.isEmpty && lastRun > 0 ? lastRun : 0, // unix ms of the last good run, as the node sends it
      'last_error': lastError,
      'gate_mode': gate,
      'gate_note': gateNote,
      'allow_label_only': labelOnly,
      'truncated': truncated,
      'imported': lastRun > 0 ? 3 : 0,
      'skipped': 1,
      'closed': 2,
      'writeback_error': '',
    };

class Node implements HttpClientAdapter {
  final requests = <({String method, String path, Object? body})>[];
  J current = status();
  J? afterRun;
  Completer<void>? gate; // holds PUTs open
  List<J> items = [];
  @override
  void close({bool force = false}) {}
  ResponseBody _json(Object d, [int s = 200]) => ResponseBody.fromString(jsonEncode(d), s, headers: {'content-type': ['application/json']});
  @override
  Future<ResponseBody> fetch(RequestOptions o, Stream<Uint8List>? body, Future<void>? cancel) async {
    requests.add((method: o.method, path: o.path, body: o.data));
    if (o.path == '/projects/p1/issue-sync') {
      if (o.method == 'PUT') await gate?.future;
      if (o.method == 'PUT') current = {...current, ...(o.data as Map).cast<String, dynamic>()};
      return _json(current);
    }
    if (o.path == '/projects/p1/issue-sync/run') {
      if (afterRun != null) current = afterRun!;
      return _json(current);
    }
    if (o.path == '/projects/p1/backlog') return _json({'project_id': 'p1', 'items': items});
    return _json(<String, dynamic>{});
  }
}

ApiClient _api(Node n) => ApiClient('http://x', 't', dio: Dio()..httpClientAdapter = n);

Future<ProviderContainer> pump(WidgetTester t, Node n, Widget child, {Size size = const Size(900, 1200)}) async {
  t.view.physicalSize = size;
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  late ProviderContainer pc;
  await t.pumpWidget(ProviderScope(
    overrides: [apiProvider.overrideWithValue(_api(n)), agentsProvider.overrideWith((_) => const <Agent>[])],
    child: MaterialApp(home: Scaffold(body: SingleChildScrollView(child: Consumer(builder: (c, ref, _) {
      pc = ProviderScope.containerOf(c);
      return child;
    })))),
  ));
  await t.pumpAndSettle();
  return pc;
}

void main() {
  test('IssueSync and IssueRef JSON round-trip', () {
    final s = IssueSync.fromJson(status(enabled: true, gate: 'unverified', gateNote: 'why', lastRun: 5, truncated: true));
    expect(s.enabled && s.truncated, isTrue);
    expect(s.gateMode, 'unverified');
    expect(IssueSync.fromJson(s.toJson()).toJson(), s.toJson());
    expect(IssueSync.fromJson({}).label, 'meowstro'); // defaults
  });

  test('last_ok is the time of the last good run: the run failed when it is older than last_run', () {
    final ok = IssueSync.fromJson({'last_run': 2000, 'last_ok': 2000});
    expect(ok.lastOkAt, 2000);
    expect(ok.lastOk, isTrue);
    expect(IssueSync.fromJson({'last_run': 3000, 'last_ok': 2000}).lastOk, isFalse);
    expect(IssueSync.fromJson({'last_run': 0, 'last_ok': 0}).lastOk, isFalse); // never run
    expect(ok.toJson()['last_ok'], 2000);
    final i = BacklogItem.fromJson({'id': 'a', 'issue': {'provider': 'github', 'repo': 'acme/app', 'number': 12, 'url': 'https://github.com/acme/app/issues/12', 'note': 'closed upstream while claimed'}});
    expect(i.issue!.label, 'acme/app#12');
    expect(BacklogItem.fromJson(i.toJson()).issue!.note, 'closed upstream while claimed');
    expect(BacklogItem.fromJson({'id': 'b'}).issue, isNull);
  });

  test('typed client: paths and bodies', () async {
    final n = Node();
    final api = _api(n);
    expect((await api.issueSync('p1')).enabled, isFalse);
    expect((await api.putIssueSync('p1', {'enabled': true})).enabled, isTrue);
    await api.runIssueSync('p1');
    expect([for (final r in n.requests) '${r.method} ${r.path}'], ['GET /projects/p1/issue-sync', 'PUT /projects/p1/issue-sync', 'POST /projects/p1/issue-sync/run']);
    expect(n.requests[1].body, {'enabled': true});
  });

  testWidgets('settings: switches save at once, comment-back and label-only explain themselves', (t) async {
    final n = Node();
    await pump(t, n, const IssueSyncSection('p1'));
    expect(find.textContaining('posts the outcome text to the tracker'), findsOneWidget);
    expect(find.byKey(const ValueKey('issue-sync-label-only-warning')), findsOneWidget);
    expect(t.widget<FilledButton>(find.byKey(const ValueKey('issue-sync-run'))).onPressed, isNull); // off: nothing to run
    await t.tap(find.byKey(const ValueKey('issue-sync-enabled')));
    await t.pumpAndSettle();
    expect(n.requests.where((r) => r.method == 'PUT').single.body, {'enabled': true});
    expect(t.widget<FilledButton>(find.byKey(const ValueKey('issue-sync-run'))).onPressed, isNotNull);
    await t.enterText(find.byKey(const ValueKey('issue-sync-label')), ' bot ');
    await t.tap(find.byKey(const ValueKey('issue-sync-label-save')));
    await t.pumpAndSettle();
    expect(find.textContaining('cancels every unclaimed item'), findsNothing); // nothing imported yet: no question
    expect(n.requests.where((r) => r.method == 'PUT').last.body, {'label': 'bot'});
    await t.tap(find.byKey(const ValueKey('issue-sync-comment-back')));
    await t.pumpAndSettle();
    expect(n.requests.where((r) => r.method == 'PUT').last.body, {'comment_back': true});
  });

  testWidgets('Sync now shows the run status; upstream errors, unverified gate and truncation are visible', (t) async {
    final n = Node()..current = status(enabled: true);
    await pump(t, n, const IssueSyncSection('p1'));
    expect(find.text('Never run'), findsOneWidget);
    n.afterRun = status(enabled: true, lastRun: DateTime.now().millisecondsSinceEpoch, lastError: 'GitHub answered 401', gate: 'unverified', gateNote: 'Nothing is imported until the token can read events.', truncated: true);
    await t.tap(find.byKey(const ValueKey('issue-sync-run')));
    await t.pumpAndSettle();
    expect(n.requests.last.method, 'POST');
    expect(find.byKey(const ValueKey('issue-sync-last-run')), findsOneWidget);
    expect(find.textContaining('(failed)'), findsOneWidget);
    expect(find.text('3 imported · 1 skipped · 2 closed'), findsOneWidget);
    expect(find.text('Last run failed: GitHub answered 401'), findsOneWidget);
    expect(find.text('Nothing is imported until the token can read events.'), findsOneWidget);
    expect(find.textContaining('closed nothing'), findsOneWidget);
  });

  testWidgets('label_only gate is a warning with its note; issue_sync.updated replaces the status', (t) async {
    final n = Node()..current = status(enabled: true, gate: 'label_only', gateNote: 'Anyone who can label an issue can import.', labelOnly: true);
    final pc = await pump(t, n, const IssueSyncSection('p1'));
    expect(find.text('Anyone who can label an issue can import.'), findsOneWidget);
    expect(t.widget<Text>(find.byKey(const ValueKey('issue-sync-gate'))).style!.color, C.warn);
    pc.read(issueSyncProvider('p1').notifier).applyEvent(status(enabled: true, lastError: 'offline', lastRun: 1000));
    await t.pumpAndSettle();
    expect(find.text('Last run failed: offline'), findsOneWidget);
    expect(find.byKey(const ValueKey('issue-sync-gate')), findsNothing);
  });

  testWidgets('narrow settings section does not overflow', (t) async {
    final n = Node()..current = status(enabled: true, gate: 'unverified', gateNote: 'A long sentence about the token that cannot read events or permissions and why nothing is imported.', lastError: 'a long upstream error message that wraps', lastRun: 1000, truncated: true);
    await pump(t, n, const IssueSyncSection('p1'), size: const Size(320, 1400));
    expect(t.takeException(), isNull);
  });

  testWidgets('backlog row shows the issue badge and note; hand-written items have none', (t) async {
    final n = Node()
      ..items = [
        {'id': 'a', 'project_id': 'p1', 'text': 'From tracker', 'status': 'open', 'created_at': 1, 'issue': {'provider': 'github', 'repo': 'acme/app', 'number': 12, 'url': 'https://github.com/acme/app/issues/12', 'state': 'closed', 'note': 'closed upstream while claimed'}},
        {'id': 'b', 'project_id': 'p1', 'text': 'By hand', 'status': 'open', 'created_at': 2},
      ];
    await pump(t, n, const SizedBox(height: 700, child: BacklogTab('p1')), size: const Size(320, 900));
    expect(find.byKey(const ValueKey('issue-badge')), findsOneWidget);
    expect(find.text('acme/app#12'), findsOneWidget);
    expect(find.text('closed upstream while claimed'), findsOneWidget);
    expect(t.takeException(), isNull);
  });

  testWidgets('changing the label with imported items asks first; No sends nothing, Yes saves', (t) async {
    final n = Node()..current = status(enabled: true, lastRun: 1000);
    await pump(t, n, const IssueSyncSection('p1'));
    await t.enterText(find.byKey(const ValueKey('issue-sync-label')), 'bot');
    await t.tap(find.byKey(const ValueKey('issue-sync-label-save')));
    await t.pumpAndSettle();
    expect(find.text('Changing the label cancels every unclaimed item imported under the old label.'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('issue-sync-confirm-no')));
    await t.pumpAndSettle();
    expect(n.requests.where((r) => r.method == 'PUT'), isEmpty);
    // Enter asks the same question
    await t.testTextInput.receiveAction(TextInputAction.done);
    await t.pumpAndSettle();
    expect(find.textContaining('cancels every unclaimed item'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('issue-sync-confirm-yes')));
    await t.pumpAndSettle();
    expect(n.requests.where((r) => r.method == 'PUT').single.body, {'label': 'bot'});
  });

  testWidgets('allow import on the label alone needs confirmation; turning it off does not', (t) async {
    final n = Node();
    await pump(t, n, const IssueSyncSection('p1'));
    await t.tap(find.byKey(const ValueKey('issue-sync-label-only')));
    await t.pumpAndSettle();
    expect(find.textContaining('cannot verify who set the label'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('issue-sync-confirm-no')));
    await t.pumpAndSettle();
    expect(n.requests.where((r) => r.method == 'PUT'), isEmpty);
    expect(t.widget<SwitchListTile>(find.byKey(const ValueKey('issue-sync-label-only'))).value, isFalse);
    await t.tap(find.byKey(const ValueKey('issue-sync-label-only')));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('issue-sync-confirm-yes')));
    await t.pumpAndSettle();
    expect(n.requests.where((r) => r.method == 'PUT').single.body, {'allow_label_only': true});
    await t.tap(find.byKey(const ValueKey('issue-sync-label-only')));
    await t.pumpAndSettle();
    expect(find.byKey(const ValueKey('issue-sync-confirm-yes')), findsNothing);
    expect(n.requests.where((r) => r.method == 'PUT').last.body, {'allow_label_only': false});
  });

  testWidgets('Enter in the label field is ignored while a save is in flight', (t) async {
    final n = Node()..gate = Completer<void>();
    await pump(t, n, const IssueSyncSection('p1'));
    await t.tap(find.byKey(const ValueKey('issue-sync-comment-back'))); // PUT held open: busy
    await t.pump();
    await t.enterText(find.byKey(const ValueKey('issue-sync-label')), 'bot');
    await t.testTextInput.receiveAction(TextInputAction.done);
    await t.pump();
    expect(n.requests.where((r) => r.method == 'PUT').length, 1);
    n.gate!.complete();
    await t.pumpAndSettle();
    expect(n.requests.where((r) => r.method == 'PUT').length, 1);
  });
}
