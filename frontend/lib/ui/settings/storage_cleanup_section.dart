import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/storage_logic.dart';
import 'package:meowstro/ui/theme.dart';

/// Settings → Storage: usage per category, what "Clean up now" would remove (and why the rest stays), the two
/// clean-up settings. docs/api.md `GET /storage/usage`, `POST /storage/cleanup`, `PUT /storage/settings`.
class StorageCleanupSection extends ConsumerStatefulWidget {
  const StorageCleanupSection({super.key});
  @override
  ConsumerState<StorageCleanupSection> createState() => _StorageCleanupSectionState();
}

class _StorageCleanupSectionState extends ConsumerState<StorageCleanupSection> {
  final keep = TextEditingController(), grace = TextEditingController();
  bool busy = false, showKept = false, filled = false;
  String? done, error, settingsNote;

  @override
  void dispose() {
    keep.dispose();
    grace.dispose();
    super.dispose();
  }

  Future<void> _cleanup(StoragePlan plan) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (c) => AlertDialog(
        title: const Text('Clean up storage?'),
        content: Text(cleanupConfirmText(plan)),
        actions: [
          TextButton(onPressed: () => Navigator.pop(c, false), child: const Text('Cancel')),
          FilledButton(key: const ValueKey('storage-cleanup-confirm'), onPressed: () => Navigator.pop(c, true), child: const Text('Clean up')),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    setState(() {
      busy = true;
      error = done = null;
    });
    try {
      final res = await ref.read(apiProvider).cleanupStorage();
      if (mounted) setState(() => done = cleanupDoneText(res));
      ref.invalidate(storageUsageProvider);
    } catch (e) {
      if (mounted) setState(() => error = '$e');
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  Future<void> _saveSettings() async {
    final err = storageSettingsError(keep.text, grace.text);
    if (err != null) {
      setState(() => settingsNote = err);
      return;
    }
    try {
      await ref
          .read(apiProvider)
          .setStorageSettings(StorageSettings(backupsKeep: int.parse(keep.text.trim()), worktreeGraceHours: int.parse(grace.text.trim())));
      if (mounted) setState(() => settingsNote = 'Saved.');
      ref.invalidate(storageUsageProvider);
    } catch (e) {
      if (mounted) setState(() => settingsNote = '$e');
    }
  }

  @override
  Widget build(BuildContext context) {
    final async = ref.watch(storageUsageProvider);
    return async.when(
      loading: () => const Padding(
        padding: EdgeInsets.all(12),
        child: Text('Measuring storage…', style: TextStyle(color: C.dim, fontSize: 12)),
      ),
      error: (e, _) => Text('Could not measure storage: $e', style: const TextStyle(color: C.bad, fontSize: 12)),
      data: (u) {
        if (!filled) {
          filled = true;
          keep.text = '${u.settings.backupsKeep}';
          grace.text = '${u.settings.worktreeGraceHours}';
        }
        return _body(u);
      },
    );
  }

  Widget _body(StorageUsage u) {
    final plan = u.plan;
    final goBackups = backupsToRemove(plan), goWorktrees = worktreesToRemove(plan);
    final keptWorktrees = plan.worktrees.worktrees.where((w) => !worktreeGoes(plan.worktrees, w)).toList();
    final keptBackups = plan.backups.where((f) => !f.remove && f.reason != 'companion').toList();
    final nothing = goBackups.isEmpty && goWorktrees.isEmpty && plan.removeBytes == 0;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            const Text('Usage', style: TextStyle(fontWeight: FontWeight.w600)),
            const SizedBox(width: 8),
            Text(
              storageBytes(u.totalBytes),
              key: const ValueKey('storage-total'),
              style: const TextStyle(color: C.dim, fontSize: 12),
            ),
            const Spacer(),
            TextButton.icon(
              key: const ValueKey('storage-refresh'),
              onPressed: busy ? null : () => ref.invalidate(storageUsageProvider),
              icon: const Icon(Icons.refresh, size: 14),
              label: const Text('Refresh'),
            ),
          ],
        ),
        const SizedBox(height: 4),
        for (final c in u.categories) _CategoryRow(c, u.totalBytes),
        const SizedBox(height: 16),
        const Text('Clean up', style: TextStyle(fontWeight: FontWeight.w600)),
        const SizedBox(height: 4),
        Text(
          'Removes database backups beyond the newest ${u.settings.backupsKeep} and the worktrees of retired kittens whose work is in the default branch, '
          'clean, and idle for ${u.settings.worktreeGraceHours} h. Purrvisor worktrees, unmerged or uncommitted work, repositories and account homes are never removed.',
          style: const TextStyle(color: C.dim, fontSize: 12),
        ),
        const SizedBox(height: 8),
        if (nothing)
          const Text('Nothing to remove right now.', key: ValueKey('storage-nothing'), style: TextStyle(fontSize: 12.5))
        else ...[
          Text('Would remove ${storageBytes(plan.removeBytes)}:', key: const ValueKey('storage-would-remove'), style: const TextStyle(fontSize: 12.5)),
          for (final f in goBackups) _ItemRow(Icons.history, _base(f.path), backupReason(f, u.settings.backupsKeep), f.bytes, remove: true),
          for (final w in goWorktrees) _ItemRow(Icons.folder_outlined, _worktreeTitle(w), worktreeReason(w), w.bytes, remove: true),
        ],
        const SizedBox(height: 8),
        Row(
          children: [
            FilledButton(
              key: const ValueKey('storage-cleanup'),
              onPressed: busy || nothing ? null : () => _cleanup(plan),
              child: Text(busy ? 'Cleaning up…' : 'Clean up now'),
            ),
            const SizedBox(width: 8),
            if (keptWorktrees.isNotEmpty || keptBackups.isNotEmpty)
              TextButton(
                key: const ValueKey('storage-show-kept'),
                onPressed: () => setState(() => showKept = !showKept),
                child: Text(showKept ? 'Hide what stays' : 'Show what stays (${keptWorktrees.length + keptBackups.length})'),
              ),
          ],
        ),
        if (done != null)
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Text(
              done!,
              key: const ValueKey('storage-done'),
              style: const TextStyle(color: C.ok, fontSize: 12.5),
            ),
          ),
        if (error != null)
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Text(error!, style: const TextStyle(color: C.bad, fontSize: 12.5)),
          ),
        if (showKept) ...[
          const SizedBox(height: 8),
          for (final f in keptBackups) _ItemRow(Icons.history, _base(f.path), backupReason(f, u.settings.backupsKeep), f.bytes),
          for (final w in keptWorktrees)
            _ItemRow(Icons.folder_outlined, _worktreeTitle(w), [worktreeReason(w), if (w.detail.isNotEmpty) w.detail].join(' · '), w.bytes),
        ],
        const SizedBox(height: 16),
        const Text('Clean-up settings', style: TextStyle(fontWeight: FontWeight.w600)),
        const SizedBox(height: 6),
        Row(
          crossAxisAlignment: CrossAxisAlignment.end,
          children: [
            SizedBox(
              width: 140,
              child: TextField(
                key: const ValueKey('storage-keep'),
                controller: keep,
                decoration: const InputDecoration(labelText: 'Backups to keep', isDense: true),
              ),
            ),
            const SizedBox(width: 12),
            SizedBox(
              width: 180,
              child: TextField(
                key: const ValueKey('storage-grace'),
                controller: grace,
                decoration: const InputDecoration(labelText: 'Worktree grace (hours, 0 = off)', isDense: true),
              ),
            ),
            const SizedBox(width: 12),
            OutlinedButton(key: const ValueKey('storage-settings-save'), onPressed: _saveSettings, child: const Text('Save')),
          ],
        ),
        if (settingsNote != null)
          Padding(
            padding: const EdgeInsets.only(top: 6),
            child: Text(settingsNote!, style: const TextStyle(color: C.dim, fontSize: 12)),
          ),
      ],
    );
  }
}

