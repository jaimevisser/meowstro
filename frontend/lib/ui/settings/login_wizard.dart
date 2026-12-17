import 'dart:async';
import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/login_wizard.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/settings/local_model.dart';

final providersCatalogProvider = FutureProvider.autoDispose<List<ProviderInfo>>((ref) => ref.watch(apiProvider).providers());

/// Login wizard dialog. Pass [accountId] (+ [provider]) to re-login an existing account, skipping the provider step.
class LoginWizardDialog extends ConsumerStatefulWidget {
  final String? accountId, provider, accountLabel;
  const LoginWizardDialog({super.key, this.accountId, this.provider, this.accountLabel});
  @override
  ConsumerState<LoginWizardDialog> createState() => _LoginWizardState();
}

class _LoginWizardState extends ConsumerState<LoginWizardDialog> {
  ProviderInfo? provider;
  String? methodId;
  bool showDev = false, showOthers = false, showDetails = false, busy = false;
  final label = TextEditingController();
  bool labelEdited = false;
  final paste = TextEditingController();
  String? startError;

  Login? login;
  bool _local = false; // the 'Local model (Ollama)' option was chosen: no login, see LocalModelPanel
  Timer? _poll;
  StreamSubscription<ApiEvent>? _sub;
  final _opened = <String>{};
  late final ApiClient _api = ref.read(apiProvider);

  bool get _relogin => widget.accountId != null;

  @override
  void initState() {
    super.initState();
    if (_relogin) WidgetsBinding.instance.addPostFrameCallback((_) => _start());
  }

  @override
  void dispose() {
    _poll?.cancel();
    _sub?.cancel();
    final l = login;
    if (l != null && !l.terminal) _api.cancelLogin(l.id).catchError((Object _) {});
    label.dispose();
    paste.dispose();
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
      final body = <String, dynamic>{
        'provider': widget.provider ?? provider?.id,
        if (!_relogin && label.text.trim().isNotEmpty) 'label': label.text.trim(),
        if (methodId != null) 'method': methodId,
        if (_relogin) 'account_id': widget.accountId,
      };
      final l = await _api.startLogin(body);
      if (!mounted) {
        if (!l.terminal) _api.cancelLogin(l.id).catchError((Object _) {});
        return;
      }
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
    _sub = ref.read(eventBusProvider).stream.where((e) => e.type == 'login.updated' && e.payload['id']?.toString() == l.id).listen((e) => _apply(Login.fromJson(e.payload)));
    _poll?.cancel();
    _poll = Timer.periodic(const Duration(seconds: 2), (_) async {
      try {
        final cur = await _api.login(l.id);
        if (mounted) _apply(cur);
      } catch (_) {}
    });
  }

  void _apply(Login l) {
    if (!mounted) return;
    setState(() => login = l);
    if (l.terminal) {
      _poll?.cancel();
      if (l.state == 'done') {
        ref.invalidate(accountsProvider);
        ref.invalidate(usageProvider);
      }
    }
    final key = autoOpenKey(l);
    if (key != null && _opened.add(key)) _openUrl(wizardView(l).url);
  }

  Future<void> _openUrl(String url) async {
    try {
      await launchUrl(Uri.parse(url), mode: LaunchMode.externalApplication);
    } catch (_) {}
  }

  Future<void> _retry() async {
    final old = login;
    _poll?.cancel();
    _sub?.cancel();
    if (old != null && !old.terminal) _api.cancelLogin(old.id).catchError((Object _) {});
    setState(() => login = null);
    await _start();
  }

