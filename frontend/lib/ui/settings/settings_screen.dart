import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../state/connection.dart';
import '../../models/models.dart';
import '../../state/providers.dart';
import '../common/widgets.dart';
import '../theme.dart';
import 'login_wizard.dart';

class SettingsScreen extends ConsumerWidget {
  const SettingsScreen({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return DefaultTabController(
      length: 3,
      child: PageFrame(
        title: 'Settings',
        child: Column(children: [
          const Align(
            alignment: Alignment.centerLeft,
            child: TabBar(isScrollable: true, tabAlignment: TabAlignment.start, indicatorColor: C.accent, tabs: [Tab(text: 'Accounts'), Tab(text: 'Nodes'), Tab(text: 'Connection')]),
          ),
          const Expanded(child: TabBarView(children: [_AccountsTab(), _NodesTab(), _ConnectionTab()])),
        ]),
      ),
    );
  }
}

class _AccountsTab extends ConsumerWidget {
  const _AccountsTab();
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final accts = ref.watch(accountsProvider);
    return ListView(padding: const EdgeInsets.all(16), children: [
      Row(children: [
        const Expanded(child: Text('Provider accounts', style: TextStyle(fontWeight: FontWeight.w600))),
        FilledButton.icon(onPressed: () => showDialog<void>(context: context, builder: (_) => const LoginWizardDialog()), icon: const Icon(Icons.add, size: 16), label: const Text('Add account')),
      ]),
      const SizedBox(height: 12),
      accts.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (list) => list.isEmpty
            ? const Text('No accounts yet. Add one to start agents.', style: TextStyle(color: C.dim))
            : Column(children: [
                for (final a in list) _AccountCard(a),
              ]),
      ),
    ]);
  }
}

class _NodesTab extends ConsumerWidget {
  const _NodesTab();
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final nodes = ref.watch(nodesProvider);
    return ListView(padding: const EdgeInsets.all(16), children: [
      Row(children: [
        const Expanded(child: Text('Nodes', style: TextStyle(fontWeight: FontWeight.w600))),
        FilledButton.icon(onPressed: () => showDialog<void>(context: context, builder: (_) => const AddNodeDialog()), icon: const Icon(Icons.add, size: 16), label: const Text('Add node')),
      ]),
      const SizedBox(height: 12),
      nodes.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (list) => Column(children: [
          for (final n in list)
            Card(
              child: ListTile(
                leading: Icon(Icons.circle, size: 12, color: n.online ? C.ok : C.bad),
                title: Text('${n.name}${n.isSelf ? ' (this device)' : ''}'),
                subtitle: Wrap(spacing: 6, runSpacing: 4, children: [
                  Pill(n.url.isEmpty ? 'local' : n.url),
                  Pill('docker: ${n.caps.dockerMode}'),
                  if (n.caps.os.isNotEmpty) Pill('${n.caps.os}/${n.caps.arch}'),
                  if (n.caps.inContainer) const Pill('container'),
                  if (n.caps.gh) const Pill('gh'),
                  if (n.caps.browser) const Pill('browser'),
                  if (!n.online && n.lastSeenAt > 0) Pill('seen ${relTime(n.lastSeenAt)}'),
                ]),
              ),
            ),
        ]),
      ),
    ]);
  }
}

class AddNodeDialog extends ConsumerStatefulWidget {
  const AddNodeDialog({super.key});
  @override
  ConsumerState<AddNodeDialog> createState() => _AddNodeDialogState();
}

class _AddNodeDialogState extends ConsumerState<AddNodeDialog> {
  final url = TextEditingController(), token = TextEditingController();
  @override
  Widget build(BuildContext context) => AlertDialog(
        title: const Text('Add node'),
        content: SizedBox(
          width: 420,
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Labeled('Node URL', TextField(controller: url, decoration: const InputDecoration(hintText: 'https://lab-box:7777'))),
            Labeled('Pairing token / code (optional)', TextField(controller: token, obscureText: true)),
          ]),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(
              onPressed: () async {
                final nav = Navigator.of(context);
                final ok = await guarded(context, () => ref.read(apiProvider).addNode(url.text.trim(), token: token.text.trim()), ok: 'Node added');
                ref.invalidate(nodesProvider);
                if (ok) nav.pop();
              },
              child: const Text('Pair')),
        ],
      );
}

class _ConnectionTab extends ConsumerStatefulWidget {
  const _ConnectionTab();
  @override
  ConsumerState<_ConnectionTab> createState() => _ConnectionTabState();
}

