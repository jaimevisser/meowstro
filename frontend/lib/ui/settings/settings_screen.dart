import 'dart:async';
import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

import '../../models/models.dart';
import '../../state/connection.dart';
import '../../state/providers.dart';
import '../common/widgets.dart';
import '../theme.dart';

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
        FilledButton.icon(onPressed: () => showDialog<void>(context: context, builder: (_) => const AddAccountDialog()), icon: const Icon(Icons.add, size: 16), label: const Text('Add account')),
      ]),
      const SizedBox(height: 12),
      accts.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (list) => list.isEmpty
            ? const Text('No accounts yet. Add one to start agents.', style: TextStyle(color: C.dim))
            : Column(children: [
                for (final a in list)
                  Card(
                    child: ListTile(
                      title: Text('${a.provider} · ${a.label}'),
                      subtitle: Wrap(spacing: 6, children: [
                        Pill(a.protocol),
                        Pill(a.credentialKind == 'token' ? 'portable token' : 'interactive login'),
                        for (final n in a.nodes) Pill('${n.nodeName}: ${n.status}', dot: n.status == 'ready' ? C.ok : (n.status == 'error' ? C.bad : C.warn)),
                      ]),
                      trailing: Row(mainAxisSize: MainAxisSize.min, children: [
                        if (a.credentialKind == 'login')
                          OutlinedButton(
                              onPressed: () async {
                                final ws = await ref.read(apiProvider).accountLogin(a.id).catchError((Object e) {
                                  if (context.mounted) toast(context, '$e', error: true);
                                  return null;
                                });
                                if (ws != null && context.mounted) showDialog<void>(context: context, builder: (_) => PtyDialog(ws));
                              },
                              child: const Text('Login')),
                        TinyIcon(Icons.delete_outline, 'Remove', () async {
                          await guarded(context, () => ref.read(apiProvider).deleteAccount(a.id));
                          ref.invalidate(accountsProvider);
                        }),
                      ]),
                    ),
                  ),
              ]),
      ),
    ]);
  }
}

class AddAccountDialog extends ConsumerStatefulWidget {
  const AddAccountDialog({super.key});
  @override
  ConsumerState<AddAccountDialog> createState() => _AddAccountDialogState();
}

class _AddAccountDialogState extends ConsumerState<AddAccountDialog> {
  String provider = 'claude', protocol = 'claude-headless', kind = 'login';
  final label = TextEditingController(), token = TextEditingController(), command = TextEditingController();
  bool busy = false;

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: const Text('Add provider account'),
      content: SizedBox(
        width: 440,
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Labeled('Provider', DropdownButtonFormField<String>(initialValue: provider, items: [for (final p in ['claude', 'copilot', 'codex', 'gemini', 'other']) DropdownMenuItem(value: p, child: Text(p))], onChanged: (v) => setState(() => provider = v!))),
            Labeled('Protocol', DropdownButtonFormField<String>(initialValue: protocol, items: [for (final p in ['claude-headless', 'acp', 'fake']) DropdownMenuItem(value: p, child: Text(p))], onChanged: (v) => setState(() => protocol = v!))),
            Labeled('Label', TextField(controller: label, decoration: const InputDecoration(hintText: 'personal'))),
            if (protocol == 'acp') Labeled('Command', TextField(controller: command, decoration: const InputDecoration(hintText: 'gemini --experimental-acp'))),
            Labeled('Credential', SegmentedButton<String>(segments: const [ButtonSegment(value: 'login', label: Text('Interactive login')), ButtonSegment(value: 'token', label: Text('Portable token'))], selected: {kind}, onSelectionChanged: (s) => setState(() => kind = s.first))),
            if (kind == 'token') Labeled('Token', TextField(controller: token, obscureText: true)),
          ]),
        ),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
        FilledButton(
          onPressed: busy
              ? null
              : () async {
                  setState(() => busy = true);
                  final nav = Navigator.of(context);
                  Account? created;
                  final ok = await guarded(context, () async {
                    created = await ref.read(apiProvider).addAccount({
                      'provider': provider,
                      'protocol': protocol,
                      'label': label.text.trim(),
                      if (command.text.trim().isNotEmpty) 'command': command.text.trim(),
                      'credential_kind': kind,
                      if (kind == 'token' && token.text.isNotEmpty) 'token': token.text,
                    });
                  });
                  ref.invalidate(accountsProvider);
                  if (!mounted) return;
                  setState(() => busy = false);
                  if (ok) {
                    nav.pop();
                    if (kind == 'login' && created != null && context.mounted) {
                      final ws = await ref.read(apiProvider).accountLogin(created!.id).catchError((Object _) => null);
                      if (ws != null && context.mounted) showDialog<void>(context: context, builder: (_) => PtyDialog(ws));
                    }
                  }
                },
          child: const Text('Add'),
        ),
      ],
    );
  }
}

/// Minimal raw-text terminal over WS /ws/pty/{id} (login flows). Not a full emulator.
class PtyDialog extends ConsumerStatefulWidget {
  final String wsPath;
  const PtyDialog(this.wsPath, {super.key});
  @override
  ConsumerState<PtyDialog> createState() => _PtyDialogState();
}

class _PtyDialogState extends ConsumerState<PtyDialog> {
  WebSocketChannel? ch;
  final buf = StringBuffer();
  final input = TextEditingController();
  final scroll = ScrollController();
  StreamSubscription<dynamic>? sub;

  @override
  void initState() {
    super.initState();
    final api = ref.read(apiProvider);
    final base = Uri.parse(api.baseUrl);
    final uri = Uri(scheme: base.scheme == 'https' ? 'wss' : 'ws', host: base.host, port: base.hasPort ? base.port : null, path: widget.wsPath, queryParameters: {if (api.token.isNotEmpty) 'token': api.token});
    ch = WebSocketChannel.connect(uri);
    sub = ch!.stream.listen((m) {
      final t = m is String ? m : utf8.decode(m as List<int>, allowMalformed: true);
      setState(() => buf.write(t.replaceAll(RegExp(r'\x1B\[[0-9;?]*[A-Za-z]'), '')));
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (scroll.hasClients) scroll.jumpTo(scroll.position.maxScrollExtent);
      });
    }, onError: (Object e) => setState(() => buf.write('\n[connection error: $e]')), onDone: () => setState(() => buf.write('\n[closed]')));
  }

  @override
  void dispose() {
    sub?.cancel();
    ch?.sink.close();
    input.dispose();
    scroll.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Dialog(
        child: SizedBox(
          width: 700,
          height: 460,
          child: Column(children: [
            ListTile(title: const Text('Login terminal'), trailing: IconButton(icon: const Icon(Icons.close), onPressed: () => Navigator.pop(context))),
            Expanded(child: Container(width: double.infinity, color: C.code, padding: const EdgeInsets.all(8), child: SingleChildScrollView(controller: scroll, child: SelectableText(buf.toString(), style: mono.copyWith(fontSize: 11.5))))),
            Padding(
              padding: const EdgeInsets.all(8),
              child: TextField(controller: input, style: mono, decoration: const InputDecoration(hintText: 'type and press Enter'), onSubmitted: (v) {
                ch?.sink.add('$v\r');
                input.clear();
              }),
            ),
          ]),
        ),
      );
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
