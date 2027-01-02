
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/form_helpers.dart';
import 'package:meowstro/ui/theme.dart';

const noRepoHint = 'Repo not on this node yet: a cat cannot start in this project until it syncs here.';

class SpawnScreen extends ConsumerStatefulWidget {
  const SpawnScreen({super.key});
  @override
  ConsumerState<SpawnScreen> createState() => _SpawnState();
}

class _SpawnState extends ConsumerState<SpawnScreen> {
  final name = TextEditingController(), task = TextEditingController(), branch = TextEditingController();
  String seed = newCatSeed(), kind = 'agent';
  String? account, node, project, model, effort, ctx;
  Set<String>? toyOverride;

  @override
  void initState() {
    super.initState();
    _suggest();
  }

  Future<void> _suggest() async {
    try {
      final n = await ref.read(apiProvider).suggestName();
      if (mounted) setState(() => name.text = n);
    } catch (_) {}
  }

  @override
  Widget build(BuildContext context) {
    final projects = ref.watch(projectsProvider).value ?? const <Project>[];
    final accts = ref.watch(accountsProvider).value ?? const <Account>[];
    final nodes = ref.watch(nodesProvider).value ?? const <MNode>[];
    final chosen = projects.where((p) => p.id == project);
    final acct = spawnAccount(accts, account, chosen); // null = Automatic
    final nodeId = defaultNode(node, chosen);
    final info = infoFor(ref, acct);
    final noRepo = chosen.isNotEmpty && chosen.first.replicas.isEmpty;
    return PageFrame(
      title: 'New kitten or Purrvisor',
      child: ListView(padding: const EdgeInsets.all(20), children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 640),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Row(children: [
                CatAvatar(seed, size: 64),
                const SizedBox(width: 12),
                OutlinedButton.icon(onPressed: () => setState(() => seed = newCatSeed()), icon: const Icon(Icons.casino_outlined, size: 16), label: const Text('Re-roll')),
                const SizedBox(width: 16),
                SegmentedButton<String>(segments: const [ButtonSegment(value: 'agent', label: Text('Kitten')), ButtonSegment(value: 'purrvisor', label: Text('Purrvisor'))], selected: {kind}, onSelectionChanged: (s) => setState(() { kind = s.first; model = effort = ctx = null; toyOverride = null; })),
              ]),
              const SizedBox(height: 14),
              Labeled('Name', TextField(controller: name, decoration: InputDecoration(helperText: 'Leave as is for a funny cat name', suffixIcon: IconButton(tooltip: 'Another funny cat name', icon: const Icon(Icons.casino_outlined, size: 16), onPressed: _suggest)))),
              Labeled(
                  'Project',
                  Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                    dropdownField<String>(project, [for (final p in projects) (p.id, p.name)], (v) => setState(() => project = v), none: kind == 'purrvisor' ? null : 'No project (just chat, attach one later)'),
                    if (kind == 'purrvisor' && project == null) Padding(padding: const EdgeInsets.only(top: 4), child: Text('A Purrvisor needs a project; it works in its worktree.', style: TextStyle(color: C.bad, fontSize: 11.5))),
                    if (noRepo) Padding(padding: const EdgeInsets.only(top: 4), child: Text(noRepoHint, style: TextStyle(color: C.bad, fontSize: 11.5))),
                  ])),
              Labeled(
                  'Account',
                  Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                    accountDropdown(accts, acct, (v) => setState(() { account = v ?? ''; model = effort = ctx = null; }), none: 'Automatic (recommended)'),
                    if (acct == null) const Padding(padding: EdgeInsets.only(top: 4), child: Text('The account with the credits that expire soonest and still has room.', style: TextStyle(color: C.dim, fontSize: 11.5))),
                  ])),
              modelFields(info, kind, model: model, effort: effort, ctx: ctx, onModel: (v) => setState(() => model = v), onEffort: (v) => setState(() => effort = v), onCtx: (v) => setState(() => ctx = v)),
              toysSection(ref, kind, toyOverride, (v) => setState(() => toyOverride = v)),
              Labeled('Node', dropdownField<String>(nodeId, [for (final n in nodes) (n.id, '${n.name}${n.online ? '' : ' (offline)'} · docker: ${n.caps.dockerMode}')], (v) => setState(() => node = v), none: 'Auto')),
              if (project != null) Labeled('Branch (optional)', TextField(controller: branch)),
              Labeled('Task', TextField(controller: task, minLines: 4, maxLines: 10, decoration: const InputDecoration(hintText: 'What should it do?'))),
              Tooltip(
                message: noRepo ? noRepoHint : '',
                child: FilledButton(
                key: const ValueKey('spawn-cat'),
                onPressed: (kind == 'purrvisor' && project == null) || noRepo ? null : () async {
                  final api = ref.read(apiProvider);
                  final nav = ref.read(selectionProvider.notifier);
                  String? id;

                  final ok = await guarded(context, () async {
                    if (acct == null && accts.isEmpty) throw ApiException('Add an account first');
                    final m = withDefault(info, kind, 'model', model), ef = withDefault(info, kind, 'effort', effort), cx = withDefault(info, kind, 'context_size', ctx);
                    final a = await api.spawnAgent({
                      if (name.text.trim().isNotEmpty) 'name': name.text.trim(),
                      'kind': kind,
                      if (project != null) 'project_id': project,
                      'model': ?m,
                      if (ef != null || cx != null || toyOverride != null) 'settings': {'effort': ?ef, 'context_size': ?cx, if (toyOverride != null) 'disabled_toys': toyOverride!.toList()},
                      'account_id': ?acct,
                      'node_id': ?nodeId,
                      if (task.text.trim().isNotEmpty) 'task': task.text.trim(),
                      if (branch.text.trim().isNotEmpty) 'branch': branch.text.trim(),
                    });
                    id = a.id;
                    if (a.accountChoiceReason.isNotEmpty && context.mounted) {
                      ScaffoldMessenger.maybeOf(context)?.showSnackBar(SnackBar(content: Text('${a.name}: ${a.accountChoiceReason}')));
                    }
                    await api.patchAgent(a.id, {'avatar_seed': seed});
                  });
                  ref.invalidate(agentsProvider);
                  if (ok && id != null) nav.go(AppView.agent, id: id!);
                },
                child: const Text('Spawn'),
                ),
              ),
            ]),
          ),
        ),
      ]),
    );
  }
}

// ---------------------------------------------------------------- add project