class _ConnectionTabState extends ConsumerState<_ConnectionTab> {
  late final url = TextEditingController(text: ref.read(apiProvider).baseUrl);
  final token = TextEditingController();
  @override
  Widget build(BuildContext context) {
    final ws = ref.watch(wsConnectedProvider).value ?? false;
    return ListView(padding: const EdgeInsets.all(16), children: [
      Row(children: [Icon(Icons.circle, size: 10, color: ws ? C.ok : C.warn), const SizedBox(width: 6), Text(ws ? 'Live updates connected' : 'Live updates reconnecting…')]),
      const SizedBox(height: 16),
      Labeled('Server URL', TextField(controller: url)),
      Labeled('Token (leave empty to keep current)', TextField(controller: token, obscureText: true)),
      Align(
          alignment: Alignment.centerLeft,
          child: FilledButton(
              onPressed: () => ref.read(connectionProvider.notifier).connect(url.text, token.text.isEmpty ? ref.read(apiProvider).token : token.text),
              child: const Text('Reconnect'))),
    ]);
  }
}

class _AccountCard extends ConsumerStatefulWidget {
  final Account a;
  const _AccountCard(this.a);
  @override
  ConsumerState<_AccountCard> createState() => _AccountCardState();
}

class _AccountCardState extends ConsumerState<_AccountCard> {
  bool open = false;

  @override
  Widget build(BuildContext context) {
    final a = widget.a;
    return Card(
      child: Column(children: [
        ListTile(
          onTap: () => setState(() => open = !open),
          title: Text('${a.provider} · ${a.label}'),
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
            TinyIcon(Icons.delete_outline, 'Remove', () async {
              await guarded(context, () => ref.read(apiProvider).deleteAccount(a.id));
              ref.invalidate(accountsProvider);
            }),
            Icon(open ? Icons.expand_less : Icons.expand_more, size: 20, color: C.dim),
          ]),
        ),
        if (open) _ProviderDefaults(a.provider),
      ]),
    );
  }
}

/// Default model / effort / context size for new kittens and Purrvisors of a provider (shared by all its accounts).
class _ProviderDefaults extends ConsumerWidget {
  final String provider;
  const _ProviderDefaults(this.provider);

  Widget _pick(BuildContext context, WidgetRef ref, ProviderInfo info, String kind, String field, String label, List<ModelOption> options) {
    final cur = info.defaultFor(kind, field);
    return Expanded(
      child: Padding(
        padding: const EdgeInsets.only(right: 8),
        child: DropdownButtonFormField<String>(
          initialValue: options.any((o) => o.id == cur) ? cur : '',
          isExpanded: true,
          decoration: InputDecoration(labelText: label, isDense: true),
          items: [for (final o in options) DropdownMenuItem(value: o.id, child: Text(o.id.isEmpty ? 'Provider default' : o.name))],
          onChanged: (v) async {
            final d = {
              'model': info.defaultFor(kind, 'model'),
              'effort': info.defaultFor(kind, 'effort'),
              'context_size': info.defaultFor(kind, 'context_size'),
              field: v ?? '',
            };
            await guarded(context, () => ref.read(apiProvider).setProviderDefaults(provider, kind, d), ok: 'Default saved');
            ref.invalidate(providerInfosProvider);
          },
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final info = ref.watch(providerInfosProvider).value?.where((p) => p.id == provider).firstOrNull;
    if (info == null) return const Padding(padding: EdgeInsets.all(12), child: LinearProgressIndicator(minHeight: 2));
    final hasAny = info.models.length > 1 || info.efforts.length > 1 || info.contexts.length > 1;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 4, 8, 14),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        const Divider(height: 1),
        const SizedBox(height: 10),
        const Text('Defaults', style: TextStyle(fontWeight: FontWeight.w600)),
        const Text('Used when a kitten or Purrvisor has no setting of its own. Applies to every account of this provider.', style: TextStyle(color: C.dim, fontSize: 11.5)),
        if (!hasAny) const Padding(padding: EdgeInsets.only(top: 8), child: Text('This provider has no model options.', style: TextStyle(color: C.dim))),
        if (hasAny)
          for (final kind in const [('agent', 'Kittens'), ('purrvisor', 'Purrvisors')]) ...[
            const SizedBox(height: 10),
            Text(kind.$2, style: const TextStyle(fontSize: 12, color: C.dim)),
            const SizedBox(height: 4),
            Row(children: [
              if (info.models.length > 1) _pick(context, ref, info, kind.$1, 'model', 'Model', info.models),
              if (info.efforts.length > 1) _pick(context, ref, info, kind.$1, 'effort', 'Effort', info.efforts),
              if (info.contexts.length > 1) _pick(context, ref, info, kind.$1, 'context_size', 'Context size', info.contexts),
            ]),
          ],
      ]),
    );
  }
}
