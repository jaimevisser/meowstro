import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/mcp_server_dialog.dart';
import 'package:meowstro/ui/theme.dart';

/// Settings → MCP servers: the node's registry of extra MCP servers that cats can be given (e.g. Playwright).
class McpServersTab extends ConsumerWidget {
  const McpServersTab({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final servers = ref.watch(mcpServersProvider);
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Row(
          children: [
            const Expanded(
              child: Text('MCP servers', style: TextStyle(fontWeight: FontWeight.w600)),
            ),
            FilledButton.icon(
              onPressed: () => showDialog<bool>(context: context, builder: (_) => const McpServerDialog()),
              icon: const Icon(Icons.add, size: 16),
              label: const Text('Add server'),
            ),
          ],
        ),
        const SizedBox(height: 6),
        const Text(
          'Extra tools for cats, such as Playwright driving your own browser. A cat only gets the servers it is given (per cat, or the project default). Secret env and header values are stored on this node and shown masked.',
          style: TextStyle(color: C.dim, fontSize: 12),
        ),
        const SizedBox(height: 12),
        servers.when(
          loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
          error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
          data: (list) => list.isEmpty ? const Text('No MCP servers yet.', style: TextStyle(color: C.dim)) : Column(children: [for (final s in list) _ServerCard(s)]),
        ),
      ],
    );
  }
}

class _ServerCard extends ConsumerWidget {
  final McpServer s;
  const _ServerCard(this.s);
  @override
  Widget build(BuildContext context, WidgetRef ref) => Card(
    child: ListTile(
      key: ValueKey('mcp-${s.name}'),
      title: Text(s.name, style: mono),
      subtitle: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (s.description.isNotEmpty) Text(s.description, style: const TextStyle(fontSize: 12)),
          Text(
            s.target,
            style: const TextStyle(color: C.dim, fontSize: 11.5),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
          ),
          const SizedBox(height: 4),
          Wrap(spacing: 6, runSpacing: 4, children: [Pill(s.isStdio ? 'stdio' : 'http'), Pill(s.usedBy == 0 ? 'not used' : '${s.usedBy} ${s.usedBy == 1 ? 'cat' : 'cats'}')]),
        ],
      ),
      trailing: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          TinyIcon(
            Icons.edit_outlined,
            'Edit',
            () => showDialog<bool>(
              context: context,
              builder: (_) => McpServerDialog(existing: s),
            ),
          ),
          TinyIcon(Icons.delete_outline, 'Delete', () => _delete(context, ref)),
        ],
      ),
    ),
  );

  Future<void> _delete(BuildContext context, WidgetRef ref) async {
    final go = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text('Delete ${s.name}?'),
        content: Text(s.usedBy == 0 ? 'No cat uses it.' : 'It is removed from ${s.usedBy} ${s.usedBy == 1 ? 'cat' : 'cats'} and from every project default.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Delete')),
        ],
      ),
    );
    if (go != true || !context.mounted) return;
    await guarded(context, () => ref.read(apiProvider).deleteMcpServer(s.name), ok: 'Deleted ${s.name}');
    ref.invalidate(mcpServersProvider);
    ref.invalidate(agentsProvider);
    ref.invalidate(projectsProvider);
  }
}
