import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/replica_logic.dart';
import 'package:meowstro/state/sync_logic.dart';
import 'package:meowstro/ui/center/chat/composer.dart';
import 'package:meowstro/ui/left/cat_menu.dart';

Agent _replica({String status = 'idle'}) => Agent.fromJson({
      'id': 'k',
      'name': 'Kit',
      'status': status,
      'replica': true,
      'node_id': 'n2',
      'node_name': 'lab-box',
    });

MNode _node(String status) => MNode.fromJson({'id': 'n2', 'name': 'lab-box', 'status': status});

class _NoopApi extends ApiClient {
  _NoopApi() : super('http://127.0.0.1:1', 'x');
}

void main() {
  test('replica flag, blobs_pending and repos parse from the backend JSON', () {
    expect(_replica().replica, isTrue);
    expect(_replica().nodeName, 'lab-box');
    expect(Agent.fromJson({'id': 'a'}).replica, isFalse);

    final s = SyncStatus.fromJson({
      'node_id': 'n1',
      'blobs_pending': 2,
      'repos': [
        {'project_id': 'p1', 'name': 'meowstro', 'error': 'fetch refused'},
        {'project_id': 'p2', 'name': 'docs', 'diverged': ['main']},
      ],
    });
    expect(s.blobsPending, 2);
    expect(s.repos.map((r) => r.name), ['meowstro', 'docs']);
    expect(s.repos[1].diverged, ['main']);
    expect(replicaSyncLines(s).map((l) => l.text), [
      '2 replicated images waiting for bytes',
      'repo meowstro not synced: fetch refused',
      'repo docs differs from its peer (main left alone)',
    ]);
    expect(replicaSyncLines(const SyncStatus()), isEmpty);
  });

  test('a replica is greyed only while its known owner node is offline', () {
    expect(ownerOffline(_replica(), [_node('offline')]), isTrue);
    expect(ownerOffline(_replica(), [_node('online')]), isFalse);
    expect(ownerOffline(_replica(), const []), isFalse, reason: 'unknown owner is not greyed');
    expect(ownerOffline(const Agent(id: 'x', name: 'Local', nodeId: 'n2'), [_node('offline')]), isFalse);
  });

  test('withOwner puts the owner first for replicas only', () {
    expect(withOwner(_replica(), 'Kitchen · working'), 'on lab-box · Kitchen · working');
    expect(withOwner(const Agent(id: 'x', name: 'Local'), 'Kitchen'), 'Kitchen');
  });

  test('the cat menu greys Clear, Compact and Retire for a replica', () {
    final items = catMenuItems(_replica()).whereType<PopupMenuItem<CatAction>>().toList();
    final enabled = {for (final i in items) i.value: i.enabled};
    expect(enabled[CatAction.clear], isFalse);
    expect(enabled[CatAction.compact], isFalse);
    expect(enabled[CatAction.remove], isFalse);
    expect(enabled[CatAction.settings], isTrue, reason: 'settings stay readable');
  });

  testWidgets('a replica composer is read-only: no input, send, stop or attach', (t) async {
    t.view.physicalSize = const Size(1000, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(_NoopApi()),
        agentsProvider.overrideWith((_) => const <Agent>[]),
        nodesProvider.overrideWith((_) => const <MNode>[]),
        accountsProvider.overrideWith((_) => const <Account>[]),
        projectsProvider.overrideWith((_) => const <Project>[]),
        commandsProvider.overrideWith((ref, id) => const <Command>[]),
      ],
      child: MaterialApp(home: Scaffold(body: Composer(agent: _replica(status: 'working'), onLocalNote: (_) {}))),
    ));
    await t.pumpAndSettle();

    expect(t.widget<TextField>(find.byType(TextField)).enabled, isFalse);
    expect(find.text('Runs on lab-box. Read-only here.'), findsOneWidget);
    expect(find.byKey(const ValueKey('stop-cat')), findsNothing);
    expect(find.byKey(const ValueKey('attach-image')), findsNothing);
    final send = t.widget<IconButton>(find.ancestor(of: find.byTooltip('Send'), matching: find.byType(IconButton)));
    expect(send.onPressed, isNull);
  });
}
