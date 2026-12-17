import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// `GET /local-model`, refreshed on WS `local_model.state` (see [LocalModelStateRow]).
final localModelStatusProvider = FutureProvider.autoDispose<LocalModelStatus>((ref) => ref.watch(apiProvider).localModel());

/// "2.5 GB", "4 GB".
String gbLabel(double gb) => gb == gb.roundToDouble() ? '${gb.round()} GB' : '${gb.toStringAsFixed(1)} GB';

class _Choice {
  final String name;
  final bool installed;
  final double? gb; // download size of a suggestion, when known
  final String note;
  const _Choice(this.name, this.installed, {this.gb, this.note = ''});
}

/// Add a local model (Ollama) as an account: detect the binary, pick or download a model, add the account. No login.
class LocalModelPanel extends ConsumerStatefulWidget {
  final VoidCallback onDone;
  const LocalModelPanel({super.key, required this.onDone});
  @override
  ConsumerState<LocalModelPanel> createState() => _LocalModelPanelState();
}

class _LocalModelPanelState extends ConsumerState<LocalModelPanel> {
  LocalSetup? setup;
  Object? setupError;
  bool loading = true;
  String? selected;
  final text = TextEditingController();
  String pulling = ''; // the model being downloaded, '' when none
  int completed = 0, total = 0;
  String? error;
  bool busy = false;
  StreamSubscription<ApiEvent>? _sub;

  @override
  void initState() {
    super.initState();
    load();
    _sub = ref.read(eventStreamProvider).listen(_onEvent);
  }

  @override
  void dispose() {
    _sub?.cancel();
    text.dispose();
    super.dispose();
  }

  Future<void> load() async {
    setState(() => loading = true);
    try {
      final s = await ref.read(apiProvider).localModelSetup();
      if (mounted) {
        setState(() {
          setup = s;
          setupError = null;
          loading = false;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          setup = null;
          setupError = e;
          loading = false;
        });
      }
    }
  }

  /// Installed models first, then the suggestions that are not installed.
  List<_Choice> choices(LocalSetup s) {
    final out = <_Choice>[
      for (final m in s.models.where((m) => m.installed)) _Choice(m.name, true),
    ];
    for (final g in s.suggested) {
      if (!out.any((c) => c.name == g.name)) out.add(_Choice(g.name, g.installed, gb: g.sizeGb, note: g.note));
    }
    return out;
  }

  /// The model to add: the typed name wins over the picked one.
  String get model => text.text.trim().isNotEmpty ? text.text.trim() : (selected ?? '');

  bool installed(LocalSetup s, String name) => choices(s).any((c) => c.name == name && c.installed);

  double? sizeOf(LocalSetup s, String name) => choices(s).where((c) => c.name == name).firstOrNull?.gb;

  void _onEvent(ApiEvent e) {
    if (e.type != 'local_model.pull' || pulling.isEmpty) return;
    final p = LocalPullEvent.fromJson(e.payload);
    if (p.model != pulling) return;
    if (p.state == 'done') {
      final name = p.model;
      setState(() => pulling = '');
      _add(name);
    } else if (p.state == 'error') {
      setState(() {
        pulling = '';
        error = p.error.isEmpty ? 'Download failed' : p.error;
      });
    } else {
      setState(() {
        completed = p.completed;
        total = p.total;
      });
    }
  }

  Future<void> _pull(String name) async {
    setState(() {
      busy = true;
      error = null;
      pulling = name; // set first, so the progress events that follow are not missed
      completed = 0;
      total = 0;
    });
    try {
      await ref.read(apiProvider).localModelPull(name);
      if (mounted) setState(() => busy = false);
    } catch (e) {
      if (mounted) {
        setState(() {
          pulling = '';
          busy = false;
          error = '$e';
        });
      }
    }
  }

