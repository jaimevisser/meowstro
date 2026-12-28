import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/changes_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/right/changes_list.dart';
import 'package:meowstro/ui/theme.dart';

/// Classifies a unified-diff line for coloring.
enum DiffKind { add, del, hunk, meta, context }

DiffKind classifyDiffLine(String l) {
  if (l.startsWith('@@')) return DiffKind.hunk;
  if (l.startsWith('+++') || l.startsWith('---') || l.startsWith('diff ') || l.startsWith('index ')) return DiffKind.meta;
  if (l.startsWith('+')) return DiffKind.add;
  if (l.startsWith('-')) return DiffKind.del;
  return DiffKind.context;
}

class DiffPane extends ConsumerWidget {
  final String agentId;
  const DiffPane(this.agentId, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final api = ref.watch(apiProvider);
    final agent = ref.watch(agentsProvider).value?.where((a) => a.id == agentId).firstOrNull;
    final sel = ref.watch(selectionProvider.select((s) => (s.diffPath, s.diffLayer)));
    final path = sel.$1;
    final layer = sel.$2;
    final files = ref.watch(changesProvider(agentId));
    final diff = ref.watch(diffProvider(DiffQuery(agentId, path, layer)));
    final nav = ref.read(selectionProvider.notifier);
    // a replica's worktree lives on its owner node: nothing to diff, merge or commit here
    if (agent?.replica ?? false) {
      return Container(
        color: C.panel,
        alignment: Alignment.center,
        padding: const EdgeInsets.all(16),
        child: Text('Changes are on ${agent!.nodeName.isEmpty ? 'another cat tree' : agent.nodeName}. Review them there.', key: const ValueKey('replica-changes'), textAlign: TextAlign.center, style: const TextStyle(color: C.dim)),
      );
    }
    // the change set is authoritative once loaded; until then the agent's summary
    final nothing = files.hasValue ? nothingToReviewSet(files.value!) : nothingToReview(agent);

    if (nothing) {
      return Container(
        color: C.panel,
        child: Column(children: [
          Container(
            height: 44,
            padding: const EdgeInsets.symmetric(horizontal: 12),
            decoration: const BoxDecoration(border: Border(bottom: BorderSide(color: C.line))),
            child: Row(children: [
              const Icon(Icons.difference_outlined, size: 17, color: C.dim),
              const SizedBox(width: 6),
              Expanded(child: Text('Changes${agent != null ? ' · ${agent.name}' : ''}', style: const TextStyle(fontWeight: FontWeight.w600))),
              TinyIcon(Icons.refresh, 'Refresh', () {
                ref.invalidate(changesProvider(agentId));
                ref.invalidate(agentsProvider);
              }),
            ]),
          ),
          const Expanded(child: Center(child: Text(nothingToReviewText, key: ValueKey('nothing-to-review'), style: TextStyle(color: C.dim)))),
        ]),
      );
    }

    final cs = files.value;
    return Container(
      color: C.panel,
      child: Column(children: [
        Container(
          height: 44,
          padding: const EdgeInsets.symmetric(horizontal: 12),
          decoration: const BoxDecoration(border: Border(bottom: BorderSide(color: C.line))),
          child: Row(children: [
            const Icon(Icons.difference_outlined, size: 17, color: C.dim),
            const SizedBox(width: 6),
            Expanded(child: Text('Changes${agent != null ? ' · ${agent.name}' : ''}', style: const TextStyle(fontWeight: FontWeight.w600))),
            TinyIcon(Icons.refresh, 'Refresh', () {
              ref.invalidate(changesProvider(agentId));
              ref.invalidate(diffProvider(DiffQuery(agentId, path, layer)));
            }),
          ]),
        ),
        files.when(
          loading: () => const LinearProgressIndicator(minHeight: 2),
          error: (e, _) => Padding(padding: const EdgeInsets.all(12), child: Text('$e', style: const TextStyle(color: C.bad))),
          data: (c) => ChangesList(
            changes: c,
            selectedPath: path,
            selectedLayer: layer,
            onPick: (p, l) => nav.setDiffPath(p, layer: l),
          ),
        ),
        Expanded(
          child: diff.when(
            loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
            error: (e, _) => Padding(padding: const EdgeInsets.all(12), child: Text('$e', style: const TextStyle(color: C.bad))),
            data: (u) => UnifiedDiffView(u),
          ),
        ),
        Container(
          padding: const EdgeInsets.all(10),
          decoration: const BoxDecoration(border: Border(top: BorderSide(color: C.line))),
          child: Wrap(spacing: 8, runSpacing: 6, crossAxisAlignment: WrapCrossAlignment.center, children: [
            FilledButton(
                onPressed: cs != null && canCommit(cs)
                    ? () async {
                        final msg = await _askMessage(context);
                        if (msg == null || !context.mounted) return;
                        bool? committed;
                        final ok = await guarded(context, () async {
                          committed = await api.commit(agentId, message: msg);
                        });
                        if (ok && context.mounted) toast(context, commitToast(committed: committed ?? true));
                        // refresh either way: a clean worktree or a failed commit leaves the lists as they are on the backend
                        ref.invalidate(changesProvider(agentId));
                        ref.invalidate(diffProvider);
                        ref.invalidate(agentsProvider);
                      }
                    : null,
                child: const Text('Commit')),
            OutlinedButton(
                onPressed: cs != null && canMerge(cs)
                    ? () async {
                        MergeResult? r;
                        final ok = await guarded(context, () async => r = await api.merge(agentId));
                        if (!ok) return;
                        if (context.mounted) toast(context, r?.nothingToMerge == true ? 'Nothing to merge' : 'Merged');
                        ref.invalidate(changesProvider(agentId));
                        ref.invalidate(diffProvider);
                        ref.invalidate(agentsProvider);
                      }
                    : null,
                child: const Text('Merge')),
            if (cs != null && mergeHint(cs) != null) Text(mergeHint(cs)!, key: const ValueKey('merge-hint'), style: const TextStyle(color: C.dim, fontSize: 11.5)),
          ]),
        ),
      ]),
    );
  }

