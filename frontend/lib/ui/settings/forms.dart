import 'dart:math';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../api/api_client.dart';
import '../../models/models.dart';
import '../../state/connection.dart';
import '../../state/providers.dart';
import '../common/cat_painter.dart';
import '../common/widgets.dart';
import '../theme.dart';
import 'toys.dart';

String _newSeed() => 'cat-${Random().nextInt(1 << 30).toRadixString(36)}';

Widget _dropdown<T>(T? value, List<(T, String)> items, void Function(T?) onChanged, {String? none, String? Function(T)? providerOf}) => DropdownButtonFormField<T>(
      key: ValueKey(value),
      initialValue: items.any((e) => e.$1 == value) ? value : null,
      isExpanded: true,
      items: [if (none != null) DropdownMenuItem<T>(value: null, child: Text(none, style: const TextStyle(color: C.dim))), for (final e in items) DropdownMenuItem<T>(value: e.$1, child: providerOf?.call(e.$1) == null ? Text(e.$2) : Row(children: [ProviderIcon(providerOf!(e.$1)!), const SizedBox(width: 8), Flexible(child: Text(e.$2, overflow: TextOverflow.ellipsis))]))],
      onChanged: onChanged,
    );

Widget _accountDropdown(List<Account> accts, String? value, void Function(String?) onChanged, {String? none}) =>
    _dropdown<String>(value, [for (final a in accts) (a.id, a.label)], onChanged, none: none, providerOf: (id) => accts.where((a) => a.id == id).firstOrNull?.provider);

ProviderInfo? _infoFor(WidgetRef ref, String? accountId) {
  final accts = ref.watch(accountsProvider).value ?? const <Account>[];
  final infos = ref.watch(providerInfosProvider).value ?? const <ProviderInfo>[];
  final prov = accts.where((a) => a.id == accountId).firstOrNull?.provider;
  return infos.where((p) => p.id == prov).firstOrNull;
}

List<(String, String)> _opts(List<ModelOption> l) => [for (final m in l) if (m.id.isNotEmpty) (m.id, m.name)];

/// What a new kitten/Purrvisor starts with: the user's pick, else the provider default for [kind] (null = provider default).
String? _withDefault(ProviderInfo? info, String kind, String field, String? picked) {
  if (picked != null) return picked;
  final d = info?.defaultFor(kind, field) ?? '';
  return d.isEmpty ? null : d;
}

/// Account to preselect: the user's pick, else the default account of the project(s), else the first account.
String? _defaultAccount(List<Account> accts, String? picked, Iterable<Project> ps) {
  bool ok(String? id) => id != null && accts.any((a) => a.id == id);
  if (ok(picked)) return picked;
  for (final p in ps) {
    final id = p.settings['default_account_id']?.toString();
    if (ok(id)) return id;
  }
  return accts.firstOrNull?.id;
}

String? _defaultNode(String? picked, Iterable<Project> ps) {
  if (picked != null) return picked;
  for (final p in ps) {
    final id = p.settings['default_node_id']?.toString();
    if (id != null && id.isNotEmpty) return id;
  }
  return null;
}

/// Model / effort / context-size dropdowns prefilled from the provider defaults.
Widget _modelFields(ProviderInfo? info, String kind, {required String? model, required String? effort, required String? ctx, required void Function(String?) onModel, required void Function(String?) onEffort, required void Function(String?) onCtx}) {
  return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
    Labeled('Model', _dropdown<String>(_withDefault(info, kind, 'model', model), _opts(info?.models ?? const []), onModel, none: 'Default')),
    if (info != null && info.efforts.isNotEmpty) Labeled('Effort', _dropdown<String>(_withDefault(info, kind, 'effort', effort), _opts(info.efforts), onEffort, none: 'Default')),
    if (info != null && info.contexts.isNotEmpty) Labeled('Context size', _dropdown<String>(_withDefault(info, kind, 'context_size', ctx), _opts(info.contexts), onCtx, none: 'Standard')),
  ]);
}

