import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/sync_logic.dart';
import 'package:meowstro/ui/common/labeled.dart';
import 'package:meowstro/ui/common/pill.dart';
import 'package:meowstro/ui/settings/add_node_dialog.dart';
import 'package:meowstro/ui/home.dart';
import 'package:meowstro/ui/settings/settings_screen.dart';
import 'package:meowstro/ui/settings/spawn_screen.dart';

const _now = 1700000000000;

SyncPeer _peer({
  int okAt = 0,
  String error = '',
  bool syncing = false,
  String status = 'online',
}) => SyncStatus.fromJson({
  'node_id': 'n1',
  'peers': [
    {
      'node_id': 'n2',
      'name': 'lab-box',
      'status': status,
      'memory': {
        'tip': 'abc',
        'ok_at': okAt,
        'attempt_at': okAt,
        'error': error,
        'syncing': syncing,
      },
      'ops': null,
    },
  ],
}).peers.single;

Map<String, dynamic> _statusJson({int? okAt, String error = ''}) => {
  'node_id': 'n1',
  'peers': [
    {
      'node_id': 'n2',
      'name': 'lab-box',
      'status': 'online',
      'memory': {
        'tip': 'abc',
        'ok_at': okAt ?? DateTime.now().millisecondsSinceEpoch - 12000,
        'attempt_at': 0,
        'error': error,
        'syncing': false,
      },
      'ops': null,
    },
  ],
};

class _Sync extends ApiClient {
  _Sync(Map<String, dynamic> status)
    : _status = SyncStatus.fromJson(status),
      super('http://127.0.0.1:1', 'x');
  SyncStatus _status;
  int reads = 0, runs = 0;
  set status(SyncStatus s) => _status = s;
  @override
  Future<SyncStatus> syncStatus() async {
    reads++;
    return _status;
  }

  @override
  Future<SyncStatus> syncRun() async {
    runs++;
    return _status;
  }

  void Function(String)? onRemove;
  Object? addError;
  @override
  Future<void> addNode(String url, {String? key}) async {
    if (addError != null) throw addError!;
  }
  @override
  Future<void> removeNode(String id) async => onRemove?.call(id);
}

class _Tab extends SettingsTabNotifier {
  _Tab(this.v);
  final int v;
  @override
  int build() => v;
}

