import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/login_node_logic.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/local_model_state_row.dart';
import 'package:meowstro/ui/settings/login_wizard.dart';
import 'package:meowstro/ui/settings/provider_defaults.dart';
import 'package:meowstro/ui/settings/readiness_chip.dart';
import 'package:meowstro/ui/theme.dart';

class AccountCard extends ConsumerStatefulWidget {
  final Account a;
  const AccountCard(this.a, {super.key});
  @override
  ConsumerState<AccountCard> createState() => _AccountCardState();
}

class _AccountCardState extends ConsumerState<AccountCard> {
  bool open = false;

  Future<void> _rename(BuildContext context) async {
    final ctl = TextEditingController(text: widget.a.label);
    final name = await showDialog<String>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Rename account'),
        content: TextField(controller: ctl, autofocus: true, decoration: const InputDecoration(labelText: 'Label'), onSubmitted: (v) => Navigator.pop(ctx, v)),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(ctx, ctl.text), child: const Text('Save')),
        ],
      ),
    );
    final label = name?.trim();
    if (label == null || label.isEmpty || label == widget.a.label || !context.mounted) return;
    await guarded(context, () => ref.read(apiProvider).patchAccount(widget.a.id, {'label': label}), ok: 'Renamed');
    ref.invalidate(accountsProvider);
    ref.invalidate(usageProvider);
  }

  void _login(BuildContext context, String? nodeId, {String? method}) => showDialog<void>(
      context: context,
      builder: (_) => LoginWizardDialog(accountId: widget.a.id, provider: widget.a.provider, accountLabel: widget.a.label, nodeId: nodeId, method: method));

  @override
  Widget build(BuildContext context) {
    final a = widget.a;
    // every node's row (account_node syncs), each replaced by a reachable peer's own fresher copy
    final peers = ref.watch(loginPeersProvider);
    final nodes = mergedAccountNodes(a, {for (final p in peers) p.id: (p.name, ref.watch(nodeAccountsProvider(p.id)).asData?.value)});
    final selfId = ref.watch(nodesProvider).asData?.value.where((n) => n.isSelf).firstOrNull?.id ?? '';
    final target = loginTargetNode(nodes, selfId);
    final canLogin = a.provider != 'ollama' && a.protocol != 'local-llm';
    return Card(
      child: Column(children: [
        ListTile(
          onTap: () => setState(() => open = !open),
          title: Row(children: [ProviderIcon(a.provider, size: 18), const SizedBox(width: 8), Flexible(child: Text(a.label))]),
          subtitle: Wrap(spacing: 6, children: [
            Pill(a.protocol),
            Pill(a.credentialKind == 'token' ? 'portable token' : 'interactive login'),
            for (final n in nodes)
              ReadinessChip(
                n,
                key: ValueKey('readiness-${a.id}-${n.nodeId}'),
                meter: isMeterNode(a, n),
                action: chipAction(a, n),
                // "Sign in on <node>" runs the wizard on that node (a peer through its own client); the meter action
                // is a browser sign-in there
                onTap: switch (chipAction(a, n)) {
                  ChipAction.signIn => () => _login(context, n.nodeId == selfId ? null : n.nodeId),
                  ChipAction.meter => () => _login(context, n.nodeId == selfId ? null : n.nodeId, method: 'login'),
                  null => null,
                },
              ),
          ]),
          trailing: Row(mainAxisSize: MainAxisSize.min, children: [
            if (target != null && canLogin)
              OutlinedButton(key: ValueKey('login-${a.id}'), onPressed: () => _login(context, target == selfId ? null : target), child: const Text('Log in'))
            else if (peers.isNotEmpty && canLogin)
              TinyIcon(Icons.login, 'Log in on another node', () => _login(context, peers.first.id)),
            TinyIcon(Icons.edit_outlined, 'Rename', () => _rename(context)),
            TinyIcon(Icons.delete_outline, 'Remove', () async {
              await guarded(context, () => ref.read(apiProvider).deleteAccount(a.id));
              ref.invalidate(accountsProvider);
            }),
            Icon(open ? Icons.expand_less : Icons.expand_more, size: 20, color: C.dim),
          ]),
        ),
        if (a.provider == 'ollama') LocalModelStateRow(a),
        if (open) ProviderDefaults(a.provider),
      ]),
    );
  }
}