  Future<void> _submitPaste() async {
    final l = login;
    if (l == null || paste.text.trim().isEmpty) return;
    await guarded(context, () => _api.loginInput(l.id, paste.text.trim()));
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
    final starting = _relogin && l == null && startError == null;
    return AlertDialog(
      title: Text(title),
      content: SizedBox(
        width: 460,
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            if (starting) const _Spin('Starting...')
            else if (l == null && !(_relogin && startError != null))
              _providerStep()
            else if (v != null)
              _runStep(l!, v)
            else
              _ErrorBox(startError ?? 'Could not start login'),
            if (l == null && startError != null && !_relogin) Padding(padding: const EdgeInsets.only(top: 8), child: Text(startError!, style: const TextStyle(color: C.bad))),
            if (l != null && l.ws.isNotEmpty) ...[
              const SizedBox(height: 8),
              InkWell(
                onTap: () => setState(() => showDetails = !showDetails),
                child: Padding(padding: const EdgeInsets.symmetric(vertical: 4), child: Row(children: [Icon(showDetails ? Icons.expand_less : Icons.expand_more, size: 16, color: C.dim), const SizedBox(width: 4), const Text('Show details', style: TextStyle(color: C.dim, fontSize: 12))])),
              ),
              if (showDetails) PtyView(l.ws, height: 200),
            ],
          ]),
        ),
      ),
      actions: _actions(l, v),
    );
  }

  List<Widget> _actions(Login? l, WizardView? v) {
    if (v?.step == WizardStep.done) return [FilledButton(onPressed: () => Navigator.pop(context), child: const Text('Done'))];
    if (v?.step == WizardStep.failed || v?.step == WizardStep.cancelled || (l == null && startError != null && _relogin)) {
      return [TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')), FilledButton(onPressed: busy ? null : _retry, child: const Text('Retry'))];
    }
    final cancel = TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel'));
    if (l == null && !_relogin) {
      final p = provider;
      return [cancel, if (p != null && p.installed) FilledButton(onPressed: busy ? null : _start, child: const Text('Continue'))];
    }
    return [cancel];
  }

  // ------------------------------------------------------------ step 1
  Widget _providerStep() {
    final cat = ref.watch(providersCatalogProvider);
    return cat.when(
      loading: () => const Padding(padding: EdgeInsets.all(24), child: Center(child: CircularProgressIndicator(strokeWidth: 2))),
      error: (e, _) => _ErrorBox('$e'),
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
          Text('${p.name} CLI was not found on this node.', style: const TextStyle(fontWeight: FontWeight.w600)),
          const SizedBox(height: 4),
          SelectableText(p.installHint, style: mono.copyWith(fontSize: 12)),
          const SizedBox(height: 8),
          OutlinedButton(onPressed: () => ref.invalidate(providersCatalogProvider), child: const Text('Check again')),
        ]),
      );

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
    ]));
  }

  // ------------------------------------------------------------ step 2
  Widget _runStep(Login l, WizardView v) {
    switch (v.step) {
      case WizardStep.starting:
      case WizardStep.verifying:
        return _Spin(v.text);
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
        ]);
      case WizardStep.done:
        return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          const Row(children: [Icon(Icons.check_circle, color: C.ok), SizedBox(width: 8), Text('Signed in', style: TextStyle(fontWeight: FontWeight.w600))]),
          const SizedBox(height: 6),
          Text(_accountName(l)),
        ]);
      case WizardStep.failed:
      case WizardStep.cancelled:
        return _ErrorBox(v.text);
    }
  }

  String _accountName(Login l) {
    final a = ref.read(accountsProvider).value?.where((a) => a.id == l.accountId).firstOrNull;
    if (a != null) return a.label;
    return l.label.isNotEmpty ? l.label : (widget.accountLabel ?? 'Account added');
  }
}

class _Spin extends StatelessWidget {
  final String text;
  const _Spin(this.text);
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.symmetric(vertical: 16),
        child: Row(children: [const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2)), const SizedBox(width: 12), Expanded(child: Text(text))]),
      );
}

class _ErrorBox extends StatelessWidget {
  final String text;
  const _ErrorBox(this.text);
  @override
  Widget build(BuildContext context) => Row(crossAxisAlignment: CrossAxisAlignment.start, children: [const Icon(Icons.error_outline, color: C.bad, size: 18), const SizedBox(width: 8), Expanded(child: SelectableText(text, style: const TextStyle(color: C.bad)))]);
}

/// Raw-text view over WS /ws/pty/{id} (ANSI stripped). Used for the wizard's "Show details".
class PtyView extends ConsumerStatefulWidget {
  final String wsPath;
  final double height;
  const PtyView(this.wsPath, {super.key, this.height = 200});
  @override
  ConsumerState<PtyView> createState() => _PtyViewState();
}

class _PtyViewState extends ConsumerState<PtyView> {
  WebSocketChannel? ch;
  final buf = StringBuffer();
  final scroll = ScrollController();
  StreamSubscription<dynamic>? sub;

  @override
  void initState() {
    super.initState();
    ch = WebSocketChannel.connect(ref.read(apiProvider).wsUri(widget.wsPath));
    sub = ch!.stream.listen((m) {
      final t = m is String ? m : utf8.decode(m as List<int>, allowMalformed: true);
      if (!mounted) return;
      setState(() => buf.write(t.replaceAll(RegExp(r'\x1B\[[0-9;?]*[A-Za-z]'), '')));
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (scroll.hasClients) scroll.jumpTo(scroll.position.maxScrollExtent);
      });
    }, onError: (Object e) {
      if (mounted) setState(() => buf.write('\n[connection error: $e]'));
    }, onDone: () {
      if (mounted) setState(() => buf.write('\n[closed]'));
    });
  }

  @override
  void dispose() {
    sub?.cancel();
    ch?.sink.close();
    scroll.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Container(
        width: double.infinity,
        height: widget.height,
        color: C.code,
        padding: const EdgeInsets.all(8),
        child: SingleChildScrollView(controller: scroll, child: SelectableText(buf.toString(), style: mono.copyWith(fontSize: 11.5))),
      );
}
