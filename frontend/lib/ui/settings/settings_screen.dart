import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/ui/settings/toys.dart';

import 'package:meowstro/state/connection.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/ui_prefs.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/settings/general_instructions.dart';
import 'package:meowstro/ui/settings/local_model.dart';
import 'package:meowstro/ui/settings/login_wizard.dart';

class SettingsScreen extends ConsumerStatefulWidget {
  const SettingsScreen({super.key});
  @override
  ConsumerState<SettingsScreen> createState() => _SettingsScreenState();
}

const _tabCount = 6;

class _SettingsScreenState extends ConsumerState<SettingsScreen> with SingleTickerProviderStateMixin {
  late final TabController _tabs = TabController(length: _tabCount, vsync: this, initialIndex: ref.read(settingsTabProvider).clamp(0, _tabCount - 1));

  @override
  void dispose() {
    _tabs.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    ref.listen(settingsTabProvider, (_, i) => _tabs.animateTo(i.clamp(0, _tabCount - 1)));
    return DefaultTabController(
      length: _tabCount,
      child: PageFrame(
        title: 'Settings',
        child: Column(children: [
          Align(
            alignment: Alignment.centerLeft,
            child: TabBar(controller: _tabs, onTap: (i) => ref.read(settingsTabProvider.notifier).set(i), isScrollable: true, tabAlignment: TabAlignment.start, indicatorColor: C.accent, tabs: [Tab(text: 'Accounts'), Tab(text: 'Toybox'), Tab(text: 'Cat Trees'), Tab(text: 'Storage'), Tab(text: 'Connection'), Tab(text: 'UI')]),
          ),
          Expanded(child: TabBarView(controller: _tabs, children: [const _AccountsTab(), const ToyboxTab(), const _NodesTab(), const _StorageTab(), const _ConnectionTab(), const _UiTab()])),
        ]),
      ),
    );
  }
}

/// Settings > UI: how the app shows cats. Remembered on this device.
class _UiTab extends ConsumerWidget {
  const _UiTab();
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final hideCat = ref.watch(hideCatMessagesProvider);
    final filterCats = ref.watch(filterCatsProvider);
    final notifyPurrs = ref.watch(notifyPurrsProvider);
    final notifyHairballs = ref.watch(notifyHairballsProvider);
    final bounceDock = ref.watch(bounceDockProvider);
    return ListView(padding: const EdgeInsets.all(16), children: [
      const Text('UI', style: TextStyle(fontWeight: FontWeight.w600)),
      const SizedBox(height: 8),
      SwitchListTile(
        key: const ValueKey('ui-hide-cat-messages'),
        value: hideCat,
        onChanged: (v) => ref.read(hideCatMessagesProvider.notifier).set(v),
        title: const Text('Hide cat-to-cat messages in the chat'),
        subtitle: const Text('The chat tab shows only your messages and the cat\'s own. Cat-to-cat messages stay on the Messages tab.', style: TextStyle(color: C.dim, fontSize: 12)),
        contentPadding: EdgeInsets.zero,
      ),
      SwitchListTile(
        key: const ValueKey('ui-filter-cats'),
        value: filterCats,
        onChanged: (v) => ref.read(filterCatsProvider.notifier).set(v),
        title: const Text('Filter cats by selection'),
        subtitle: const Text('The Purrvisors and Kittens lists show only the cats of the selected project, or of the selected cat\'s Purrvisor (for a kitten: its parent and siblings).', style: TextStyle(color: C.dim, fontSize: 12)),
        contentPadding: EdgeInsets.zero,
      ),
      SwitchListTile(
        key: const ValueKey('ui-notify-purrs'),
        value: notifyPurrs,
        onChanged: (v) => ref.read(notifyPurrsProvider.notifier).set(v),
        title: const Text('Notify on new purrs'),
        subtitle: const Text('Show a system notification when a purr arrives. Clicking it opens the purr.', style: TextStyle(color: C.dim, fontSize: 12)),
        contentPadding: EdgeInsets.zero,
      ),
      SwitchListTile(
        key: const ValueKey('ui-notify-hairballs'),
        value: notifyHairballs,
        onChanged: (v) => ref.read(notifyHairballsProvider.notifier).set(v),
        title: const Text('Notify on new hairballs'),
        subtitle: const Text('Show a system notification when a hairball arrives (a question, an approval or a diff). Clicking it opens the hairball.', style: TextStyle(color: C.dim, fontSize: 12)),
        contentPadding: EdgeInsets.zero,
      ),
      SwitchListTile(
        key: const ValueKey('ui-bounce-dock'),
        value: bounceDock,
        onChanged: (v) => ref.read(bounceDockProvider.notifier).set(v),
        title: const Text('Bounce the Dock icon for new hairballs'),
        subtitle: const Text('When Meowstro is in the background and a hairball needs you, the Dock icon bounces until you open the app.', style: TextStyle(color: C.dim, fontSize: 12)),
        contentPadding: EdgeInsets.zero,
      ),
    ]);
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
        const Expanded(child: Text('Cat Trees', style: TextStyle(fontWeight: FontWeight.w600))),
        FilledButton.icon(onPressed: () => showDialog<void>(context: context, builder: (_) => const AddNodeDialog()), icon: const Icon(Icons.add, size: 16), label: const Text('Add cat tree')),
      ]),
      const SizedBox(height: 12),
      const _PairingKeyCard(),
      nodes.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (list) => Column(children: [
          for (final n in list)
            Card(
              child: ListTile(
                leading: Icon(Icons.circle, size: 12, color: n.online ? C.ok : C.bad),
                title: Text('${n.name}${n.isSelf ? ' (this device)' : ''}'),
                trailing: TinyIcon(Icons.edit_outlined, 'Rename', () => _renameNode(context, ref, n)),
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
      const GeneralInstructionsCard(),
    ]);
  }
}

