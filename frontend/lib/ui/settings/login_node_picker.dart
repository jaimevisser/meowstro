import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/login_node_logic.dart';
import 'package:meowstro/ui/theme.dart';

/// "Log in on: `node`" in the login wizard. [nodes] comes from [loginNodes] (this node first). [selectedId] is the
/// chosen node's id (this node's when local). [note] is why a peer fell back to local; [status] the account's
/// status on the chosen node (re-login only, null = unknown).
class LoginNodePicker extends StatelessWidget {
  final List<MNode> nodes;
  final String selectedId;
  final bool enabled, resolving;
  final String? note, status;
  final ValueChanged<MNode> onPick;
  const LoginNodePicker({
    super.key,
    required this.nodes,
    required this.selectedId,
    required this.onPick,
    this.enabled = true,
    this.resolving = false,
    this.note,
    this.status,
  });

  @override
  Widget build(BuildContext context) {
    final sel = nodes.where((n) => n.id == selectedId).firstOrNull;
    return Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              const Text('Log in on', style: TextStyle(color: C.dim, fontSize: 12)),
              const SizedBox(width: 10),
              DropdownButton<String>(
                key: const ValueKey('login-node'),
                value: sel?.id,
                isDense: true,
                onChanged: enabled && !resolving ? (id) => onPick(nodes.firstWhere((n) => n.id == id)) : null,
                items: [
                  for (final n in nodes) DropdownMenuItem(value: n.id, child: Text('${n.name}${n.isSelf ? ' (this device)' : (n.online ? '' : ' · offline')}')),
                ],
              ),
              if (resolving)
                const Padding(
                  padding: EdgeInsets.only(left: 8),
                  child: SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2)),
                ),
            ],
          ),
          if (status != null && sel != null)
            Text(
              'This account on ${sel.name}: ${accountStatusText(status!)}',
              key: const ValueKey('login-node-status'),
              style: const TextStyle(color: C.dim, fontSize: 12),
            ),
          if (note != null)
            Text(
              note!,
              key: const ValueKey('login-node-note'),
              style: const TextStyle(color: C.warn, fontSize: 12),
            ),
        ],
      ),
    );
  }
}
