import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/storage_cleanup_section.dart';
import 'package:meowstro/ui/theme.dart';

class StorageTab extends ConsumerStatefulWidget {
  const StorageTab({super.key});
  @override
  ConsumerState<StorageTab> createState() => _StorageTabState();
}

class _StorageTabState extends ConsumerState<StorageTab> {
  final path = TextEditingController();
  Json? info;
  String? error;
  bool moving = false;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final i = await ref.read(apiProvider).storage();
      if (mounted) setState(() => info = i);
    } catch (e) {
      if (mounted) setState(() => error = '$e');
    }
  }

  Future<void> _move({String? to, bool reset = false}) async {
    final what = reset ? 'back to the default location' : 'to $to';
    final ok = await showDialog<bool>(
      context: context,
      builder: (c) => AlertDialog(
        title: const Text('Move storage?'),
        content: Text('Everything (database, project repositories, worktrees, scratch folders and the node key) moves $what. '
            'The node restarts, so running kittens and terminals are interrupted. Provider logins stay where they are.'),
        actions: [TextButton(onPressed: () => Navigator.pop(c, false), child: const Text('Cancel')), FilledButton(onPressed: () => Navigator.pop(c, true), child: const Text('Move and restart'))],
      ),
    );
    if (ok != true || !mounted) return;
    setState(() {
      moving = true;
      error = null;
    });
    final api = ref.read(apiProvider);
    try {
      await api.moveStorage(path: to, reset: reset);
      // wait for the node to come back up on the new location
      await Future<void>.delayed(const Duration(seconds: 2));
      for (var i = 0; i < 60; i++) {
        try {
          final i2 = await api.storage();
          if (mounted) setState(() => info = i2);
          break;
        } catch (_) {
          await Future<void>.delayed(const Duration(seconds: 1));
        }
      }
      for (final p in [projectsProvider, agentsProvider, feedProvider, usageProvider, nodesProvider, accountsProvider]) {
        ref.invalidate(p);
      }
      if (mounted && (info?['last_error'] ?? '').toString().isNotEmpty) setState(() => error = info!['last_error'].toString());
    } catch (e) {
      if (mounted) setState(() => error = '$e');
    } finally {
      if (mounted) setState(() => moving = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final i = info;
    if (i == null) return Center(child: error == null ? const CircularProgressIndicator(strokeWidth: 2) : Text(error!, style: const TextStyle(color: C.bad)));
    final configurable = i['configurable'] == true;
    final data = (i['data_dir'] ?? '').toString(), def = (i['default_dir'] ?? '').toString();
    return ListView(padding: const EdgeInsets.all(16), children: [
      const Text('Storage', style: TextStyle(fontWeight: FontWeight.w600)),
      const SizedBox(height: 4),
      const Text('Where this node keeps its database, project repositories (bare clones) and agent worktrees. Pick a folder like ~/meowstro to browse repos and back everything up in one place.', style: TextStyle(color: C.dim, fontSize: 12)),
      const SizedBox(height: 14),
      Labeled('Current location', SelectableText(data, style: const TextStyle(fontFamily: 'monospace', fontSize: 12.5))),
      Wrap(spacing: 6, runSpacing: 4, children: [
        for (final e in const ['meowstro.db', 'node.key', 'repos/', 'work/ (worktrees)', 'scratch/']) Pill(e, icon: Icons.folder_outlined),
      ]),
      const SizedBox(height: 6),
      Text('Stays in ${i['state_dir']}: the local token and provider account logins (credentials live in the keychain, keyed to that path).', style: const TextStyle(color: C.dim, fontSize: 11.5)),
      const SizedBox(height: 16),
      if (!configurable)
        const Text('The location is fixed by --data / MEOWSTRO_DATA on this node, so it cannot be changed here.', style: TextStyle(color: C.warn))
      else ...[
        Labeled('Move everything to', TextField(controller: path, enabled: !moving, onChanged: (_) => setState(() {}), decoration: const InputDecoration(hintText: '~/meowstro'))),
        Row(children: [
          FilledButton(onPressed: moving || path.text.trim().isEmpty ? null : () => _move(to: path.text.trim()), child: Text(moving ? 'Moving…' : 'Move and restart')),
          const SizedBox(width: 8),
          OutlinedButton(onPressed: moving ? null : () => setState(() => path.text = '~/meowstro'), child: const Text('Use ~/meowstro')),
          const SizedBox(width: 8),
          if (data != def) TextButton(onPressed: moving ? null : () => _move(reset: true), child: const Text('Back to default')),
        ]),
        if (moving) const Padding(padding: EdgeInsets.only(top: 12), child: LinearProgressIndicator(minHeight: 2)),
      ],
      if (error != null) Padding(padding: const EdgeInsets.only(top: 12), child: Text(error!, style: const TextStyle(color: C.bad))),
      const SizedBox(height: 20),
      const Divider(height: 1, color: C.line),
      const SizedBox(height: 16),
      const StorageCleanupSection(),
    ]);
  }
}
