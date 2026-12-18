
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/center/agent/agent_toys.dart';
import 'package:meowstro/ui/center/agent/cat_mcp_servers.dart';
import 'package:meowstro/ui/settings/form_helpers.dart';

class PurrvisorFormScreen extends ConsumerStatefulWidget {
  final String? agentId; // null = new
  /// Shown inside a cat's Settings tab: the tab already names the cat, so no page header.
  final bool embedded;
  const PurrvisorFormScreen({super.key, this.agentId, this.embedded = false});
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
  Agent? get _agent => isNew ? null : ref.read(agentsProvider).value?.where((a) => a.id == widget.agentId).firstOrNull;
  /// Purrvisors get the full form; kittens only the settings that apply to them (name, cat, context, toys).
  bool get isPv => _agent?.isPurrvisor ?? true;
  /// A replicated cat is edited on its owner node.
  bool get readOnly => _agent?.replica ?? false;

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

  /// The project a kitten works in (its worktree); null for Purrvisors and for kittens started without one.
  String? get _lockedProject => !isPv && _agent != null && _agent!.projectId.isNotEmpty ? _agent!.projectId : null;

  /// A Purrvisor needs at least one project, so its last one cannot be unchecked.
  bool get _onlyProject => isPv && projects.length == 1;

  /// The first project is the primary one (the Purrvisor's worktree is on it), so [id] moves to the front.
  void _makePrimary(String id) {
    final rest = projects.where((p) => p != id).toList();
    projects
      ..clear()
      ..add(id)
      ..addAll(rest);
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
    final body = ListView(padding: const EdgeInsets.all(20), children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 720),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Row(children: [
                CatAvatar(seed, size: 64, bowtie: isPv),
                const SizedBox(width: 14),
                Expanded(child: Labeled('Name', TextField(controller: name, enabled: !readOnly, onChanged: (_) => setState(() {}), decoration: InputDecoration(suffixIcon: isNew ? IconButton(tooltip: 'Another funny cat name', icon: const Icon(Icons.casino_outlined, size: 16), onPressed: () async { final n = await ref.read(apiProvider).suggestName(); if (mounted) setState(() => name.text = n); }) : null)))),
                const SizedBox(width: 10),
                OutlinedButton.icon(onPressed: () => setState(() => seed = newCatSeed()), icon: const Icon(Icons.casino_outlined, size: 16), label: const Text('Re-roll cat')),
              ]),
              if (!isNew) _Relations(ref.watch(agentsProvider).value?.where((a) => a.id == widget.agentId).firstOrNull, allProjects, ref.watch(agentsProvider).value ?? const <Agent>[]),
              Text(isPv ? 'Role & context' : 'Context', style: const TextStyle(fontWeight: FontWeight.w600)),
              const SizedBox(height: 6),
              if (isPv) Wrap(spacing: 6, children: [for (final t in purrvisorTemplates.entries) ActionChip(label: Text(t.key, style: const TextStyle(fontSize: 11.5)), onPressed: () => setState(() => role.text = t.value))]),
              const SizedBox(height: 6),
              TextField(controller: role, minLines: 6, maxLines: 16, style: mono, decoration: InputDecoration(hintText: isPv ? 'Works like an AGENTS.md for this Purrvisor (markdown)' : 'Extra instructions for this kitten (markdown)')),
              const SizedBox(height: 16),
              if (isPv || !isNew)
                Labeled(
                    'Project access',
                    Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                      Wrap(spacing: 6, runSpacing: 4, children: [
                        for (final p in allProjects)
                          FilterChip(
                              label: Text(p.name),
                              selected: projects.contains(p.id) || _lockedProject == p.id,
                              // a kitten works in its project's worktree, so that one cannot be taken away here; a Purrvisor keeps at least one
                              onSelected: _lockedProject == p.id || (_onlyProject && projects.contains(p.id)) ? null : (v) => setState(() => v ? projects.add(p.id) : projects.remove(p.id))),
                      ]),
                      if (allProjects.isEmpty)
                        const Text('No projects yet.', style: TextStyle(color: C.dim, fontSize: 11.5))
                      else if (isPv && projects.isEmpty)
                        Text('A Purrvisor needs at least one project.', style: TextStyle(color: C.bad, fontSize: 11.5)),
                      if (isPv && projects.isNotEmpty)
                        Labeled(
                          'Primary project',
                          Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                            dropdownField<String>(projects.first, [for (final p in allProjects) if (projects.contains(p.id)) (p.id, p.name)], (v) {
                              if (v != null) setState(() => _makePrimary(v));
                            }),
                            const Padding(
                              padding: EdgeInsets.only(top: 4),
                              child: Text('Its worktree (the cat\'s working folder) is on this project. Changing it applies from the next turn.', style: TextStyle(color: C.dim, fontSize: 11.5)),
                            ),
                          ]),
                        ),
                      if (!isNew)
                        Padding(
                          padding: const EdgeInsets.only(top: 4),
                          child: Text(isPv ? 'Applies from the next turn.' : 'Applies from the next turn. The project this kitten works in stays on; to change it, retire the kitten and spawn a new one.', style: const TextStyle(color: C.dim, fontSize: 11.5)),
                        ),
                    ])),
              Labeled('Account', accountDropdown(accts, acct, isNew ? (v) => setState(() { account = v; model = effort = ctx = null; }) : (_) {})),
              if (isNew) modelFields(info, 'purrvisor', model: model, effort: effort, ctx: ctx, onModel: (v) => setState(() => model = v), onEffort: (v) => setState(() => effort = v), onCtx: (v) => setState(() => ctx = v)),
              if (isNew) toysSection(ref, 'purrvisor', toyOverride, (v) => setState(() => toyOverride = v)),
              Labeled('Host node', dropdownField<String>(nodeId, [for (final n in nodes) (n.id, '${n.name}${n.online ? '' : ' (offline)'} · docker: ${n.caps.dockerMode}')], isNew ? (v) => setState(() => node = v) : (_) {}, none: 'Default (always-on node)')),
              if (!isNew) const Text('The account is switched from the chat header (its Account chip). The node can only be chosen at creation.', style: TextStyle(color: C.dim, fontSize: 11.5)),
              if (!isNew && _agent != null) ...[
                const SizedBox(height: 10),
                Row(children: [const Text('Toys', style: TextStyle(fontWeight: FontWeight.w600)), const SizedBox(width: 10), ToysChip(_agent!)]),
                const SizedBox(height: 6),
                Row(children: [const Text('MCP servers', style: TextStyle(fontWeight: FontWeight.w600)), const SizedBox(width: 10), CatMcpServersChip(_agent!)]),
                if (!isPv) const Text('Model, effort and context size are in the chat header.', style: TextStyle(color: C.dim, fontSize: 11.5)),
              ],
              if (isPv) ...[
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
              ],
              const SizedBox(height: 8),
              FilledButton(
                onPressed: (isNew && projects.isEmpty) || readOnly ? null : () async {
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
                      await api.patchAgent(widget.agentId!, {'name': name.text.trim(), 'context': role.text, if (isPv) 'settings': _settings, 'avatar_seed': seed, 'project_ids': {...projects, ?_lockedProject}.toList()});
                    }
                  }, ok: 'Saved');
                  ref.invalidate(agentsProvider);
                  if (ok && newId != null) nav.go(AppView.agent, id: newId!);
                },
                child: Text(isNew ? 'Create Purrvisor' : 'Save'),
              ),
              if (!isNew && _agent != null && !readOnly) ...[
                const SizedBox(height: 32),
                Container(
                  padding: const EdgeInsets.all(14),
                  decoration: BoxDecoration(border: Border.all(color: C.bad.withValues(alpha: .4)), borderRadius: BorderRadius.circular(10)),
                  child: Row(children: [
                    const Expanded(
                      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                        Text('Retire', style: TextStyle(fontWeight: FontWeight.w600)),
                        SizedBox(height: 2),
                        Text('Stops this cat and removes it from the lists. Its worktree and history stay on disk.', style: TextStyle(color: C.dim, fontSize: 12)),
                      ]),
                    ),
                    const SizedBox(width: 12),
                    OutlinedButton.icon(
                      style: OutlinedButton.styleFrom(foregroundColor: C.bad, side: const BorderSide(color: C.bad)),
                      icon: const Icon(Icons.logout, size: 16),
                      label: Text('Retire ${name.text.trim().isEmpty ? 'this cat' : name.text.trim()}'),
                      onPressed: () => retireAgent(context, ref, _agent!),
                    ),
                  ]),
                ),
                const SizedBox(height: 24),
              ],
            ]),
          ),
        ),
      ]);
    return widget.embedded ? body : PageFrame(title: isNew ? 'New Purrvisor' : '${isPv ? 'Purrvisor' : 'Kitten'} settings · ${name.text}', child: body);
  }
}

