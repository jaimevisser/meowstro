import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/theme.dart';

/// Checkboxes over the node's MCP server registry; [selected] holds the chosen names.
class McpServerPicker extends StatelessWidget {
  final List<McpServer> servers;
  final Set<String> selected;
  final ValueChanged<Set<String>> onChanged;
  const McpServerPicker({super.key, required this.servers, required this.selected, required this.onChanged});

  @override
  Widget build(BuildContext context) {
    if (servers.isEmpty) {
      return const Text('No MCP servers registered yet. Add them in Settings → MCP servers.', style: TextStyle(color: C.dim, fontSize: 11.5));
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final s in servers)
          CheckboxListTile(
            key: ValueKey('mcp-pick-${s.name}'),
            dense: true,
            contentPadding: EdgeInsets.zero,
            controlAffinity: ListTileControlAffinity.leading,
            value: selected.contains(s.name),
            title: Text(s.name),
            subtitle: s.description.isEmpty ? null : Text(s.description, style: const TextStyle(fontSize: 11.5, color: C.dim)),
            onChanged: (v) {
              final next = {...selected};
              if (v == true) {
                next.add(s.name);
              } else {
                next.remove(s.name);
              }
              onChanged(next);
            },
          ),
      ],
    );
  }
}