/// Toys section of the new-cat screens: starts from the Toybox defaults for [kind]; [override] is the user's own choice (null = follow the defaults).
Widget _toysSection(WidgetRef ref, String kind, Set<String>? override, void Function(Set<String>?) set) {
  final cat = ref.watch(toysProvider).value;
  if (cat == null) return const SizedBox.shrink();
  final toys = cat.forKind(kind);
  final disabled = override ?? cat.disabled[kind] ?? <String>{};
  final on = toys.where((t) => t.locked || !disabled.contains(t.name)).length;
  return Card(
    margin: const EdgeInsets.symmetric(vertical: 8),
    child: ExpansionTile(
      shape: const Border(),
      title: const Text('Toys'),
      subtitle: Text('$on of ${toys.length} on · ${override == null ? 'Toybox defaults' : 'customised'}', style: const TextStyle(color: C.dim, fontSize: 12)),
      trailing: override == null ? null : TextButton(onPressed: () => set(null), child: const Text('Reset')),
      childrenPadding: const EdgeInsets.fromLTRB(16, 0, 16, 12),
      children: [ToyList(toys: toys, disabled: disabled, onChanged: (d) => set(d))],
    ),
  );
}

// ---------------------------------------------------------------- project settings

class ProjectSettingsScreen extends ConsumerStatefulWidget {
  final String projectId;
  const ProjectSettingsScreen(this.projectId, {super.key});
  @override
  ConsumerState<ProjectSettingsScreen> createState() => _ProjectSettingsState();
}

class _ProjectSettingsState extends ConsumerState<ProjectSettingsScreen> {
  final name = TextEditingController(), branch = TextEditingController(), context_ = TextEditingController(), prefix = TextEditingController(), setup = TextEditingController(), test = TextEditingController();
  String? account, node;
  bool autoCheckpoint = false, approvePr = true, docker = false;
  String? loadedFor;

  void _load(Project p) {
    if (loadedFor == p.id) return;
    loadedFor = p.id;
    name.text = p.name;
    branch.text = p.defaultBranch;
    context_.text = p.context;
    final s = p.settings;
    account = s['default_account_id']?.toString();
    node = s['default_node_id']?.toString();
    prefix.text = (s['branch_prefix'] ?? '').toString();
    setup.text = (s['setup_command'] ?? '').toString();
    test.text = (s['test_command'] ?? '').toString();
    autoCheckpoint = s['auto_checkpoint'] == true;
    approvePr = s['approval_before_pr'] != false;
    docker = s['docker_allowed'] == true;
  }

  @override
  Widget build(BuildContext context) {
    final p = ref.watch(projectsProvider).value?.where((p) => p.id == widget.projectId).firstOrNull;
    if (p == null) return const Center(child: CircularProgressIndicator(strokeWidth: 2));
    _load(p);
    final accts = ref.watch(accountsProvider).value ?? const <Account>[];
    final nodes = ref.watch(nodesProvider).value ?? const <MNode>[];
    return PageFrame(
      title: 'Project settings · ${p.name}',
      actions: [TextButton(onPressed: () => ref.read(selectionProvider.notifier).go(AppView.project, id: p.id), child: const Text('Open canvas'))],
      child: ListView(padding: const EdgeInsets.all(20), children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 720),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              const Text('General', style: TextStyle(fontWeight: FontWeight.w600)),
              const SizedBox(height: 10),
              Labeled('Name', TextField(controller: name)),
              Labeled('Default branch', TextField(controller: branch)),
              Labeled('Upstream', Text(p.upstreamKind == 'none' ? 'None (mesh only)' : '${p.upstreamKind}: ${p.upstreamUrl}', style: const TextStyle(color: C.dim))),
              if (p.replicas.isNotEmpty) Labeled('Replicas', Wrap(spacing: 6, children: [for (final r in p.replicas) Pill('${r.nodeName} · synced ${relTime(r.syncedAt)}')])),
              const SizedBox(height: 8),
              const Text('Project context', style: TextStyle(fontWeight: FontWeight.w600)),
              const SizedBox(height: 6),
              const Text('Instructions for every agent working on this project (markdown).', style: TextStyle(color: C.dim, fontSize: 12)),
              const SizedBox(height: 6),
              TextField(controller: context_, minLines: 6, maxLines: 16, style: mono),
              const SizedBox(height: 18),
              const Text('Agent defaults', style: TextStyle(fontWeight: FontWeight.w600)),
              const SizedBox(height: 10),
              Labeled('Account', _accountDropdown(accts, account, (v) => setState(() => account = v), none: 'No default')),
              Labeled('Node', _dropdown<String>(node, [for (final n in nodes) (n.id, n.name)], (v) => setState(() => node = v), none: 'No default')),
              Labeled('Branch prefix', TextField(controller: prefix, decoration: const InputDecoration(hintText: 'agent/'))),
              SwitchListTile(value: autoCheckpoint, onChanged: (v) => setState(() => autoCheckpoint = v), title: const Text('Auto-checkpoint'), dense: true, contentPadding: EdgeInsets.zero),
              SwitchListTile(value: approvePr, onChanged: (v) => setState(() => approvePr = v), title: const Text('Approval before PR / push'), dense: true, contentPadding: EdgeInsets.zero),
              SwitchListTile(value: docker, onChanged: (v) => setState(() => docker = v), title: const Text('Docker allowed'), dense: true, contentPadding: EdgeInsets.zero),
              Labeled('Worktree setup command', TextField(controller: setup, style: mono)),
              Labeled('Test command', TextField(controller: test, style: mono)),
              const SizedBox(height: 8),
              Row(children: [
                FilledButton(
                    onPressed: () async {
                      final ok = await guarded(context, () => ref.read(apiProvider).patchProject(p.id, {
                            'name': name.text.trim(),
                            'default_branch': branch.text.trim(),
                            'context': context_.text,
                            'settings': {
                              ...p.settings,
                              'default_account_id': account,
                              'default_node_id': node,
                              'branch_prefix': prefix.text,
                              'setup_command': setup.text,
                              'test_command': test.text,
                              'auto_checkpoint': autoCheckpoint,
                              'approval_before_pr': approvePr,
                              'docker_allowed': docker,
                            },
                          }), ok: 'Saved');
                      if (ok) ref.invalidate(projectsProvider);
                    },
                    child: const Text('Save')),
                const SizedBox(width: 10),
                const Text('Archive/remove is not in the API yet.', style: TextStyle(color: C.dim, fontSize: 11.5)),
              ]),
            ]),
          ),
        ),
      ]),
    );
  }
}