// ---------------------------------------------------------------- spawn

// ---------------------------------------------------------------- purrvisor

const purrvisorTemplates = {
  'Project lead': 'You are the lead for the projects you can access. Break goals into tasks, spawn agents for them, review their work and report to the user through the feed.',
  'Reviewer': 'You review changes made by other agents. Read diffs carefully, run tests, and ask the user for approval before merging.',
  'Release manager': 'You prepare releases: collect merged changes, update the changelog, bump versions, and ask for approval before tagging.',
};

/// Asks for confirmation, then retires (archives) the cat: its work is stopped and it leaves the lists. Its worktree state stays recorded.
Future<void> retireAgent(BuildContext context, WidgetRef ref, Agent a) async {
  final kittens = a.isPurrvisor ? (ref.read(agentsProvider).value ?? const <Agent>[]).where((k) => k.parentId == a.id).length : 0;
  final ok = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: Text('Retire ${a.name}?'),
      content: Text('${a.name} stops working and disappears from the lists. Running tasks are killed; the worktree and history stay on disk.'
          '${kittens > 0 ? ' $kittens kitten${kittens == 1 ? '' : 's'} it spawned keep going.' : ''}'),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
        FilledButton(style: FilledButton.styleFrom(backgroundColor: C.bad), onPressed: () => Navigator.pop(ctx, true), child: const Text('Retire')),
      ],
    ),
  );
  if (ok != true || !context.mounted) return;
  final api = ref.read(apiProvider);
  final nav = ref.read(selectionProvider.notifier);
  final done = await guarded(context, () => api.deleteAgent(a.id), ok: '${a.name} retired');
  ref.invalidate(agentsProvider);
  if (done) nav.go(AppView.empty);
}

