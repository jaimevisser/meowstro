import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/storage_logic.dart';
import 'package:meowstro/ui/settings/storage_cleanup_section.dart';

StorageUsage usageWith({bool withWork = true, int grace = 24}) => StorageUsage(
  totalBytes: 3000000000,
  dataDir: '/data',
  settings: StorageSettings(backupsKeep: 3, worktreeGraceHours: grace),
  categories: const [
    StorageCategory(key: 'db', path: '/data/meowstro.db', bytes: 200000000),
    StorageCategory(key: 'backups', path: '/data', bytes: 800000000),
    StorageCategory(key: 'worktrees', path: '/data/work', bytes: 2000000000),
  ],
  plan: StoragePlan(
    removeBytes: withWork ? 1200000000 : 0,
    backups: [
      const BackupFile(path: '/data/meowstro.db.pre-aaa.bak', bytes: 200000000, reason: 'newest'),
      if (withWork) const BackupFile(path: '/data/meowstro.db.pre-old.bak', bytes: 200000000, reason: 'older', remove: true),
      if (withWork) const BackupFile(path: '/data/meowstro.db.pre-old.bak-wal', bytes: 0, reason: 'companion', remove: true),
    ],
    worktrees: WorktreeReport(
      graceHours: grace,
      worktrees: [
        if (withWork) const WorktreeStatus(path: '/data/work/p/mochi', agentName: 'Mochi', reason: 'eligible', bytes: 1000000000),
        const WorktreeStatus(path: '/data/work/p/boss', agentName: 'Boss', reason: 'purrvisor', bytes: 5000),
        const WorktreeStatus(path: '/data/work/p/kit', agentName: 'Kit', reason: 'dirty', detail: '2 uncommitted or untracked file(s)', bytes: 7000),
      ],
    ),
  ),
);

class FakeStorageApi extends ApiClient {
  FakeStorageApi(this.current) : super('http://127.0.0.1:1', 'x');
  StorageUsage current;
  int cleanups = 0, usageCalls = 0;
  final puts = <StorageSettings>[];

  @override
  Future<StorageUsage> storageUsage() async {
    usageCalls++;
    return current;
  }

  @override
  Future<StorageCleanup> cleanupStorage() async {
    cleanups++;
    current = usageWith(withWork: false);
    return const StorageCleanup(
      bytesFreed: 1200000000,
      backups: PruneResult(backups: 1, files: 2, bytes: 200000000),
      worktrees: WorktreeSweep(removed: [RemovedWorktree(path: '/data/work/p/mochi', bytes: 1000000000)], bytesFreed: 1000000000),
    );
  }

  @override
  Future<StorageSettings> setStorageSettings(StorageSettings s) async {
    puts.add(s);
    return s;
  }
}

Future<FakeStorageApi> pump(WidgetTester t, StorageUsage u) async {
  t.view.physicalSize = const Size(1000, 900);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final api = FakeStorageApi(u);
  await t.pumpWidget(
    ProviderScope(
      overrides: [apiProvider.overrideWithValue(api)],
      child: const MaterialApp(
        home: Scaffold(body: SingleChildScrollView(child: StorageCleanupSection())),
      ),
    ),
  );
  await t.pumpAndSettle();
  return api;
}