// ---------------------------------------------------------------- purrvisor

const purrvisorTemplates = {
  'Project lead': 'You are the lead for the projects you can access. Break goals into tasks, spawn agents for them, review their work and report to the user through the feed.',
  'Reviewer': 'You review changes made by other agents. Read diffs carefully, run tests, and ask the user for approval before merging.',
  'Release manager': 'You prepare releases: collect merged changes, update the changelog, bump versions, and ask for approval before tagging.',
};

class PurrvisorFormScreen extends ConsumerStatefulWidget {
  final String? agentId; // null = new
  const PurrvisorFormScreen({super.key, this.agentId});
  @override
  ConsumerState<PurrvisorFormScreen> createState() => _PurrvisorFormState();
}

class _PurrvisorFormState extends ConsumerState<PurrvisorFormScreen> {
  final name = TextEditingController(), role = TextEditingController(), maxChildren = TextEditingController(text: '5'), maxDepth = TextEditingController(text: '2');
  String seed = _newSeed();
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
    final acct = isNew ? _defaultAccount(accts, account, allProjects.where((p) => projects.contains(p.id))) : account;
    final nodeId = isNew ? _defaultNode(node, allProjects.where((p) => projects.contains(p.id))) : node;
    final info = _infoFor(ref, acct);
    return PageFrame(
      title: isNew ? 'New Purrvisor' : 'Purrvisor settings · ${name.text}',
      child: ListView(padding: const EdgeInsets.all(20), children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 720),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Row(children: [
                CatAvatar(seed, size: 64),
                const SizedBox(width: 14),
                Expanded(child: Labeled('Name', TextField(controller: name, onChanged: (_) => setState(() {}), decoration: InputDecoration(suffixIcon: isNew ? IconButton(tooltip: 'Another funny cat name', icon: const Icon(Icons.casino_outlined, size: 16), onPressed: () async { final n = await ref.read(apiProvider).suggestName(); if (mounted) setState(() => name.text = n); }) : null)))),
                const SizedBox(width: 10),
                OutlinedButton.icon(onPressed: () => setState(() => seed = _newSeed()), icon: const Icon(Icons.casino_outlined, size: 16), label: const Text('Re-roll cat')),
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
              Labeled('Account', _accountDropdown(accts, acct, isNew ? (v) => setState(() { account = v; model = effort = ctx = null; }) : (_) {})),
              if (isNew) _modelFields(info, 'purrvisor', model: model, effort: effort, ctx: ctx, onModel: (v) => setState(() => model = v), onEffort: (v) => setState(() => effort = v), onCtx: (v) => setState(() => ctx = v)),
              if (isNew) _toysSection(ref, 'purrvisor', toyOverride, (v) => setState(() => toyOverride = v)),
              Labeled('Host node', _dropdown<String>(nodeId, [for (final n in nodes) (n.id, '${n.name}${n.online ? '' : ' (offline)'} · docker: ${n.caps.dockerMode}')], isNew ? (v) => setState(() => node = v) : (_) {}, none: 'Default (always-on node)')),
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
              Labeled('Notification level', _dropdown<String>(notify, const [('quiet', 'Quiet'), ('normal', 'Normal'), ('verbose', 'Verbose')], (v) => setState(() => notify = v ?? 'normal'))),
              const SizedBox(height: 8),
              FilledButton(
                onPressed: () async {
                  final api = ref.read(apiProvider);
                  final nav = ref.read(selectionProvider.notifier);
                  String? newId;
                  final ok = await guarded(context, () async {
                    if (isNew) {
                      if (acct == null) throw ApiException('Pick an account');
                      final m = _withDefault(info, 'purrvisor', 'model', model), ef = _withDefault(info, 'purrvisor', 'effort', effort), cx = _withDefault(info, 'purrvisor', 'context_size', ctx);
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

class SpawnScreen extends ConsumerStatefulWidget {
  const SpawnScreen({super.key});
  @override
  ConsumerState<SpawnScreen> createState() => _SpawnState();
}

class _SpawnState extends ConsumerState<SpawnScreen> {
  final name = TextEditingController(), task = TextEditingController(), branch = TextEditingController();
  String seed = _newSeed(), kind = 'agent';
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
    final acct = _defaultAccount(accts, account, chosen);
    final nodeId = _defaultNode(node, chosen);
    final info = _infoFor(ref, acct);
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
                OutlinedButton.icon(onPressed: () => setState(() => seed = _newSeed()), icon: const Icon(Icons.casino_outlined, size: 16), label: const Text('Re-roll')),
                const SizedBox(width: 16),
                SegmentedButton<String>(segments: const [ButtonSegment(value: 'agent', label: Text('Kitten')), ButtonSegment(value: 'purrvisor', label: Text('Purrvisor'))], selected: {kind}, onSelectionChanged: (s) => setState(() { kind = s.first; model = effort = ctx = null; toyOverride = null; })),
              ]),
              const SizedBox(height: 14),
              Labeled('Name', TextField(controller: name, decoration: InputDecoration(helperText: 'Leave as is for a funny cat name', suffixIcon: IconButton(tooltip: 'Another funny cat name', icon: const Icon(Icons.casino_outlined, size: 16), onPressed: _suggest)))),
              Labeled('Project', _dropdown<String>(project, [for (final p in projects) (p.id, p.name)], (v) => setState(() => project = v), none: 'No project (just chat, attach one later)')),
              Labeled('Account', _accountDropdown(accts, acct, (v) => setState(() { account = v; model = effort = ctx = null; }))),
              _modelFields(info, kind, model: model, effort: effort, ctx: ctx, onModel: (v) => setState(() => model = v), onEffort: (v) => setState(() => effort = v), onCtx: (v) => setState(() => ctx = v)),
              _toysSection(ref, kind, toyOverride, (v) => setState(() => toyOverride = v)),
              Labeled('Node', _dropdown<String>(nodeId, [for (final n in nodes) (n.id, '${n.name}${n.online ? '' : ' (offline)'} · docker: ${n.caps.dockerMode}')], (v) => setState(() => node = v), none: 'Auto')),
              if (project != null) Labeled('Branch (optional)', TextField(controller: branch)),
              Labeled('Task', TextField(controller: task, minLines: 4, maxLines: 10, decoration: const InputDecoration(hintText: 'What should it do?'))),
              FilledButton(
                onPressed: () async {
                  final api = ref.read(apiProvider);
                  final nav = ref.read(selectionProvider.notifier);
                  String? id;
                  final ok = await guarded(context, () async {
                    if (acct == null) throw ApiException('Pick an account');
                    final m = _withDefault(info, kind, 'model', model), ef = _withDefault(info, kind, 'effort', effort), cx = _withDefault(info, kind, 'context_size', ctx);
                    final a = await api.spawnAgent({
                      if (name.text.trim().isNotEmpty) 'name': name.text.trim(),
                      'kind': kind,
                      if (project != null) 'project_id': project,
                      'model': ?m,
                      if (ef != null || cx != null || toyOverride != null) 'settings': {'effort': ?ef, 'context_size': ?cx, if (toyOverride != null) 'disabled_toys': toyOverride!.toList()},
                      'account_id': acct,
                      'node_id': ?nodeId,
                      if (task.text.trim().isNotEmpty) 'task': task.text.trim(),
                      if (branch.text.trim().isNotEmpty) 'branch': branch.text.trim(),
                    });
                    id = a.id;
                    await api.patchAgent(a.id, {'avatar_seed': seed});
                  });
                  ref.invalidate(agentsProvider);
                  if (ok && id != null) nav.go(AppView.agent, id: id!);
                },
                child: const Text('Spawn'),
              ),
            ]),
          ),
        ),
      ]),
    );
  }
}