  Future<void> _cancel() async {
    try {
      await ref.read(apiProvider).localModelPullCancel();
    } catch (e) {
      if (mounted) setState(() => error = '$e');
      return;
    }
    if (mounted) {
      setState(() {
        pulling = '';
        error = null;
      });
      toast(context, 'Download cancelled');
    }
  }

  Future<void> _add(String name) async {
    setState(() {
      busy = true;
      error = null;
    });
    try {
      await ref.read(apiProvider).createAccount(provider: 'ollama', protocol: 'local-llm', label: 'Local: $name', settings: {'model': name});
    } catch (e) {
      if (mounted) {
        setState(() {
          busy = false;
          error = '$e';
        });
      }
      return;
    }
    ref.invalidate(accountsProvider);
    ref.invalidate(localModelStatusProvider);
    if (mounted) widget.onDone();
  }

  @override
  Widget build(BuildContext context) {
    if (loading && setup == null) return const Padding(padding: EdgeInsets.all(24), child: Center(child: CircularProgressIndicator(strokeWidth: 2)));
    final s = setup;
    if (s == null) {
      return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('$setupError', style: const TextStyle(color: C.bad)),
        const SizedBox(height: 8),
        OutlinedButton(onPressed: load, child: const Text('Check again')),
      ]);
    }
    if (!s.found) return _notInstalled(s);
    return _picker(s);
  }

  Widget _notInstalled(LocalSetup s) => Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        const Text('Ollama is not installed. Install it with:', key: ValueKey('ollama-missing')),
        const SizedBox(height: 8),
        Row(children: [
          Expanded(
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
              decoration: BoxDecoration(color: C.code, borderRadius: BorderRadius.circular(6), border: Border.all(color: C.line)),
              child: SelectableText(s.installHint, key: const ValueKey('install-hint'), style: mono.copyWith(fontSize: 13)),
            ),
          ),
          IconButton(
            tooltip: 'Copy',
            icon: const Icon(Icons.copy, size: 16),
            onPressed: () async {
              await Clipboard.setData(ClipboardData(text: s.installHint));
              if (mounted) toast(context, 'Copied');
            },
          ),
        ]),
        const SizedBox(height: 12),
        OutlinedButton(key: const ValueKey('check-again'), onPressed: load, child: const Text('Check again')),
      ]);

  Widget _picker(LocalSetup s) {
    final list = choices(s);
    final m = model;
    final isInst = m.isNotEmpty && installed(s, m);
    final gb = m.isEmpty ? null : sizeOf(s, m);
    final label = isInst || m.isEmpty ? 'Add' : (gb != null ? 'Download (about ${gbLabel(gb)})' : 'Download');
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      const Text('Pick a model. Installed models are added at once; others are downloaded first.', style: TextStyle(color: C.dim, fontSize: 12)),
      const SizedBox(height: 8),
      for (final c in list)
        ListTile(
          key: ValueKey('model-${c.name}'),
          dense: true,
          contentPadding: EdgeInsets.zero,
          enabled: !busy && pulling.isEmpty,
          leading: Icon(selected == c.name && text.text.trim().isEmpty ? Icons.radio_button_checked : Icons.radio_button_unchecked, size: 18, color: C.accent),
          title: Text(c.name),
          subtitle: Text(
            [if (c.installed) 'installed' else 'not installed', if (c.gb != null) 'about ${gbLabel(c.gb!)}', if (c.note.isNotEmpty) c.note].join(' · '),
            style: const TextStyle(color: C.dim, fontSize: 12),
          ),
          onTap: () => setState(() {
            selected = c.name;
            text.clear();
          }),
        ),
      const SizedBox(height: 6),
      TextField(
        key: const ValueKey('model-text'),
        controller: text,
        enabled: !busy && pulling.isEmpty,
        decoration: const InputDecoration(hintText: 'or type a model name, e.g. qwen3:4b', isDense: true),
        onChanged: (_) => setState(() {}),
      ),
      if (error != null) Padding(padding: const EdgeInsets.only(top: 8), child: Text(error!, key: const ValueKey('local-error'), style: const TextStyle(color: C.bad))),
      if (pulling.isNotEmpty) ...[
        const SizedBox(height: 12),
        Text('Downloading $pulling', style: const TextStyle(fontWeight: FontWeight.w600)),
        const SizedBox(height: 6),
        LinearProgressIndicator(key: const ValueKey('pull-progress'), value: total > 0 ? (completed / total).clamp(0.0, 1.0) : null),
        const SizedBox(height: 4),
        Row(children: [
          Expanded(child: Text(total > 0 ? '${_gbOf(completed)} of ${_gbOf(total)}' : 'starting…', style: const TextStyle(color: C.dim, fontSize: 12))),
          OutlinedButton(key: const ValueKey('pull-cancel'), onPressed: _cancel, child: const Text('Cancel download')),
        ]),
      ],
      const SizedBox(height: 12),
      Align(
        alignment: Alignment.centerRight,
        child: FilledButton(
          key: const ValueKey('local-action'),
          onPressed: m.isEmpty || busy || pulling.isNotEmpty ? null : () => isInst ? _add(m) : _pull(m),
          child: Text(busy && pulling.isEmpty ? 'Adding…' : label),
        ),
      ),
    ]);
  }

  static String _gbOf(int bytes) => gbLabel(bytes / 1e9);
}

