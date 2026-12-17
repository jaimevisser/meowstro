import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/local_model_state_row.dart';
import 'package:meowstro/ui/settings/login_wizard.dart';
import 'package:meowstro/ui/settings/provider_defaults.dart';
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

  @override
  Widget build(BuildContext context) {
    final a = widget.a;
    return Card(
      child: Column(children: [
        ListTile(
          onTap: () => setState(() => open = !open),
          title: Row(children: [ProviderIcon(a.provider, size: 18), const SizedBox(width: 8), Flexible(child: Text(a.label))]),
          subtitle: Wrap(spacing: 6, children: [
            Pill(a.protocol),
            Pill(a.credentialKind == 'token' ? 'portable token' : 'interactive login'),
            for (final n in a.nodes) Pill('${n.nodeName}: ${n.status}', dot: n.status == 'ready' ? C.ok : (n.status == 'error' ? C.bad : C.warn)),
          ]),
          trailing: Row(mainAxisSize: MainAxisSize.min, children: [
            if (a.nodes.any((n) => n.status == 'logged_out'))
              OutlinedButton(
                  onPressed: () => showDialog<void>(context: context, builder: (_) => LoginWizardDialog(accountId: a.id, provider: a.provider, accountLabel: a.label)),
                  child: const Text('Log in')),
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