// ---------------------------------------------------------------- add project

class AddProjectScreen extends ConsumerStatefulWidget {
  const AddProjectScreen({super.key});
  @override
  ConsumerState<AddProjectScreen> createState() => _AddProjectState();
}

class _AddProjectState extends ConsumerState<AddProjectScreen> {
  final q = TextEditingController(), emptyName = TextEditingController();
  List<GithubRepo> repos = [];
  bool loading = false;
  String? error;

  Future<void> _search() async {
    setState(() {
      loading = true;
      error = null;
    });
    try {
      final r = await ref.read(apiProvider).githubRepos(q.text.trim());
      if (mounted) setState(() => repos = r);
    } catch (e) {
      if (mounted) setState(() => error = '$e');
    } finally {
      if (mounted) setState(() => loading = false);
    }
  }

  Future<void> _create(Json body) async {
    final nav = ref.read(selectionProvider.notifier);
    Project? p;
    final ok = await guarded(context, () async => p = await ref.read(apiProvider).createProject(body), ok: 'Project created');
    ref.invalidate(projectsProvider);
    if (ok && p != null) nav.go(AppView.project, id: p!.id);
  }

  @override
  Widget build(BuildContext context) {
    return DefaultTabController(
      length: 3,
      child: PageFrame(
        title: 'Add project',
        child: Column(children: [
          const Align(alignment: Alignment.centerLeft, child: TabBar(isScrollable: true, tabAlignment: TabAlignment.start, indicatorColor: C.accent, tabs: [Tab(text: 'GitHub'), Tab(text: 'From node'), Tab(text: 'Empty')])),
          Expanded(
            child: TabBarView(children: [
              Padding(
                padding: const EdgeInsets.all(16),
                child: Column(children: [
                  Row(children: [
                    Expanded(child: TextField(controller: q, onSubmitted: (_) => _search(), decoration: const InputDecoration(hintText: 'Search your GitHub repos', prefixIcon: Icon(Icons.search, size: 16)))),
                    const SizedBox(width: 8),
                    FilledButton(onPressed: _search, child: const Text('Search')),
                  ]),
                  const SizedBox(height: 8),
                  if (loading) const LinearProgressIndicator(minHeight: 2),
                  if (error != null) Text(error!, style: const TextStyle(color: C.bad)),
                  Expanded(
                    child: ListView(children: [
                      for (final r in repos)
                        ListTile(
                          dense: true,
                          leading: const Icon(Icons.folder_outlined, size: 18),
                          title: Text(r.name),
                          subtitle: Text(r.description, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim)),
                          trailing: OutlinedButton(onPressed: () => _create({'name': r.name.split('/').last, 'upstream_kind': 'github', 'upstream_url': r.url}), child: const Text('Add')),
                        ),
                    ]),
                  ),
                ]),
              ),
              const Center(child: Text('Listing projects on peer nodes needs an API endpoint (see NOTES.md).', style: TextStyle(color: C.dim))),
              Padding(
                padding: const EdgeInsets.all(16),
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Labeled('Project name', TextField(controller: emptyName)),
                  FilledButton(onPressed: () => _create({'name': emptyName.text.trim(), 'upstream_kind': 'none'}), child: const Text('Create empty project')),
                ]),
              ),
            ]),
          ),
        ]),
      ),
    );
  }
}