/// Project, parent and (for debugging) branch and worktree of a cat, read-only.
class _Relations extends ConsumerWidget {
  final Agent? a;
  final List<Project> projects;
  final List<Agent> all;
  const _Relations(this.a, this.projects, this.all);
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final a = this.a;
    if (a == null) return const SizedBox.shrink();
    final project = projects.where((p) => p.id == a.projectId).firstOrNull?.name ?? '';
    final parent = parentLabel(a, all);
    final parentId = a.parentId;
    Widget row(String k, Widget v) => Padding(
        padding: const EdgeInsets.only(bottom: 4),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [SizedBox(width: 80, child: Text(k, style: const TextStyle(color: C.dim, fontSize: 12))), Expanded(child: v)]));
    const t = TextStyle(fontSize: 12.5);
    return Container(
      key: const ValueKey('cat-relations'),
      margin: const EdgeInsets.only(bottom: 16),
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(color: C.panel2, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(8)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        if (!a.isPurrvisor) row('Project', Text(project.isEmpty ? '-' : project, style: t)),
        if (!a.isPurrvisor)
          row(
            'Parent',
            parent.isEmpty
                ? const Text('-', style: t)
                : InkWell(
                    key: const ValueKey('settings-parent-link'),
                    onTap: parentId.isEmpty ? null : () => ref.read(selectionProvider.notifier).go(AppView.agent, id: parentId),
                    child: Text(parent, style: t.copyWith(color: parentId.isEmpty ? null : C.accent)))),
        if (a.branch.isNotEmpty) row('Branch', SelectableText(a.branch, style: mono.copyWith(fontSize: 12))),
        if (a.worktreePath.isNotEmpty) row('Worktree', SelectableText(a.worktreePath, style: mono.copyWith(fontSize: 12))),
      ]),
    );
  }
}
