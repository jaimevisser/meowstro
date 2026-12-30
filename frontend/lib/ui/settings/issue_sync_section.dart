import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/relative_time.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/theme.dart';

/// Project settings: import labelled GitHub/GitLab issues into the backlog (docs/api.md "Issue sync").
/// Every switch saves at once (PUT); nothing is imported until the user turns sync on.
class IssueSyncSection extends ConsumerStatefulWidget {
  final String projectId;
  const IssueSyncSection(this.projectId, {super.key});
  @override
  ConsumerState<IssueSyncSection> createState() => _IssueSyncSectionState();
}

class _IssueSyncSectionState extends ConsumerState<IssueSyncSection> {
  final label = TextEditingController();
  String? labelFor; // the saved label the field was last filled from
  bool busy = false;

  @override
  void dispose() {
    label.dispose();
    super.dispose();
  }

  Future<void> _put(Map<String, dynamic> body, {String? ok}) async {
    setState(() => busy = true);
    final notifier = ref.read(issueSyncProvider(widget.projectId).notifier);
    final api = ref.read(apiProvider);
    final saved = await guarded(context, () async => notifier.set(await api.putIssueSync(widget.projectId, body)), ok: ok);
    if (!saved && mounted) labelFor = null; // a refused label comes back as the saved one
    if (mounted) setState(() => busy = false);
  }

  Future<bool> _confirm(String title, String body, String action) async =>
      await showDialog<bool>(
        context: context,
        builder: (c) => AlertDialog(
          title: Text(title),
          content: Text(body),
          actions: [
            TextButton(key: const ValueKey('issue-sync-confirm-no'), onPressed: () => Navigator.pop(c, false), child: const Text('Cancel')),
            FilledButton(key: const ValueKey('issue-sync-confirm-yes'), onPressed: () => Navigator.pop(c, true), child: Text(action)),
          ],
        ),
      ) ??
      false;

  /// Saves the label. With sync on and items already imported, the node cancels the unclaimed ones of the old label: ask first.
  Future<void> _saveLabel(IssueSync s) async {
    if (busy) return;
    final v = label.text.trim();
    if (v == s.label) return;
    if (s.enabled && s.imported > 0 && !await _confirm('Change the label?', 'Changing the label cancels every unclaimed item imported under the old label.', 'Change label')) {
      return;
    }
    if (!mounted) return;
    await _put({'label': v}, ok: 'Saved');
  }

  Future<void> _labelOnly(bool v) async {
    if (busy) return;
    if (v && !await _confirm('Import on the label alone?', 'The token cannot verify who set the label, so anyone who can label an issue can put work on this backlog. Turn this on only if you trust everyone with triage rights.', 'Allow')) {
      return;
    }
    if (!mounted) return;
    await _put({'allow_label_only': v});
  }

  Future<void> _run() async {
    setState(() => busy = true);
    final notifier = ref.read(issueSyncProvider(widget.projectId).notifier);
    final api = ref.read(apiProvider);
    await guarded(context, () async => notifier.set(await api.runIssueSync(widget.projectId)));
    if (mounted) setState(() => busy = false);
  }