String _base(String p) => p.split('/').last;

String _worktreeTitle(WorktreeStatus w) => w.agentName.isEmpty ? _base(w.path) : '${w.agentName} · ${_base(w.path)}';

class _CategoryRow extends StatelessWidget {
  final StorageCategory c;
  final int total;
  const _CategoryRow(this.c, this.total);
  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(vertical: 3),
    child: Row(
      children: [
        SizedBox(width: 170, child: Text(categoryLabel(c.key), style: const TextStyle(fontSize: 12.5))),
        SizedBox(
          width: 120,
          child: ClipRRect(
            borderRadius: BorderRadius.circular(2),
            child: LinearProgressIndicator(value: total == 0 ? 0 : c.bytes / total, minHeight: 4, color: C.accent, backgroundColor: C.panel2),
          ),
        ),
        const SizedBox(width: 10),
        SizedBox(
          width: 70,
          child: Text(storageBytes(c.bytes), textAlign: TextAlign.right, style: const TextStyle(fontSize: 12.5)),
        ),
        const SizedBox(width: 10),
        Expanded(
          child: Text(
            c.path,
            overflow: TextOverflow.ellipsis,
            style: const TextStyle(color: C.dim, fontSize: 11, fontFamily: 'monospace'),
          ),
        ),
      ],
    ),
  );
}

class _ItemRow extends StatelessWidget {
  final IconData icon;
  final String title, why;
  final int bytes;
  final bool remove;
  const _ItemRow(this.icon, this.title, this.why, this.bytes, {this.remove = false});
  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.only(left: 4, top: 3, bottom: 3),
    child: Row(
      children: [
        Icon(icon, size: 14, color: remove ? C.warn : C.dim),
        const SizedBox(width: 6),
        Flexible(
          child: Text(title, overflow: TextOverflow.ellipsis, style: const TextStyle(fontSize: 12.5)),
        ),
        const SizedBox(width: 8),
        Text(storageBytes(bytes), style: const TextStyle(color: C.dim, fontSize: 12)),
        const SizedBox(width: 8),
        Expanded(
          child: Text(
            why,
            overflow: TextOverflow.ellipsis,
            style: const TextStyle(color: C.dim, fontSize: 12),
          ),
        ),
      ],
    ),
  );
}
