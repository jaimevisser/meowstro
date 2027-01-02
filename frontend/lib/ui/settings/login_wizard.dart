import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/login_node_logic.dart';
import 'package:meowstro/state/login_wizard_logic.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/local_model_panel.dart';
import 'package:meowstro/ui/settings/login_node_picker.dart';
import 'package:meowstro/ui/settings/pty_view.dart';
import 'package:meowstro/ui/settings/wizard_error_box.dart';
import 'package:meowstro/ui/settings/wizard_spin.dart';
import 'package:meowstro/ui/theme.dart';

final providersCatalogProvider = FutureProvider.autoDispose<List<ProviderInfo>>((ref) => ref.watch(apiProvider).providers());

/// The provider catalog of a paired peer (its CLIs, install commands), through its own client.
final peerProvidersCatalogProvider = FutureProvider.autoDispose.family<List<ProviderInfo>, String>(
    (ref, nodeId) async => (await ref.watch(nodeClientProvider(nodeId).future)).providers(),
    retry: (_, _) => null);

/// Login wizard dialog. Pass [accountId] (+ [provider]) to re-login an existing account, skipping the provider step.
/// [nodeId] preselects the node to log in on (a paired peer's id; null = this node). On a peer every login call
/// (`/providers`, `/logins*`, `/ws/pty`) goes to that node's own client (docs/ui/storyboard.md "Log in on").
/// [method] forces the re-login's method ('login' = a Claude browser sign-in, which makes that node the meter node).
class LoginWizardDialog extends ConsumerStatefulWidget {
  final String? accountId, provider, accountLabel, nodeId, method;
  const LoginWizardDialog({super.key, this.accountId, this.provider, this.accountLabel, this.nodeId, this.method});
  @override
  ConsumerState<LoginWizardDialog> createState() => _LoginWizardState();
}

class _LoginWizardState extends ConsumerState<LoginWizardDialog> {
  ProviderInfo? provider;
  String? methodId;
  bool installing = false;
  String? installError;
  Object? _installToken;
  ApiCancel? _installCancel;
  bool showDev = false, showOthers = false, showDetails = false, busy = false;
  final label = TextEditingController();
  bool labelEdited = false;
  final paste = TextEditingController();
  String? startError;

  // "Meter node: <node>" (Claude setup-token): after the token, a browser sign-in on the same node for the meter.
  bool meter = true;
  String? _meterAccount; // set while the meter sign-in runs (the token's account)

  Login? login;
  bool _local = false; // the 'Local model (Ollama)' option was chosen: no login, see LocalModelPanel
  Timer? _poll;
  StreamSubscription<ApiEvent>? _sub;
  final _opened = <String>{};
  late final ApiClient _localApi = ref.read(apiProvider);

  // The node the login runs on: null = this node, else a paired peer and its client (the pairing key stays in it).
  String? _peerId;
  ApiClient? _peer;
  String? _nodeNote; // why a peer fell back to this node
  bool _resolving = false;
  ApiClient? _loginApi; // the client that started [login]: poll, input and cancel go to the same node
  ApiClient get _api => _peer ?? _localApi;
  ApiClient get _runApi => _loginApi ?? _api;