  @override
  Widget build(BuildContext context) {
    final async = ref.watch(issueSyncProvider(widget.projectId));
    final s = async.value;
    final head = const Text('Issue sync', style: TextStyle(fontWeight: FontWeight.w600));
    if (s == null) {
      return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        head,
        const SizedBox(height: 6),
        Text(async.hasError ? 'Could not read the issue sync status: ${async.error}' : 'Loading…', key: const ValueKey('issue-sync-loading'), style: const TextStyle(color: C.dim, fontSize: 12)),
      ]);
    }
    if (labelFor != s.label) {
      labelFor = s.label;
      label.text = s.label;
    }
    final upstream = s.repo.isEmpty ? '' : '${s.host.isEmpty ? s.provider : s.host}/${s.repo}';
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      head,
      const SizedBox(height: 4),
      Text('Open ${s.provider.isEmpty ? 'GitHub or GitLab' : s.provider} issues that carry the label become backlog items${upstream.isEmpty ? '' : ' (from $upstream)'}. Nothing is claimed or run by itself.', style: const TextStyle(color: C.dim, fontSize: 12)),
      SwitchListTile(key: const ValueKey('issue-sync-enabled'), value: s.enabled, onChanged: busy ? null : (v) => _put({'enabled': v}), title: const Text('Import labelled issues'), dense: true, contentPadding: EdgeInsets.zero),
      Row(crossAxisAlignment: CrossAxisAlignment.center, children: [
        Expanded(
          child: TextField(
            key: const ValueKey('issue-sync-label'),
            controller: label,
            decoration: const InputDecoration(labelText: 'Issue label', isDense: true),
            onSubmitted: (_) => _saveLabel(s),
          ),
        ),
        const SizedBox(width: 8),
        OutlinedButton(key: const ValueKey('issue-sync-label-save'), onPressed: busy ? null : () => _saveLabel(s), child: const Text('Save label')),
      ]),
      SwitchListTile(key: const ValueKey('issue-sync-comment-back'), value: s.commentBack, onChanged: busy ? null : (v) => _put({'comment_back': v}), title: const Text('Comment back on the issue'), subtitle: const Text('Off by default. When on, the done-comment posts the outcome text to the tracker, where others can read it.', style: TextStyle(fontSize: 11.5)), dense: true, contentPadding: EdgeInsets.zero),
      SwitchListTile(key: const ValueKey('issue-sync-label-only'), value: s.allowLabelOnly, onChanged: busy ? null : _labelOnly, title: const Text('Allow import on the label alone'), subtitle: const Text('Risky: if the token cannot see who set the label, anyone who can label an issue can put work on the backlog. Leave off unless you trust everyone with triage rights.', key: ValueKey('issue-sync-label-only-warning'), style: TextStyle(fontSize: 11.5, color: C.warn)), dense: true, contentPadding: EdgeInsets.zero),
      const SizedBox(height: 6),
      Wrap(spacing: 10, runSpacing: 6, crossAxisAlignment: WrapCrossAlignment.center, children: [
        FilledButton(key: const ValueKey('issue-sync-run'), onPressed: busy || !s.enabled ? null : _run, child: const Text('Sync now')),
        Text(s.lastRun > 0 ? 'Last run ${relTime(s.lastRun)}${s.lastOk ? '' : ' (failed)'}' : 'Never run', key: const ValueKey('issue-sync-last-run'), style: const TextStyle(color: C.dim, fontSize: 12)),
        if (s.lastRun > 0) Text('${s.imported} imported · ${s.skipped} skipped · ${s.closed} closed', key: const ValueKey('issue-sync-counts'), style: const TextStyle(color: C.dim, fontSize: 12)),
      ]),
      if (s.gateMode == 'unverified') _note('issue-sync-gate', s.gateNote.isEmpty ? 'Nothing is imported: the token cannot read who set the label. Allow import on the label alone, or use a token that can.' : s.gateNote, C.bad, Icons.error_outline),
      if (s.gateMode == 'label_only') _note('issue-sync-gate', s.gateNote, C.warn, Icons.warning_amber_outlined),
      if (s.truncated) _note('issue-sync-truncated', 'More than 1000 issues carry the label, so this run closed nothing. Narrow the label or close old issues.', C.warn, Icons.info_outline),
      if (s.lastError.isNotEmpty) _note('issue-sync-error', 'Last run failed: ${s.lastError}', C.bad, Icons.error_outline),
      if (s.writebackError.isNotEmpty) _note('issue-sync-writeback-error', 'Could not comment back: ${s.writebackError}', C.bad, Icons.error_outline),
    ]);
  }

  Widget _note(String key, String text, Color color, IconData icon) => Padding(
        padding: const EdgeInsets.only(top: 6),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Icon(icon, size: 15, color: color),
          const SizedBox(width: 6),
          Expanded(child: Text(text, key: ValueKey(key), style: TextStyle(color: color, fontSize: 12.5))),
        ]),
      );
}
