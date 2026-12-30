
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/mcp_server_logic.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/settings/form_helpers.dart';
import 'package:meowstro/ui/settings/issue_sync_section.dart';
import 'package:meowstro/ui/settings/mcp_server_picker.dart';
import 'package:meowstro/ui/settings/repo_credential_picker.dart';
import 'package:meowstro/ui/settings/secrets_section.dart';
import 'package:meowstro/ui/settings/snapshot_exclude_section.dart';

class ProjectSettingsScreen extends ConsumerStatefulWidget {
  final String projectId;
  const ProjectSettingsScreen(this.projectId, {super.key});
  @override
  ConsumerState<ProjectSettingsScreen> createState() => _ProjectSettingsState();
}

class _ProjectSettingsState extends ConsumerState<ProjectSettingsScreen> {
  final name = TextEditingController(), branch = TextEditingController(), context_ = TextEditingController(), prefix = TextEditingController(), setup = TextEditingController(), test = TextEditingController();
  String? account, node, credId;
  bool autoCheckpoint = false, approvePr = true, docker = false;
  Set<String> mcp = {};
  String? loadedFor;

  void _load(Project p) {
    if (loadedFor == p.id) return;
    loadedFor = p.id;
    name.text = p.name;
    branch.text = p.defaultBranch;
    context_.text = p.context;
    credId = p.gitCredentialId.isEmpty ? null : p.gitCredentialId;
    final s = p.settings;
    account = s['default_account_id']?.toString();
    node = s['default_node_id']?.toString();
    prefix.text = (s['branch_prefix'] ?? '').toString();
    setup.text = (s['setup_command'] ?? '').toString();
    test.text = (s['test_command'] ?? '').toString();
    autoCheckpoint = s['auto_checkpoint'] == true;
    approvePr = s['approval_before_pr'] != false;
    docker = s['docker_allowed'] == true;
    mcp = jStrs(s['mcp_servers']).toSet();
  }

  /// The picked MCP servers that the registry still has (all of them while the registry is not loaded).
  List<String> get _registeredMcp {
    final registry = ref.read(mcpServersProvider).value;
    return (registry == null ? mcp : registeredNames(mcp, registry)).toList()..sort();
  }

  @override
  void initState() {
    super.initState();
    // the registry may have changed outside the UI (REST) since it was last read
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) ref.invalidate(mcpServersProvider);
    });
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
              if (p.upstreamKind != 'none')
                Labeled(
                    'Repo credential',
                    repoCredentialPicker(
                      creds: ref.watch(gitCredentialsProvider).value ?? const [],
                      value: credId,
                      resolved: p.gitCredential,
                      onChanged: (v) => setState(() => credId = v),
                    )),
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
              Labeled('Account', accountDropdown(accts, account, (v) => setState(() => account = v), none: 'No default')),
              Labeled('Node', dropdownField<String>(node, [for (final n in nodes) (n.id, n.name)], (v) => setState(() => node = v), none: 'No default')),
              Labeled('Branch prefix', TextField(controller: prefix, decoration: const InputDecoration(hintText: 'agent/'))),
              SwitchListTile(value: autoCheckpoint, onChanged: (v) => setState(() => autoCheckpoint = v), title: const Text('Auto-checkpoint'), dense: true, contentPadding: EdgeInsets.zero),
              SwitchListTile(value: approvePr, onChanged: (v) => setState(() => approvePr = v), title: const Text('Approval before PR / push'), dense: true, contentPadding: EdgeInsets.zero),
              SwitchListTile(value: docker, onChanged: (v) => setState(() => docker = v), title: const Text('Docker allowed'), dense: true, contentPadding: EdgeInsets.zero),
              Labeled('Worktree setup command', TextField(controller: setup, style: mono)),
              Labeled('Test command', TextField(controller: test, style: mono)),
              const SizedBox(height: 18),
              const Text('MCP servers', style: TextStyle(fontWeight: FontWeight.w600)),
              const SizedBox(height: 4),
              const Text('Cats in this project get these, unless a cat has its own list.', style: TextStyle(color: C.dim, fontSize: 12)),
              const SizedBox(height: 6),
              McpServerPicker(servers: ref.watch(mcpServersProvider).value ?? const [], selected: mcp, onChanged: (s) => setState(() => mcp = s)),
              const SizedBox(height: 8),
              Row(children: [
                FilledButton(
                    onPressed: () async {
                      final ok = await guarded(context, () => ref.read(apiProvider).patchProject(p.id, {
                            'name': name.text.trim(),
                            'default_branch': branch.text.trim(),
                            'context': context_.text,
                            'git_credential_id': credId ?? '',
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
                              'mcp_servers': _registeredMcp,
                            },
                          }), ok: 'Saved');
                      if (ok) ref.invalidate(projectsProvider);
                    },
                    child: const Text('Save')),
                const SizedBox(width: 10),
                const Text('Archive/remove is not in the API yet.', style: TextStyle(color: C.dim, fontSize: 11.5)),
              ]),
              const SizedBox(height: 18),
              IssueSyncSection(p.id),
              const SizedBox(height: 18),
              SnapshotExcludeSection(p.id),
              const SizedBox(height: 18),
              SecretsSection(projectId: p.id),
            ]),
          ),
        ),
      ]),
    );
  }
}
