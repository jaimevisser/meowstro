
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../api/api_client.dart';
import '../../models/models.dart';
import '../../state/connection.dart';
import '../../state/providers.dart';
import '../common/cat_painter.dart';
import '../common/widgets.dart';
import '../theme.dart';
import 'form_helpers.dart';

class PurrvisorFormScreen extends ConsumerStatefulWidget {
  final String? agentId; // null = new
  const PurrvisorFormScreen({super.key, this.agentId});
  @override
  ConsumerState<PurrvisorFormScreen> createState() => _PurrvisorFormState();
}

class _PurrvisorFormState extends ConsumerState<PurrvisorFormScreen> {
  final name = TextEditingController(), role = TextEditingController(), maxChildren = TextEditingController(text: '5'), maxDepth = TextEditingController(text: '2');
  String seed = newCatSeed();
  String? account, node;
  final Set<String> projects = {};
  bool pSpawn = true, pMessage = true, pMerge = false, pAddProjects = false;
  String notify = 'normal';
  String? loadedFor, model, effort, ctx;
  Set<String>? toyOverride;

  @override
  void initState() {
    super.initState();
    if (isNew) _suggest();
  }

  Future<void> _suggest() async {
    try {
      final n = await ref.read(apiProvider).suggestName();
      if (mounted && name.text.isEmpty) setState(() => name.text = n);
    } catch (_) {}
  }

  bool get isNew => widget.agentId == null;

  void _load(Agent a) {
    if (loadedFor == a.id) return;
    loadedFor = a.id;
    name.text = a.name;
    role.text = a.context;
    seed = a.avatarSeed;
    account = a.accountId;
    node = a.nodeId;
    projects
      ..clear()
      ..addAll(a.projectIds.isEmpty ? [if (a.projectId.isNotEmpty) a.projectId] : a.projectIds);
    final s = a.settings;
    maxChildren.text = '${s['max_children'] ?? 5}';
    maxDepth.text = '${s['max_depth'] ?? 2}';
    pSpawn = s['can_spawn'] != false;
    pMessage = s['can_message'] != false;
    pMerge = s['can_merge'] == true;
    pAddProjects = s['can_add_projects'] == true;
    notify = (s['notifications'] ?? 'normal').toString();
  }

  Json get _settings => {
        'max_children': int.tryParse(maxChildren.text) ?? 5,
        'max_depth': int.tryParse(maxDepth.text) ?? 2,
        'can_spawn': pSpawn,
        'can_message': pMessage,
        'can_merge': pMerge,
        'can_add_projects': pAddProjects,
        'notifications': notify,
      };