void main() {
  group('storage logic', () {
    test('sizes', () {
      expect(storageBytes(850), '850 B');
      expect(storageBytes(2400), '2.4 KB');
      expect(storageBytes(12000000), '12 MB');
      expect(storageBytes(1300000000), '1.3 GB');
      expect(storageBytes(2000000000), '2 GB');
    });
    test('a worktree goes only when eligible and the grace period is on', () {
      const w = WorktreeStatus(path: '/w', reason: 'eligible');
      expect(worktreeGoes(const WorktreeReport(graceHours: 24), w), isTrue);
      expect(worktreeGoes(const WorktreeReport(graceHours: 0), w), isFalse);
      expect(worktreeGoes(const WorktreeReport(graceHours: 24), const WorktreeStatus(path: '/w', reason: 'unmerged')), isFalse);
    });
    test('confirm and done texts', () {
      final p = usageWith().plan;
      expect(cleanupConfirmText(p), startsWith('This removes 1 old database backup and 1 retired worktree (1.2 GB).'));
      expect(cleanupDoneText(const StorageCleanup()), 'Nothing to clean up.');
    });
    test('settings validation', () {
      expect(storageSettingsError('3', '24'), isNull);
      expect(storageSettingsError('0', '24'), isNotNull);
      expect(storageSettingsError('3', '-1'), isNotNull);
      expect(storageSettingsError('x', '0'), isNotNull);
    });
  });

  testWidgets('shows usage and the preview; Clean up now asks first, then cleans and refreshes', (t) async {
    final api = await pump(t, usageWith());
    expect(find.text('Database'), findsOneWidget);
    expect(find.text('Worktrees'), findsOneWidget);
    expect(find.text('3 GB'), findsOneWidget);
    expect(find.text('Would remove 1.2 GB:'), findsOneWidget);
    expect(find.text('meowstro.db.pre-old.bak'), findsOneWidget);
    expect(find.text('Mochi · mochi'), findsOneWidget);
    expect(find.text('Boss · boss'), findsNothing); // kept items are folded away

    await t.tap(find.byKey(const ValueKey('storage-show-kept')));
    await t.pumpAndSettle();
    expect(find.text('Boss · boss'), findsOneWidget);
    expect(find.text("a Purrvisor's worktree"), findsOneWidget);
    expect(find.text('uncommitted or untracked changes · 2 uncommitted or untracked file(s)'), findsOneWidget);

    // cancel: nothing happens
    await t.tap(find.byKey(const ValueKey('storage-cleanup')));
    await t.pumpAndSettle();
    expect(find.text('Clean up storage?'), findsOneWidget);
    await t.tap(find.text('Cancel'));
    await t.pumpAndSettle();
    expect(api.cleanups, 0);

    await t.tap(find.byKey(const ValueKey('storage-cleanup')));
    await t.pumpAndSettle();
    await t.tap(find.byKey(const ValueKey('storage-cleanup-confirm')));
    await t.pumpAndSettle();
    expect(api.cleanups, 1);
    expect(find.text('Freed 1.2 GB: 1 backup, 1 worktree.'), findsOneWidget);
    expect(find.text('Nothing to remove right now.'), findsOneWidget);
    expect(t.widget<FilledButton>(find.byKey(const ValueKey('storage-cleanup'))).onPressed, isNull);
  });

  testWidgets('with the grace period off an eligible worktree is not offered', (t) async {
    await pump(t, usageWith(grace: 0));
    expect(find.text('Mochi · mochi'), findsNothing);
    expect(find.text('meowstro.db.pre-old.bak'), findsOneWidget);
  });

  testWidgets('settings: invalid values are refused here, valid ones saved', (t) async {
    final api = await pump(t, usageWith());
    expect(t.widget<TextField>(find.byKey(const ValueKey('storage-keep'))).controller!.text, '3');
    expect(t.widget<TextField>(find.byKey(const ValueKey('storage-grace'))).controller!.text, '24');
    await t.enterText(find.byKey(const ValueKey('storage-keep')), '0');
    await t.tap(find.byKey(const ValueKey('storage-settings-save')));
    await t.pumpAndSettle();
    expect(find.text('Backups to keep must be a whole number from 1 to 100.'), findsOneWidget);
    expect(api.puts, isEmpty);
    await t.enterText(find.byKey(const ValueKey('storage-keep')), '5');
    await t.enterText(find.byKey(const ValueKey('storage-grace')), '48');
    await t.tap(find.byKey(const ValueKey('storage-settings-save')));
    await t.pumpAndSettle();
    expect(api.puts.single.toJson(), {'backups_keep': 5, 'worktree_grace_hours': 48});
    expect(find.text('Saved.'), findsOneWidget);
  });
}
