import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/actions.dart';
import 'package:meowstro/state/mcp_server_logic.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/mcp_server_picker.dart';
import 'package:meowstro/ui/theme.dart';

/// The cat's own MCP server list, or null when unset (it then inherits the project default).
List<String>? catMcpServers(Agent a) => a.settings['mcp_servers'] is List ? jStrs(a.settings['mcp_servers']) : null;

/// Chip in a cat's Settings tab: which registry MCP servers the cat gets; opens a dialog to change them.
class CatMcpServersChip extends ConsumerWidget {
  final Agent a;
  const CatMcpServersChip(this.a, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (ref.watch(mcpServersProvider).value == null) return const SizedBox.shrink();
    final own = catMcpServers(a);
    final label = own == null
        ? 'inherits project default'
        : own.isEmpty
        ? 'none'
        : own.join(', ');
    return Tooltip(
      message: 'MCP servers: $label',
      child: InkWell(
        key: const ValueKey('cat-mcp-chip'),
        borderRadius: BorderRadius.circular(12),
        onTap: () {
          ref.invalidate(mcpServersProvider);
          showDialog(context: context, builder: (_) => _CatMcpDialog(a));
        },
        child: Pill('MCP: $label', icon: Icons.extension_outlined),
      ),
    );
  }
}

class _CatMcpDialog extends ConsumerStatefulWidget {
  final Agent a;
  const _CatMcpDialog(this.a);
  @override
  ConsumerState<_CatMcpDialog> createState() => _CatMcpDialogState();
}

class _CatMcpDialogState extends ConsumerState<_CatMcpDialog> {
  late bool inherit = catMcpServers(widget.a) == null;
  late Set<String> picked = {...?catMcpServers(widget.a)};

  /// The project default(s) this cat would inherit: the servers of its projects.
  Set<String> _projectDefault(List<Project> projects) {
    final ids = {...widget.a.projectIds, if (widget.a.projectId.isNotEmpty) widget.a.projectId};
    return {
      for (final p in projects)
        if (ids.contains(p.id)) ...jStrs(p.settings['mcp_servers']),
    };
  }

  Future<void> _save() async {
    final nav = Navigator.of(context);
    final registry = ref.read(mcpServersProvider).value;
    final names = registry == null ? picked : registeredNames(picked, registry);
    await guarded(context, () => patchCatSettings(ref, widget.a.id, {'mcp_servers': inherit ? null : (names.toList()..sort())}), ok: 'Applies from the next message');
    if (mounted) nav.pop();
  }

  @override
  Widget build(BuildContext context) {
    final registry = ref.watch(mcpServersProvider);
    final servers = registry.value ?? const <McpServer>[];
    final projects = ref.watch(projectsProvider).value ?? const <Project>[];
    final fallback = _projectDefault(projects).toList()..sort();
    return AlertDialog(
      title: Text('${widget.a.name}\'s MCP servers'),
      content: SizedBox(
        width: 520,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              SwitchListTile(
                key: const ValueKey('mcp-inherit'),
                dense: true,
                contentPadding: EdgeInsets.zero,
                title: const Text('Inherit project default'),
                subtitle: Text(inherit ? 'Project default: ${fallback.isEmpty ? 'none' : fallback.join(', ')}' : 'Uses the list below instead.', style: const TextStyle(fontSize: 11.5, color: C.dim)),
                value: inherit,
                onChanged: (v) => setState(() => inherit = v),
              ),
              if (!inherit) ...[
                const SizedBox(height: 6),
                if (!registry.hasValue && !registry.hasError)
                  const Padding(
                    padding: EdgeInsets.all(12),
                    child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
                  )
                else
                  McpServerPicker(servers: servers, selected: picked, onChanged: (s) => setState(() => picked = s)),
              ],
              const SizedBox(height: 8),
              const Text('Their tools appear in the chat as mcp__<server>__<tool>. Applies from the next message.', style: TextStyle(color: C.dim, fontSize: 11.5)),
            ],
          ),
        ),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(context), child: const Text('Close')),
        FilledButton(onPressed: _save, child: const Text('Save')),
      ],
    );
  }
}
