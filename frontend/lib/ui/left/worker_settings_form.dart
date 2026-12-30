import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/theme.dart';

/// "Work for other nodes": whether this node runs jobs of paired nodes, and for which projects. Node-local (not synced).
/// It does not own the heavy slot count: that is the single limit of the heavy slots field above in the same dialog
/// (`PUT /settings/task-limits`). This form sends `enabled` and `projects` only, so a save never writes a count back.
/// The node answers 400 with a sentence when a project is not on this node.
class WorkerSettingsForm extends ConsumerStatefulWidget {
  const WorkerSettingsForm({super.key});
  @override
  ConsumerState<WorkerSettingsForm> createState() => _WorkerSettingsFormState();
}

class _WorkerSettingsFormState extends ConsumerState<WorkerSettingsForm> {
  bool _seeded = false, _saving = false, _enabled = false;
  Set<String> _projects = {};
  String? _error, _saved;

  /// Fills the form once, from the saved settings; after that the user's edits stay.
  void _seed(WorkerSettings w) {
    if (_seeded) return;
    _seeded = true;
    _enabled = w.enabled;
    _projects = w.projects.toSet();
  }

  Future<void> _save() async {
    setState(() {
      _saving = true;
      _error = null;
      _saved = null;
    });
    try {
      await ref.read(apiProvider).setWorkerSettings(WorkerSettings(enabled: _enabled, projects: [for (final p in _projects) p]));
      if (!mounted) return;
      ref.invalidate(workerSettingsProvider);
      ref.invalidate(nodesProvider);
      setState(() {
        _saving = false;
        _saved = 'Saved';
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = e.message;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final async = ref.watch(workerSettingsProvider);
    final projects = ref.watch(projectsProvider);
    return Column(key: const ValueKey('worker-settings'), crossAxisAlignment: CrossAxisAlignment.start, children: [
      const Text('Work for other nodes', style: TextStyle(fontWeight: FontWeight.w600)),
      const SizedBox(height: 4),
      const Text('Let paired cat trees run their commands on this node, for the projects you pick. They share the heavy slots, and never get an AI account or credentials here.', style: TextStyle(color: C.dim, fontSize: 12)),
      const SizedBox(height: 6),
      async.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (w) {
          _seed(w);
          return Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
            SwitchListTile(
              key: const ValueKey('worker-enabled'),
              value: _enabled,
              onChanged: (v) => setState(() => _enabled = v),
              title: const Text('Accept jobs from other nodes'),
              dense: true,
              contentPadding: EdgeInsets.zero,
            ),
            const SizedBox(height: 4),
            const Text('Projects', style: TextStyle(fontSize: 12, color: C.dim)),
            projects.when(
              loading: () => const Padding(padding: EdgeInsets.all(8), child: Center(child: CircularProgressIndicator(strokeWidth: 2))),
              error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
              data: (list) => list.isEmpty
                  ? const Text('No projects on this node yet.', key: ValueKey('worker-no-projects'), style: TextStyle(color: C.dim, fontSize: 12))
                  : Column(mainAxisSize: MainAxisSize.min, children: [
                      for (final p in list)
                        CheckboxListTile(
                          key: ValueKey('worker-project-${p.id}'),
                          value: _projects.contains(p.id),
                          onChanged: (v) => setState(() => v == true ? _projects.add(p.id) : _projects.remove(p.id)),
                          title: Text(p.name),
                          dense: true,
                          controlAffinity: ListTileControlAffinity.leading,
                          contentPadding: EdgeInsets.zero,
                        ),
                    ]),
            ),
            const SizedBox(height: 8),
            Row(children: [
              FilledButton(key: const ValueKey('worker-save'), onPressed: _saving ? null : _save, child: const Text('Save')),
              const SizedBox(width: 12),
              if (_saved != null) Text(_saved!, key: const ValueKey('worker-saved'), style: const TextStyle(color: C.ok, fontSize: 12)),
              if (_error != null) Expanded(child: Text(_error!, key: const ValueKey('worker-error'), style: const TextStyle(color: C.bad, fontSize: 12))),
            ]),
          ]);
        },
      ),
    ]);
  }
}