  @override
  Widget build(BuildContext context) {
    if (!isNew) {
      final a = ref.watch(agentsProvider).value?.where((a) => a.id == widget.agentId).firstOrNull;
      if (a == null) return const Center(child: CircularProgressIndicator(strokeWidth: 2));
      _load(a);
    }
    final allProjects = ref.watch(projectsProvider).value ?? const <Project>[];
    final accts = ref.watch(accountsProvider).value ?? const <Account>[];
    final nodes = ref.watch(nodesProvider).value ?? const <MNode>[];
    final acct = isNew ? defaultAccount(accts, account, allProjects.where((p) => projects.contains(p.id))) : account;
    final nodeId = isNew ? defaultNode(node, allProjects.where((p) => projects.contains(p.id))) : node;
    final info = infoFor(ref, acct);
    return PageFrame(
      title: isNew ? 'New Purrvisor' : 'Purrvisor settings · ${name.text}',
      child: ListView(padding: const EdgeInsets.all(20), children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 720),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Row(children: [
                CatAvatar(seed, size: 64, bowtie: true),
                const SizedBox(width: 14),
                Expanded(child: Labeled('Name', TextField(controller: name, onChanged: (_) => setState(() {}), decoration: InputDecoration(suffixIcon: isNew ? IconButton(tooltip: 'Another funny cat name', icon: const Icon(Icons.casino_outlined, size: 16), onPressed: () async { final n = await ref.read(apiProvider).suggestName(); if (mounted) setState(() => name.text = n); }) : null)))),
                const SizedBox(width: 10),
                OutlinedButton.icon(onPressed: () => setState(() => seed = newCatSeed()), icon: const Icon(Icons.casino_outlined, size: 16), label: const Text('Re-roll cat')),
              ]),
              const Text('Role & context', style: TextStyle(fontWeight: FontWeight.w600)),
              const SizedBox(height: 6),
              Wrap(spacing: 6, children: [for (final t in purrvisorTemplates.entries) ActionChip(label: Text(t.key, style: const TextStyle(fontSize: 11.5)), onPressed: () => setState(() => role.text = t.value))]),
              const SizedBox(height: 6),
              TextField(controller: role, minLines: 6, maxLines: 16, style: mono, decoration: const InputDecoration(hintText: 'Works like an AGENTS.md for this Purrvisor (markdown)')),
              const SizedBox(height: 16),
              Labeled(
                  'Project access',
                  Wrap(spacing: 6, runSpacing: 4, children: [
                    for (final p in allProjects)
                      FilterChip(
                          label: Text(p.name),
                          selected: projects.contains(p.id),
                          onSelected: isNew ? (v) => setState(() => v ? projects.add(p.id) : projects.remove(p.id)) : null),
                  ])),
              Labeled('Account', accountDropdown(accts, acct, isNew ? (v) => setState(() { account = v; model = effort = ctx = null; }) : (_) {})),
              if (isNew) modelFields(info, 'purrvisor', model: model, effort: effort, ctx: ctx, onModel: (v) => setState(() => model = v), onEffort: (v) => setState(() => effort = v), onCtx: (v) => setState(() => ctx = v)),
              if (isNew) toysSection(ref, 'purrvisor', toyOverride, (v) => setState(() => toyOverride = v)),
              Labeled('Host node', dropdownField<String>(nodeId, [for (final n in nodes) (n.id, '${n.name}${n.online ? '' : ' (offline)'} · docker: ${n.caps.dockerMode}')], isNew ? (v) => setState(() => node = v) : (_) {}, none: 'Default (always-on node)')),
              if (!isNew) const Text('Projects, account and node can only be chosen at creation (PATCH /agents/{id} does not accept them).', style: TextStyle(color: C.dim, fontSize: 11.5)),
              const SizedBox(height: 14),
              const Text('Limits', style: TextStyle(fontWeight: FontWeight.w600)),
              const SizedBox(height: 8),
              Row(children: [
                Expanded(child: Labeled('Max children', TextField(controller: maxChildren, keyboardType: TextInputType.number))),
                const SizedBox(width: 10),
                Expanded(child: Labeled('Max depth', TextField(controller: maxDepth, keyboardType: TextInputType.number))),
              ]),
              const Text('Permissions', style: TextStyle(fontWeight: FontWeight.w600)),
              SwitchListTile(value: pSpawn, onChanged: (v) => setState(() => pSpawn = v), title: const Text('Spawn agents'), dense: true, contentPadding: EdgeInsets.zero),
              SwitchListTile(value: pMessage, onChanged: (v) => setState(() => pMessage = v), title: const Text('Message agents'), dense: true, contentPadding: EdgeInsets.zero),
              SwitchListTile(value: pMerge, onChanged: (v) => setState(() => pMerge = v), title: const Text('Merge / open PRs without asking'), dense: true, contentPadding: EdgeInsets.zero),
              SwitchListTile(value: pAddProjects, onChanged: (v) => setState(() => pAddProjects = v), title: const Text('Add projects'), dense: true, contentPadding: EdgeInsets.zero),
              Labeled('Notification level', dropdownField<String>(notify, const [('quiet', 'Quiet'), ('normal', 'Normal'), ('verbose', 'Verbose')], (v) => setState(() => notify = v ?? 'normal'))),
              const SizedBox(height: 8),
              FilledButton(
                onPressed: () async {
                  final api = ref.read(apiProvider);
                  final nav = ref.read(selectionProvider.notifier);
                  String? newId;
                  final ok = await guarded(context, () async {
                    if (isNew) {
                      if (acct == null) throw ApiException('Pick an account');
                      final m = withDefault(info, 'purrvisor', 'model', model), ef = withDefault(info, 'purrvisor', 'effort', effort), cx = withDefault(info, 'purrvisor', 'context_size', ctx);
                      final a = await api.spawnAgent({
                        'name': name.text.trim(),
                        'kind': 'purrvisor',
                        'project_ids': projects.toList(),
                        'account_id': acct,
                        'node_id': ?nodeId,
                        'context': role.text,
                        'settings': {..._settings, 'effort': ?ef, 'context_size': ?cx, if (toyOverride != null) 'disabled_toys': toyOverride!.toList()},
                        'model': ?m,
                      });
                      newId = a.id;
                      await api.patchAgent(a.id, {'avatar_seed': seed});
                    } else {
                      await api.patchAgent(widget.agentId!, {'name': name.text.trim(), 'context': role.text, 'settings': _settings, 'avatar_seed': seed});
                    }
                  }, ok: 'Saved');
                  ref.invalidate(agentsProvider);
                  if (ok && newId != null) nav.go(AppView.agent, id: newId!);
                },
                child: Text(isNew ? 'Create Purrvisor' : 'Save'),
              ),
            ]),
          ),
        ),
      ]),
    );
  }
}

// ---------------------------------------------------------------- spawn

// ---------------------------------------------------------------- purrvisor

const purrvisorTemplates = {
  'Project lead': 'You are the lead for the projects you can access. Break goals into tasks, spawn agents for them, review their work and report to the user through the feed.',
  'Reviewer': 'You review changes made by other agents. Read diffs carefully, run tests, and ask the user for approval before merging.',
  'Release manager': 'You prepare releases: collect merged changes, update the changelog, bump versions, and ask for approval before tagging.',
};