  bool get _relogin => widget.accountId != null;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) async {
      final id = widget.nodeId;
      if (id != null && id != _selfId) await _pickNode(id);
      if (_relogin && mounted) await _start();
    });
  }

  String get _selfId => ref.read(nodesProvider).asData?.value.where((n) => n.isSelf).firstOrNull?.id ?? '';
  String _nodeName(String? id) => id == null ? 'this node' : (ref.read(nodesProvider).asData?.value.where((n) => n.id == id).firstOrNull?.name ?? id);

  /// Switches the node the login runs on. A peer whose credential cannot be fetched falls back to this node with the
  /// reason shown. In a re-login a running login is cancelled and started again on the new node.
  Future<void> _pickNode(String id) async {
    final toPeer = id != _selfId;
    if ((toPeer ? id : null) == _peerId) return;
    if (!toPeer) {
      setState(() => _setNode(null, null, null));
    } else {
      setState(() {
        _resolving = true;
        _nodeNote = null;
      });
      try {
        final c = await ref.read(nodeClientProvider(id).future);
        if (!mounted) return;
        setState(() => _setNode(id, c, null));
      } catch (e) {
        ref.invalidate(nodeClientProvider(id)); // try again next time
        if (!mounted) return;
        setState(() => _setNode(null, null, credentialFallbackText(_nodeName(id), e)));
      } finally {
        if (mounted) setState(() => _resolving = false);
      }
    }
    if (_relogin && (login != null || startError != null) && mounted) await _retry();
  }

  void _setNode(String? id, ApiClient? c, String? note) {
    _peerId = id;
    _peer = c;
    _nodeNote = note;
    if (!_relogin) {
      provider = null;
      methodId = null;
      installError = null;
    }
  }

  @override
  void dispose() {
    _poll?.cancel();
    _sub?.cancel();
    final l = login;
    if (l != null && !l.terminal) _runApi.cancelLogin(l.id).catchError((Object _) {});
    label.dispose();
    paste.dispose();
    _installCancel?.cancel();
    super.dispose();
  }

  void _select(ProviderInfo p) {
    provider = p;
    methodId = null;
    showOthers = false;
    if (!labelEdited) label.text = defaultLabel(p);
  }

  Future<void> _start() async {
    setState(() {
      busy = true;
      startError = null;
    });
    try {
      final meterAcc = _meterAccount;
      final body = meterAcc != null
          ? <String, dynamic>{'provider': 'claude', 'account_id': meterAcc, 'method': 'login'}
          : <String, dynamic>{
              'provider': widget.provider ?? provider?.id,
              if (!_relogin && label.text.trim().isNotEmpty) 'label': label.text.trim(),
              'method': ?(widget.method ?? methodId),
              if (_relogin) 'account_id': widget.accountId,
            };
      final api = _api;
      final l = await api.startLogin(body);
      if (!mounted) {
        if (!l.terminal) api.cancelLogin(l.id).catchError((Object _) {});
        return;
      }
      _loginApi = api;
      _follow(l);
    } catch (e) {
      if (mounted) setState(() => startError = '$e');
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  void _follow(Login l) {
    _apply(l);
    _sub?.cancel();
    _sub = null;
    // this node's events carry its own logins only; a peer's login is followed by polling
    if (_loginApi == _localApi) {
      _sub = ref.read(eventBusProvider).stream.where((e) => e.type == 'login.updated' && e.payload['id']?.toString() == l.id).listen((e) => _apply(Login.fromJson(e.payload)));
    }
    _poll?.cancel();
    final api = _runApi;
    _poll = Timer.periodic(const Duration(seconds: 2), (_) async {
      try {
        final cur = await api.login(l.id);
        if (mounted) _apply(cur);
      } catch (_) {}
    });
  }

  void _apply(Login l) {
    if (!mounted) return;
    setState(() => login = l);
    if (l.terminal) {
      _poll?.cancel();
      if (l.state == 'done' && _meterAccount == null && _wantsMeter) {
        // the token is in: now the browser sign-in that makes this node the meter node, on the same node
        _meterAccount = l.accountId;
        _sub?.cancel();
        _loginApi = null;
        login = null;
        ref.invalidate(accountsProvider);
        unawaited(_start());
        return;
      }
      if (l.state == 'done') {
        ref.invalidate(accountsProvider);
        ref.invalidate(usageProvider);
        if (_peerId case final id?) ref.invalidate(nodeAccountsProvider(id));
      }
    }
    final key = autoOpenKey(l);
    if (key != null && _opened.add(key)) _openUrl(wizardView(l).url);
  }

  /// Whether this new Claude account gets a meter node after its token.
  bool get _wantsMeter => !_relogin && meter && offersMeter(provider?.id, methodId ?? provider?.defaultMethod?.id);

  Future<void> _openUrl(String url) async {
    try {
      await launchUrl(Uri.parse(url), mode: LaunchMode.externalApplication);
    } catch (_) {}
  }

  Future<void> _retry() async {
    final old = login;
    _poll?.cancel();
    _sub?.cancel();
    if (old != null && !old.terminal) _runApi.cancelLogin(old.id).catchError((Object _) {});
    _loginApi = null;
    setState(() => login = null);
    await _start();
  }

  Future<void> _submitPaste() async {
    final l = login;
    if (l == null || paste.text.trim().isEmpty) return;
    await guarded(context, () => _runApi.loginInput(l.id, paste.text.trim()));
    paste.clear();
  }

  @override
  Widget build(BuildContext context) {
    final l = login;
    final v = l == null ? null : wizardView(l);
    if (_local && !_relogin) {
      return AlertDialog(
        title: const Text('Add local model'),
        content: SizedBox(width: 460, child: SingleChildScrollView(child: LocalModelPanel(onDone: () => Navigator.pop(context)))),
        actions: [TextButton(onPressed: () => Navigator.pop(context), child: const Text('Close'))],
      );
    }
    final title = _relogin ? 'Log in${widget.accountLabel != null ? ' · ${widget.accountLabel}' : ''}' : 'Add account';
    final starting = (_relogin || _meterAccount != null) && l == null && startError == null;
    return AlertDialog(
      title: Text(title),
      content: SizedBox(
        width: 460,
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            ?_nodePicker(l),
            if (_meterAccount != null)
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: Text('Token saved. Step 2: usage meter, browser sign-in on ${_nodeName(_peerId)}',
                    key: const ValueKey('meter-step'), style: const TextStyle(color: C.dim, fontSize: 12)),
              ),
            if (starting) const WizardSpin('Starting...')
            else if (l == null && !((_relogin || _meterAccount != null) && startError != null))
              _providerStep()
            else if (v != null)
              _runStep(l!, v)
            else
              WizardErrorBox(startError ?? 'Could not start login'),
            if (l == null && startError != null && !_relogin && _meterAccount == null) Padding(padding: const EdgeInsets.only(top: 8), child: Text(startError!, style: const TextStyle(color: C.bad))),
            if (l != null && l.ws.isNotEmpty) ...[
              const SizedBox(height: 8),
              InkWell(
                onTap: () => setState(() => showDetails = !showDetails),
                child: Padding(padding: const EdgeInsets.symmetric(vertical: 4), child: Row(children: [Icon(showDetails ? Icons.expand_less : Icons.expand_more, size: 16, color: C.dim), const SizedBox(width: 4), const Text('Show details', style: TextStyle(color: C.dim, fontSize: 12))])),
              ),
              if (showDetails) PtyView(l.ws, height: 200, api: _runApi),
            ],
          ]),
        ),
      ),
      actions: _actions(l, v),
    );
  }

  List<Widget> _actions(Login? l, WizardView? v) {
    if (v?.step == WizardStep.done) return [FilledButton(onPressed: () => Navigator.pop(context), child: const Text('Done'))];
    if (v?.step == WizardStep.failed || v?.step == WizardStep.cancelled || (l == null && startError != null && (_relogin || _meterAccount != null))) {
      return [
        TextButton(
            onPressed: () => Navigator.pop(context),
            // the account works on its token without a meter; skipping keeps it
            child: Text(_meterAccount != null ? 'Skip the meter' : 'Cancel')),
        FilledButton(onPressed: busy ? null : _retry, child: const Text('Retry')),
      ];
    }
    final cancel = TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel'));
    if (l == null && !_relogin && _meterAccount == null) {
      final p = provider;
      return [cancel, if (p != null && p.installed) FilledButton(onPressed: busy ? null : _start, child: const Text('Continue'))];
    }
    return [cancel];
  }

  // ------------------------------------------------------------ node
  /// "Log in on: `node`", only when there is a paired peer to choose.
  Widget? _nodePicker(Login? l) {
    final nodes = loginNodes(ref.watch(nodesProvider).asData?.value ?? const []);
    if (nodes.length < 2) return null;
    final selfId = nodes.first.isSelf ? nodes.first.id : '';
    final selected = _peerId ?? selfId;
    String? status;
    if (_relogin) {
      final list = _peerId == null ? ref.watch(accountsProvider).asData?.value : ref.watch(nodeAccountsProvider(_peerId!)).asData?.value;
      status = accountStatusOn(list, widget.accountId!, selected);
    }
    final running = l != null && !l.terminal;
    return LoginNodePicker(
      nodes: nodes,
      selectedId: selected,
      enabled: !busy && _meterAccount == null && (_relogin || !running),
      resolving: _resolving,
      note: _nodeNote,
      status: status,
      onPick: (n) => _pickNode(n.id),
    );
  }

  AsyncValue<List<ProviderInfo>> _watchCatalog() => _peerId == null ? ref.watch(providersCatalogProvider) : ref.watch(peerProvidersCatalogProvider(_peerId!));

  void _refreshCatalog() => _peerId == null ? ref.invalidate(providersCatalogProvider) : ref.invalidate(peerProvidersCatalogProvider(_peerId!));

  // ------------------------------------------------------------ step 1
  Widget _providerStep() {
    final cat = _watchCatalog();
    return cat.when(
      loading: () => const Padding(padding: EdgeInsets.all(24), child: Center(child: CircularProgressIndicator(strokeWidth: 2))),
      error: (e, _) => WizardErrorBox('$e'),
      data: (all) {
        final list = visibleProviders(all, showDev: showDev);
        final sel = provider == null ? null : list.where((p) => p.id == provider!.id).firstOrNull ?? (all.where((p) => p.id == provider!.id).firstOrNull);
        if (sel != null) provider = sel; // refresh after "Check again"
        return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          const Text('Choose a provider', style: TextStyle(color: C.dim, fontSize: 12)),
          const SizedBox(height: 8),
          _localCard(),
          for (final p in list) _providerCard(p),
          if (all.any((p) => p.dev))
            Row(children: [
              Switch(value: showDev, onChanged: (v) => setState(() => showDev = v)),
              const Text('Show developer providers', style: TextStyle(color: C.dim, fontSize: 12)),
            ]),
          if (provider != null) ...[
            const SizedBox(height: 8),
            Labeled('Label (optional)', TextField(controller: label, onChanged: (_) => labelEdited = true)),
            if (!provider!.installed) _installBox(provider!) else _methods(provider!),
          ],
        ]);
      },
    );
  }

  Widget _localCard() => Card(
        child: ListTile(
          key: const ValueKey('local-model-option'),
          onTap: () => setState(() => _local = true),
          leading: const Icon(Icons.memory, color: C.dim),
          title: const Text('Local model (Ollama)'),
          subtitle: const Text('Free, runs on this computer. No login.'),
        ),
      );

  Widget _providerCard(ProviderInfo p) {
    final selected = provider?.id == p.id;
    return Card(
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10), side: BorderSide(color: selected ? C.accent : Colors.transparent, width: 1.5)),
      child: ListTile(
        onTap: () => setState(() => _select(p)),
        title: Text(p.name),
        subtitle: p.description.isEmpty ? null : Text(p.description),
        trailing: p.installed ? (selected ? const Icon(Icons.check_circle, color: C.accent) : null) : const Pill('not installed'),
      ),
    );
  }

  Widget _installBox(ProviderInfo p) => Container(
        margin: const EdgeInsets.only(top: 8),
        padding: const EdgeInsets.all(10),
        decoration: BoxDecoration(color: C.code, borderRadius: BorderRadius.circular(8)),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text('${p.name} CLI was not found on ${_nodeName(_peerId)}.', style: const TextStyle(fontWeight: FontWeight.w600)),
          const SizedBox(height: 4),
          if (p.installCommand.isNotEmpty) ...[
            const Text('Meowstro can install it with:', style: TextStyle(color: C.dim, fontSize: 12)),
            const SizedBox(height: 4),
            SelectableText(p.installCommand, key: const ValueKey('install-command'), style: mono.copyWith(fontSize: 12)),
            const SizedBox(height: 8),
            _installControls(p),
          ] else ...[
            SelectableText(p.installHint, style: mono.copyWith(fontSize: 12)),
            const SizedBox(height: 8),
            OutlinedButton(onPressed: () => _refreshCatalog(), child: const Text('Check again')),
          ],
        ]),
      );

  ProviderInfo? _catalogEntry(String id) =>
      (_peerId == null ? ref.read(providersCatalogProvider) : ref.read(peerProvidersCatalogProvider(_peerId!))).asData?.value.where((p) => p.id == id).firstOrNull;

  Widget _installControls(ProviderInfo p) => Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        if (installing)
          Row(children: [
            const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)),
            const SizedBox(width: 8),
            const Expanded(child: Text('Installing… this can take a few minutes.')),
            TextButton(key: const ValueKey('install-cancel'), onPressed: _cancelInstall, child: const Text('Cancel')),
          ])
        else
          Row(children: [
            FilledButton.icon(key: const ValueKey('install-button'), onPressed: () => _install(p), icon: const Icon(Icons.download, size: 16), label: Text(installError == null ? 'Install' : 'Try again')),
            const SizedBox(width: 8),
            OutlinedButton(onPressed: () => _refreshCatalog(), child: const Text('Check again')),
          ]),
        if (installError != null) ...[
          const SizedBox(height: 8),
          WizardErrorBox(installError!),
        ],
      ]);

  /// Runs the install; the request stays open until brew finishes. Cancelling closes it, which stops the install.
  Future<void> _install(ProviderInfo p) async {
    final token = _installToken = Object();
    final cancel = _installCancel = ApiCancel();
    setState(() {
      installing = true;
      installError = null;
    });
    try {
      final r = await _api.installProvider(p.id, cancel: cancel);
      if (!mounted || _installToken != token) return;
      if (r.ok) _refreshCatalog();
      if (r.ok && r.provider.installed) {
        setState(() {
          installing = false;
          if (provider?.id == p.id) provider = r.provider;
        });
        await _retry();
        return;
      }
      setState(() {
        installing = false;
        final out = r.output.trim();
        installError = [if (r.error.isNotEmpty) r.error else 'The CLI is still not found after the install.', if (out.isNotEmpty) out].join('\n');
      });
    } catch (e) {
      if (mounted && _installToken == token) {
        setState(() {
          installing = false;
          installError = '$e';
        });
      }
    }
  }

  void _cancelInstall() {
    _installToken = null;
    _installCancel?.cancel(); // closes the request; the node stops brew when it ends
    setState(() => installing = false);
  }

  Widget _methods(ProviderInfo p) {
    final def = p.defaultMethod;
    if (def == null) return const SizedBox();
    final others = p.otherMethods;
    final cur = methodId ?? def.id;
    Widget tile(LoginMethod m) => RadioListTile<String>(dense: true, value: m.id, title: Text(m.name), subtitle: m.description.isEmpty ? null : Text(m.description));
    return RadioGroup<String>(groupValue: cur, onChanged: (v) => setState(() => methodId = v), child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      if (others.isEmpty && def.description.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 8), child: Text(def.description, style: const TextStyle(color: C.dim, fontSize: 12))),
      if (others.isNotEmpty) ...[
        const SizedBox(height: 8),
        tile(def),
        InkWell(
          onTap: () => setState(() => showOthers = !showOthers),
          child: Padding(padding: const EdgeInsets.symmetric(vertical: 4), child: Row(children: [Icon(showOthers ? Icons.expand_less : Icons.expand_more, size: 16, color: C.dim), const SizedBox(width: 4), const Text('Other ways to sign in', style: TextStyle(color: C.dim, fontSize: 12))])),
        ),
        if (showOthers) for (final m in others) tile(m),
      ],
      if (offersMeter(p.id, cur)) _meterChoice(),
    ]));
  }

  /// "Meter node: `node`" (login once, slice 3): the node the login runs on also gets a browser sign-in for the meter.
  Widget _meterChoice() {
    final name = _nodeName(_peerId);
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        CheckboxListTile(
          key: const ValueKey('meter-node'),
          dense: true,
          contentPadding: EdgeInsets.zero,
          controlAffinity: ListTileControlAffinity.leading,
          value: meter,
          onChanged: (v) => setState(() => meter = v ?? false),
          title: Text('Meter node: $name'),
          subtitle: Text(meter ? meterNote(name) : 'No usage meter: the meter falls back to per-turn cost.'),
        ),
      ]),
    );
  }

  // ------------------------------------------------------------ step 2
  Widget _runStep(Login l, WizardView v) {
    switch (v.step) {
      case WizardStep.starting:
      case WizardStep.verifying:
        return WizardSpin(v.text);
      case WizardStep.openUrl:
        return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          const Text('Finish signing in in your browser.'),
          const SizedBox(height: 8),
          OutlinedButton.icon(onPressed: () => _openUrl(v.url), icon: const Icon(Icons.open_in_new, size: 16), label: const Text('Open browser again')),
          if (v.canPaste) ...[
            const SizedBox(height: 12),
            Text(v.prompt),
            const SizedBox(height: 6),
            Row(children: [
              Expanded(child: TextField(controller: paste, onSubmitted: (_) => _submitPaste())),
              const SizedBox(width: 8),
              FilledButton(onPressed: _submitPaste, child: const Text('Submit')),
            ]),
          ],
        ]);
      case WizardStep.pasteCode:
        return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(v.prompt),
          const SizedBox(height: 6),
          Row(children: [
            Expanded(child: TextField(controller: paste, onSubmitted: (_) => _submitPaste())),
            const SizedBox(width: 8),
            FilledButton(onPressed: _submitPaste, child: const Text('Submit')),
          ]),
        ]);
      case WizardStep.deviceCode:
        return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          const Text('Enter this code on the page that opens'),
          const SizedBox(height: 10),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.symmetric(vertical: 16),
            decoration: BoxDecoration(color: C.code, borderRadius: BorderRadius.circular(8)),
            child: SelectableText(v.code, textAlign: TextAlign.center, style: mono.copyWith(fontSize: 30, fontWeight: FontWeight.bold, letterSpacing: 3)),
          ),
          const SizedBox(height: 10),
          Row(children: [
            OutlinedButton.icon(
                onPressed: () async {
                  await Clipboard.setData(ClipboardData(text: v.code));
                  if (mounted) toast(context, 'Code copied');
                },
                icon: const Icon(Icons.copy, size: 16),
                label: const Text('Copy')),
            const SizedBox(width: 8),
            FilledButton.icon(onPressed: () => _openUrl(v.url), icon: const Icon(Icons.open_in_new, size: 16), label: Text('Open ${hostOf(v.url)}')),
          ]),
        ]);
      case WizardStep.install:
        return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          const Text('The provider CLI needs to be installed first.', style: TextStyle(fontWeight: FontWeight.w600)),
          const SizedBox(height: 6),
          SelectableText(v.text, style: mono.copyWith(fontSize: 12)),
          if (_catalogEntry(l.provider) case final p? when p.installCommand.isNotEmpty) ...[
            const SizedBox(height: 8),
            SelectableText(p.installCommand, key: const ValueKey('install-command'), style: mono.copyWith(fontSize: 12)),
            const SizedBox(height: 8),
            _installControls(p),
          ],
        ]);
      case WizardStep.done:
        return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          const Row(children: [Icon(Icons.check_circle, color: C.ok), SizedBox(width: 8), Text('Signed in', style: TextStyle(fontWeight: FontWeight.w600))]),
          const SizedBox(height: 6),
          Text(_accountName(l)),
        ]);
      case WizardStep.failed:
      case WizardStep.cancelled:
        return WizardErrorBox(v.text);
    }
  }

  String _accountName(Login l) {
    final a = ref.read(accountsProvider).value?.where((a) => a.id == l.accountId).firstOrNull;
    if (a != null) return a.label;
    return l.label.isNotEmpty ? l.label : (widget.accountLabel ?? 'Account added');
  }
}