/// The state chip, Start/Stop and the memory note of a local-model account, shown in Settings > Accounts.
class LocalModelStateRow extends ConsumerStatefulWidget {
  final Account account;
  const LocalModelStateRow(this.account, {super.key});
  @override
  ConsumerState<LocalModelStateRow> createState() => _LocalModelStateRowState();
}

class _LocalModelStateRowState extends ConsumerState<LocalModelStateRow> {
  StreamSubscription<ApiEvent>? _sub;

  @override
  void initState() {
    super.initState();
    _sub = ref.read(eventStreamProvider).listen((e) {
      if (e.type == 'local_model.state') ref.invalidate(localModelStatusProvider);
    });
  }

  @override
  void dispose() {
    _sub?.cancel();
    super.dispose();
  }

  Future<void> _run(Future<void> Function() f) async {
    await guarded(context, f);
    ref.invalidate(localModelStatusProvider);
  }

  @override
  Widget build(BuildContext context) {
    final st = ref.watch(localModelStatusProvider);
    final api = ref.read(apiProvider);
    return st.when(
      loading: () => const Padding(padding: EdgeInsets.all(8), child: LinearProgressIndicator(minHeight: 1)),
      error: (e, _) => Padding(padding: const EdgeInsets.all(8), child: Text('$e', style: const TextStyle(color: C.bad, fontSize: 12))),
      data: (s) {
        if (s.accountId.isNotEmpty && s.accountId != widget.account.id) return const SizedBox.shrink();
        final running = s.state == 'ready' || s.state == 'starting';
        final color = switch (s.state) {
          'ready' => C.ok,
          'error' => C.bad,
          'starting' || 'stopping' => C.warn,
          _ => C.dim,
        };
        return Padding(
          key: const ValueKey('local-model-row'),
          padding: const EdgeInsets.fromLTRB(16, 0, 16, 12),
          child: Row(children: [
            Pill(s.state, key: const ValueKey('local-state'), dot: color),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                'Local model: ${s.model.isEmpty ? 'no model' : s.model}. Capped at about 4 GB of memory${s.idleStopInSecs > 0 ? ', stops after ${(s.idleStopInSecs / 60).ceil()} min idle' : ''}.',
                style: const TextStyle(color: C.dim, fontSize: 12),
              ),
            ),
            if (!running)
              OutlinedButton(key: const ValueKey('local-start'), onPressed: () => _run(api.localModelStart), child: const Text('Start'))
            else
              OutlinedButton(key: const ValueKey('local-stop'), onPressed: () => _run(api.localModelStop), child: const Text('Stop')),
          ]),
        );
      },
    );
  }
}