Future<void> _renameNode(BuildContext context, WidgetRef ref, MNode n) async {
  final ctl = TextEditingController(text: n.name);
  final name = await showDialog<String>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: const Text('Rename cat tree'),
      content: TextField(controller: ctl, autofocus: true, decoration: const InputDecoration(labelText: 'Name'), onSubmitted: (v) => Navigator.pop(ctx, v)),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Cancel')),
        FilledButton(onPressed: () => Navigator.pop(ctx, ctl.text), child: const Text('Save')),
      ],
    ),
  );
  final v = name?.trim();
  if (v == null || v.isEmpty || v == n.name || !context.mounted) return;
  await guarded(context, () => ref.read(apiProvider).renameNode(n.id, v), ok: 'Renamed');
  ref.invalidate(nodesProvider);
  ref.invalidate(agentsProvider);
  ref.invalidate(accountsProvider);
  ref.invalidate(projectsProvider);
}

/// This node's pairing key: the one thing another node needs (with the URL) to pair with it. Rotating it cuts off nodes paired with the old key.
class _PairingKeyCard extends ConsumerStatefulWidget {
  const _PairingKeyCard();
  @override
  ConsumerState<_PairingKeyCard> createState() => _PairingKeyCardState();
}

class _PairingKeyCardState extends ConsumerState<_PairingKeyCard> {
  bool shown = false;

  Widget _frame(List<Widget> children) => Card(
        margin: const EdgeInsets.only(bottom: 12),
        child: Padding(padding: const EdgeInsets.all(12), child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [const Text('Pairing key of this node', style: TextStyle(fontWeight: FontWeight.w600)), const SizedBox(height: 2), ...children])),
      );

  @override
  Widget build(BuildContext context) {
    return ref.watch(pairingProvider).when(
          loading: () => _frame([const Text('Loading…', style: TextStyle(color: C.dim, fontSize: 12))]),
          error: (e, _) => _frame([
            Text('Could not load the pairing key: $e', style: const TextStyle(color: C.bad, fontSize: 12)),
            TextButton(onPressed: () => ref.invalidate(pairingProvider), child: const Text('Retry')),
          ]),
          data: (i) {
            final key = (i['key'] ?? '').toString();
            return _frame([
              Text(
                i['enabled'] == true
                    ? 'Other nodes pair with this one using its URL and this key. Treat it like a password; rotating it cuts off nodes paired with the old key.'
                    : 'Pairing is switched off on this node (--no-pairing-key).',
                style: const TextStyle(color: C.dim, fontSize: 12),
              ),
              if (i['enabled'] == true) ...[
                const SizedBox(height: 8),
                Row(children: [
                  Expanded(child: SelectableText(shown ? key : '•' * 24, style: mono)),
                  TinyIcon(shown ? Icons.visibility_off_outlined : Icons.visibility_outlined, shown ? 'Hide' : 'Show', () => setState(() => shown = !shown)),
                  TinyIcon(Icons.copy, 'Copy', () async {
                    await Clipboard.setData(ClipboardData(text: key));
                    if (context.mounted) toast(context, 'Pairing key copied');
                  }),
                  TextButton(
                    onPressed: () async {
                      final ok = await showDialog<bool>(
                        context: context,
                        builder: (ctx) => AlertDialog(
                          title: const Text('Rotate pairing key?'),
                          content: const Text('Nodes paired with the current key lose access until you give them the new one.'),
                          actions: [TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')), FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Rotate'))],
                        ),
                      );
                      if (ok != true || !context.mounted) return;
                      final done = await guarded(context, () => ref.read(apiProvider).rotatePairing(), ok: 'New pairing key created');
                      ref.invalidate(pairingProvider);
                      if (done && mounted) setState(() => shown = true);
                    },
                    child: const Text('Rotate'),
                  ),
                ]),
              ],
            ]);
          },
        );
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
        title: const Text('Add cat tree'),
        content: SizedBox(
          width: 420,
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Labeled('Node URL', TextField(controller: url, decoration: const InputDecoration(hintText: 'https://lab-box:7777'))),
            Labeled('Pairing key', TextField(controller: token, obscureText: true, decoration: const InputDecoration(hintText: 'run `meowstro pair` on that node'))),
          ]),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(
              onPressed: () async {
                final nav = Navigator.of(context);
                final ok = await guarded(context, () => ref.read(apiProvider).addNode(url.text.trim(), key: token.text.trim()), ok: 'Cat tree added');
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
          for (final kind in const [('purrvisor', 'Purrvisors'), ('agent', 'Kittens')]) ...[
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

class _StorageTab extends ConsumerStatefulWidget {
  const _StorageTab();
  @override
  ConsumerState<_StorageTab> createState() => _StorageTabState();
}

class _StorageTabState extends ConsumerState<_StorageTab> {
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
    ]);
  }
}