void main() {
  group('sync line', () {
    test('a successful pull reads "memory synced N s ago"', () {
      final l = syncLineFor(_peer(okAt: _now - 12000), _now);
      expect(l.text, 'memory synced 12 s ago');
      expect(l.tone, SyncTone.ok);
      expect(l.dim, isFalse);
    });

    test('never synced reads "memory not synced yet"', () {
      expect(syncLineFor(_peer(), _now).text, 'memory not synced yet');
    });

    test('an error keeps the last successful sync time', () {
      final l = syncLineFor(
        _peer(okAt: _now - 5 * 60000, error: 'peer unreachable'),
        _now,
      );
      expect(l.text, 'memory sync failed: peer unreachable · synced 5 min ago');
      expect(l.tone, SyncTone.failed);
    });

    test('syncing wins over a previous error and shows the last sync', () {
      final l = syncLineFor(
        _peer(okAt: _now - 2 * 3600000, error: 'boom', syncing: true),
        _now,
      );
      expect(l.tone, SyncTone.syncing);
      expect(l.text, 'memory syncing… (synced 2 h ago)');
    });

    test('an offline peer is greyed but keeps its last sync time', () {
      final l = syncLineFor(
        _peer(okAt: _now - 86400000 * 3, status: 'offline'),
        _now,
      );
      expect(l.text, 'memory synced 3 d ago');
      expect(l.dim, isTrue);
    });

    test('ages step from seconds to minutes, hours and days', () {
      expect(syncAgo(_now - 59000, _now), '59 s ago');
      expect(syncAgo(_now - 60000, _now), '1 min ago');
      expect(syncAgo(_now - 3600000, _now), '1 h ago');
      expect(syncAgo(_now - 86400000, _now), '1 d ago');
      expect(syncAgo(_now + 5000, _now), '0 s ago');
    });
  });

  group('shared-table ops line', () {
    SyncPeer withOps(Map<String, dynamic> ops, {String status = 'online'}) =>
        SyncStatus.fromJson({
          'node_id': 'n1',
          'peers': [
            {
              'node_id': 'n2',
              'name': 'lab-box',
              'status': status,
              'memory': {
                'tip': '',
                'ok_at': 0,
                'attempt_at': 0,
                'error': '',
                'syncing': false,
              },
              'ops': ops,
            },
          ],
        }).peers.single;

    test('reads the synced time, changes behind and needs resync', () {
      final lines = opsLinesFor(
        withOps({
          'ok_at': _now - 3 * 60000,
          'behind': 4,
          'needs_resync': true,
          'error': '',
        }),
        _now,
      ).map((l) => l.text).toList();
      expect(lines, [
        'projects & canvas synced 3 min ago',
        '4 changes behind',
        'needs a full resync',
      ]);
    });

    test('never synced and caught up has no behind line', () {
      final lines = opsLinesFor(
        withOps({'ok_at': 0, 'behind': 0, 'needs_resync': false, 'error': ''}),
        _now,
      );
      expect(lines.map((l) => l.text), ['projects & canvas not synced yet']);
    });

    test('an error shows its message, clock skew included', () {
      final l = opsLinesFor(
        withOps({
          'ok_at': _now - 12000,
          'behind': 0,
          'needs_resync': false,
          'error': 'op from n3 is 5 min ahead of this node\'s clock',
        }),
        _now,
      ).last;
      expect(l.tone, SyncTone.failed);
      expect(
        l.text,
        'projects & canvas sync failed: op from n3 is 5 min ahead of this node\'s clock',
      );
    });

    test(
      'before stage 2 answers (ops null) there is no ops line; offline dims it',
      () {
        expect(opsLinesFor(_peer(), _now), isEmpty);
        final l = opsLinesFor(
          withOps({'ok_at': _now - 1000}, status: 'offline'),
          _now,
        ).single;
        expect(l.dim, isTrue);
      },
    );

    test('parked changes parse and read with the count', () {
      final s = SyncStatus.fromJson({
        'node_id': 'n1',
        'peers': const [],
        'parked': [
          {
            'origin': 'n2',
            'seq': 7,
            'table': 'canvas_item',
            'pk': 'c1',
            'error': 'FOREIGN KEY constraint failed',
            'at': _now,
          },
        ],
      });
      expect(s.parked.single.table, 'canvas_item');
      expect(s.parked.single.seq, 7);
      expect(parkedText(1), '1 change could not be applied');
      expect(parkedText(3), '3 changes could not be applied');
    });
  });

  testWidgets('Cat Trees shows the peer sync line and Sync now runs one pull', (
    t,
  ) async {
    final api = _Sync(_statusJson());
    t.view.physicalSize = const Size(1400, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(
      ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(api),
          settingsTabProvider.overrideWith(() => _Tab(2)),
          nodesProvider.overrideWith(
            (_) => const [
              MNode(id: 'n1', name: 'macbook', isSelf: true),
              MNode(id: 'n2', name: 'lab-box', status: 'online'),
            ],
          ),
          accountsProvider.overrideWith((_) => const <Account>[]),
          providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
          toysProvider.overrideWith((_) => const ToyCatalog([], {})),
          usageProvider.overrideWith((_) => const <Usage>[]),
          pairingProvider.overrideWith(
            (_) async => {'enabled': false, 'key': ''},
          ),
          generalContextProvider.overrideWith((_) async => ''),
        ],
        child: const MaterialApp(home: Scaffold(body: SettingsScreen())),
      ),
    );
    await t.pumpAndSettle();

    expect(find.byKey(const ValueKey('sync-line-n1')), findsNothing);
    expect(
      t.widget<Text>(find.byKey(const ValueKey('sync-line-n2'))).data,
      matches(RegExp(r'^memory synced \d+ s ago$')),
    );

    api.status = SyncStatus.fromJson(_statusJson(error: 'peer unreachable'));
    await t.tap(find.byKey(const ValueKey('sync-now')));
    await t.pumpAndSettle();
    expect(api.runs, 1);
    expect(
      t.widget<Text>(find.byKey(const ValueKey('sync-line-n2'))).data,
      startsWith('memory sync failed: peer unreachable'),
    );
  });

  testWidgets('a sync.updated event refetches the sync status', (t) async {
    final api = _Sync(_statusJson());
    final events = StreamController<ApiEvent>.broadcast();
    final status = StreamController<bool>.broadcast();
    addTearDown(() {
      events.close();
      status.close();
    });
    await t.pumpWidget(
      ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(api),
          eventStreamProvider.overrideWithValue(events.stream),
          wsStatusProvider.overrideWithValue(status.stream),
        ],
        child: MaterialApp(
          home: LiveSync(
            child: Consumer(
              builder: (ctx, ref, _) {
                final s = ref.watch(syncStatusProvider).value;
                return Text(
                  s == null
                      ? 'loading'
                      : 'peers ${s.peers.length} ${s.peers.single.memory.error}',
                );
              },
            ),
          ),
        ),
      ),
    );
    await t.pumpAndSettle();
    expect(find.text('peers 1 '), findsOneWidget);
    final readsBefore = api.reads;

    api.status = SyncStatus.fromJson(_statusJson(error: 'boom'));
    events.add(
      const ApiEvent(id: '1', type: 'sync.updated', payload: {'node_id': 'n2'}),
    );
    await t.pumpAndSettle();
    expect(api.reads, greaterThan(readsBefore));
    expect(find.text('peers 1 boom'), findsOneWidget);
  });

  testWidgets('Cat Trees lists parked changes on tap', (t) async {
    final api = _Sync({
      'node_id': 'n1',
      'peers': const [],
      'parked': [
        {
          'origin': 'n2',
          'seq': 7,
          'table': 'canvas_item',
          'pk': 'c1',
          'error': 'FOREIGN KEY constraint failed',
          'at': 0,
        },
      ],
    });
    t.view.physicalSize = const Size(1400, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(
      ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(api),
          settingsTabProvider.overrideWith(() => _Tab(2)),
          nodesProvider.overrideWith(
            (_) => const [MNode(id: 'n2', name: 'lab-box', status: 'online')],
          ),
          accountsProvider.overrideWith((_) => const <Account>[]),
          providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
          toysProvider.overrideWith((_) => const ToyCatalog([], {})),
          usageProvider.overrideWith((_) => const <Usage>[]),
          pairingProvider.overrideWith(
            (_) async => {'enabled': false, 'key': ''},
          ),
          generalContextProvider.overrideWith((_) async => ''),
        ],
        child: const MaterialApp(home: Scaffold(body: SettingsScreen())),
      ),
    );
    await t.pumpAndSettle();

    expect(find.text('1 change could not be applied'), findsOneWidget);
    await t.tap(find.byKey(const ValueKey('parked-changes')));
    await t.pumpAndSettle();
    expect(find.text('canvas_item · c1'), findsOneWidget);
    expect(
      find.textContaining('FOREIGN KEY constraint failed'),
      findsOneWidget,
    );
    expect(find.textContaining('from lab-box · seq 7'), findsOneWidget);
  });

  testWidgets('Spawn is disabled for a project with no replica', (t) async {
    t.view.physicalSize = const Size(1400, 1000);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(
      ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(_Sync(_statusJson())),
          projectsProvider.overrideWith(
            (_) => const [Project(id: 'p1', name: 'meowstro')],
          ),
          accountsProvider.overrideWith((_) => const <Account>[]),
          nodesProvider.overrideWith((_) => const <MNode>[]),
          providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
          toysProvider.overrideWith((_) => const ToyCatalog([], {})),
          usageProvider.overrideWith((_) => const <Usage>[]),
        ],
        child: const MaterialApp(home: Scaffold(body: SpawnScreen())),
      ),
    );
    await t.pumpAndSettle();

    expect(
      t.widget<FilledButton>(find.byKey(const ValueKey('spawn-cat'))).onPressed,
      isNotNull,
    );
    await t.tap(find.descendant(of: find.byType(Labeled).at(1), matching: find.byType(DropdownButtonFormField<String>)));
    await t.pumpAndSettle();
    await t.tap(find.text('meowstro').last);
    await t.pumpAndSettle();
    expect(find.text(noRepoHint), findsOneWidget);
    expect(
      t.widget<FilledButton>(find.byKey(const ValueKey('spawn-cat'))).onPressed,
      isNull,
    );
  });

  group('node keys', () {
    test('a peer carries its fingerprint, key state, registration and secrets', () {
      final p = SyncStatus.fromJson({
        'node_id': 'n1',
        'peers': [
          {
            'node_id': 'n2',
            'name': 'lab-box',
            'status': 'online',
            'fingerprint': 'ab12 cd34',
            'key_changed': true,
            'registered': true,
            'memory': {'tip': '', 'ok_at': 0, 'attempt_at': 0, 'error': '', 'syncing': false},
            'secrets': {'ok_at': 1, 'applied': 3, 'deferred': 2, 'error': ''},
          },
        ],
        'secrets_missing': 4,
      });
      final peer = p.peer('n2')!;
      expect(peer.fingerprint, 'ab12 cd34');
      expect(peer.keyChanged, isTrue);
      expect(peer.registered, isTrue);
      expect(peer.secrets.deferred, 2);
      expect(p.secretsMissing, 4);
      expect(MNode.fromJson({'id': 'n2', 'fingerprint': 'ab12', 'key_changed': true}).keyChanged, isTrue);
    });

    test('a changed identity and deferred secrets get their own lines', () {
      expect(peerKeyLines(_peer()), isEmpty);
      final lines = peerKeyLines(SyncStatus.fromJson({
        'node_id': 'n1',
        'peers': [
          {'node_id': 'n2', 'name': 'lab-box', 'status': 'offline', 'key_changed': true, 'secrets': {'deferred': 1}},
        ],
      }).peers.single);
      expect(lines.map((l) => l.text), [keyChangedText, secretsPendingText]);
      expect(lines[1].dim, isTrue, reason: 'greyed while the peer is offline');
    });

    test('the unpair warning says the removed node keeps its secrets and names the next steps', () {
      final w = unpairWarning('lab-box');
      expect(w, contains('keeps the secrets it already received'));
      expect(w, contains('Rotate those on the other nodes'));
      expect(w, contains('remove lab-box on every node'));
    });

    testWidgets('Cat Trees shows the fingerprint, the key error and the secrets line', (t) async {
      final api = _Sync({
        'node_id': 'n1',
        'peers': [
          {
            'node_id': 'n2',
            'name': 'lab-box',
            'status': 'online',
            'key_changed': true,
            'memory': {'tip': '', 'ok_at': 0, 'attempt_at': 0, 'error': '', 'syncing': false},
            'secrets': {'deferred': 1},
          },
        ],
        'secrets_missing': 2,
      });
      t.view.physicalSize = const Size(1400, 900);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      await t.pumpWidget(
        ProviderScope(
          overrides: [
            apiProvider.overrideWithValue(api),
            settingsTabProvider.overrideWith(() => _Tab(2)),
            nodesProvider.overrideWith(
              (_) => const [
                MNode(id: 'n1', name: 'macbook', isSelf: true, fingerprint: 'aaaa bbbb'),
                MNode(id: 'n2', name: 'lab-box', status: 'online', fingerprint: 'cccc dddd', keyChanged: true),
              ],
            ),
            accountsProvider.overrideWith((_) => const <Account>[]),
            providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
            toysProvider.overrideWith((_) => const ToyCatalog([], {})),
            usageProvider.overrideWith((_) => const <Usage>[]),
            pairingProvider.overrideWith((_) async => {'enabled': false, 'key': ''}),
            generalContextProvider.overrideWith((_) async => ''),
          ],
          child: const MaterialApp(home: Scaffold(body: SettingsScreen())),
        ),
      );
      await t.pumpAndSettle();

      expect(find.byKey(const ValueKey('fingerprint-n1')), findsOneWidget);
      expect(t.widget<Pill>(find.byKey(const ValueKey('fingerprint-n2'))).text, 'fingerprint cccc dddd');
      expect(find.byKey(const ValueKey('key-changed-n2')), findsOneWidget);
      expect(find.byKey(const ValueKey('secrets-pending')), findsOneWidget);
      expect(find.text(secretsPendingText), findsNWidgets(2));
    });

    testWidgets('Remove asks first, warns about kept secrets, then calls DELETE /nodes/{id}', (t) async {
      final api = _Sync({'node_id': 'n1', 'peers': []});
      final removed = <String>[];
      api.onRemove = removed.add;
      t.view.physicalSize = const Size(1400, 900);
      t.view.devicePixelRatio = 1;
      addTearDown(t.view.reset);
      await t.pumpWidget(
        ProviderScope(
          overrides: [
            apiProvider.overrideWithValue(api),
            settingsTabProvider.overrideWith(() => _Tab(2)),
            nodesProvider.overrideWith((_) => const [MNode(id: 'n2', name: 'lab-box', status: 'online')]),
            accountsProvider.overrideWith((_) => const <Account>[]),
            providerInfosProvider.overrideWith((_) => const <ProviderInfo>[]),
            toysProvider.overrideWith((_) => const ToyCatalog([], {})),
            usageProvider.overrideWith((_) => const <Usage>[]),
            pairingProvider.overrideWith((_) async => {'enabled': false, 'key': ''}),
            generalContextProvider.overrideWith((_) async => ''),
          ],
          child: const MaterialApp(home: Scaffold(body: SettingsScreen())),
        ),
      );
      await t.pumpAndSettle();

      await t.tap(find.byTooltip('Remove (unpair)'));
      await t.pumpAndSettle();
      expect(find.text(unpairWarning('lab-box')), findsOneWidget);
      expect(removed, isEmpty);
      await t.tap(find.text('Remove'));
      await t.pumpAndSettle();
      expect(removed, ['n2']);
    });
  });

  testWidgets('pairing a node with a changed identity says so instead of a raw error', (t) async {
    final api = _Sync({'node_id': 'n1', 'peers': []});
    api.addError = ApiException('identity changed', status: 409, code: 'key_changed');
    t.view.physicalSize = const Size(1400, 900);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    await t.pumpWidget(ProviderScope(
      overrides: [apiProvider.overrideWithValue(api), nodesProvider.overrideWith((_) => const <MNode>[])],
      child: const MaterialApp(home: Scaffold(body: AddNodeDialog())),
    ));
    await t.tap(find.text('Pair'));
    await t.pump();
    expect(find.text(keyChangedPairText), findsOneWidget);
  });
}
