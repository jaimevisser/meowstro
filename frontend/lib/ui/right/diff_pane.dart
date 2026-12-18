import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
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

const nothingToReviewText = 'Nothing to review, all merged';

/// Changes are what is left to merge into the default branch: none means nothing to review or merge.
/// Unknown agent (not loaded yet) counts as "something", so no buttons flicker away.
bool nothingToReview(Agent? a) => a != null && a.changes.files == 0;

class DiffPane extends ConsumerWidget {
  final String agentId;
  const DiffPane(this.agentId, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final api = ref.watch(apiProvider);
    final agent = ref.watch(agentsProvider).value?.where((a) => a.id == agentId).firstOrNull;
    final path = ref.watch(selectionProvider.select((s) => s.diffPath));
    final files = ref.watch(changesProvider(agentId));
    final diff = ref.watch(diffProvider(DiffQuery(agentId, path)));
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
    // the file list is authoritative once loaded; until then the agent's summary
    final nothing = files.hasValue ? files.value!.isEmpty : nothingToReview(agent);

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
              ref.invalidate(diffProvider(DiffQuery(agentId, path)));
            }),
          ]),
        ),
        files.when(
          loading: () => const LinearProgressIndicator(minHeight: 2),
          error: (e, _) => Padding(padding: const EdgeInsets.all(12), child: Text('$e', style: const TextStyle(color: C.bad))),
          data: (fs) => Container(
            constraints: const BoxConstraints(maxHeight: 180),
            decoration: const BoxDecoration(border: Border(bottom: BorderSide(color: C.line))),
            child: ListView(shrinkWrap: true, children: [
              InkWell(
                onTap: () => nav.setDiffPath(''),
                child: Padding(padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 5), child: Text('All files (${fs.length})', style: TextStyle(fontSize: 12, color: path.isEmpty ? C.accent : C.dim))),
              ),
              for (final f in fs)
                InkWell(
                  onTap: () => nav.setDiffPath(f.path),
                  child: Container(
                    color: f.path == path ? C.panel2 : null,
                    padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
                    child: Row(children: [
                      SizedBox(width: 16, child: Text(f.status.isEmpty ? 'M' : f.status[0].toUpperCase(), style: const TextStyle(color: C.warn, fontSize: 11))),
                      Expanded(child: Text(f.path, style: mono.copyWith(fontSize: 11.5), overflow: TextOverflow.ellipsis)),
                      Text('+${f.added}', style: const TextStyle(color: C.ok, fontSize: 11)),
                      const SizedBox(width: 4),
                      Text('-${f.removed}', style: const TextStyle(color: C.bad, fontSize: 11)),
                    ]),
                  ),
                ),
            ]),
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
          child: Wrap(spacing: 8, runSpacing: 6, children: [
            FilledButton(
                onPressed: () async {
                  final msg = await _askMessage(context);
                  if (msg == null || !context.mounted) return;
                  await guarded(context, () => api.commit(agentId, message: msg), ok: 'Committed');
                  ref.invalidate(changesProvider(agentId));
                  ref.invalidate(agentsProvider);
                },
                child: const Text('Approve & commit')),
            OutlinedButton(
                onPressed: () async {
                  MergeResult? r;
                  final ok = await guarded(context, () async => r = await api.merge(agentId));
                  if (!ok) return;
                  if (context.mounted) toast(context, r?.nothingToMerge == true ? 'Nothing to merge' : 'Merged');
                  ref.invalidate(changesProvider(agentId));
                  ref.invalidate(agentsProvider);
                },
                child: const Text('Merge')),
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