  Future<String?> _askMessage(BuildContext context) {
    final c = TextEditingController();
    return showDialog<String>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Commit message'),
        content: SizedBox(width: 420, child: TextField(controller: c, autofocus: true, decoration: const InputDecoration(hintText: 'Leave empty to let the agent write it'))),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(ctx, c.text), child: const Text('Commit')),
        ],
      ),
    );
  }
}

class UnifiedDiffView extends StatelessWidget {
  final String unified;
  const UnifiedDiffView(this.unified, {super.key});
  @override
  Widget build(BuildContext context) {
    if (unified.trim().isEmpty) return const Center(child: Text('No changes', style: TextStyle(color: C.dim)));
    final lines = unified.split('\n');
    return Container(
      color: C.code,
      child: SingleChildScrollView(
        child: SingleChildScrollView(
          scrollDirection: Axis.horizontal,
          child: ConstrainedBox(
            constraints: const BoxConstraints(minWidth: 380),
            // IntrinsicWidth: stretching inside a horizontal scroll view would otherwise get infinite width
            child: IntrinsicWidth(child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
              for (final l in lines)
                Builder(builder: (_) {
                  final k = classifyDiffLine(l);
                  final (bg, fg) = switch (k) {
                    DiffKind.add => (const Color(0x2E4AC98A), const Color(0xFFB7F0C8)),
                    DiffKind.del => (const Color(0x2EEF6B6B), const Color(0xFFF5B5B5)),
                    DiffKind.hunk => (const Color(0x1F5EC8FF), const Color(0xFF8FD3FF)),
                    DiffKind.meta => (Colors.transparent, C.dim),
                    DiffKind.context => (Colors.transparent, C.text),
                  };
                  return Container(color: bg, padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 1), child: Text(l.isEmpty ? ' ' : l, style: mono.copyWith(fontSize: 11.5, color: fg), softWrap: false));
                }),
            ])),
          ),
        ),
      ),
    );
  }
}
