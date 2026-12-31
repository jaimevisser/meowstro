import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Layer kinds in the order the sections show them, with their headers.
const _sections = [
  ('node', 'Sent by Meowstro'),
  ('repo_file', 'Repo files (loaded by the provider)'),
  ('provider_memory', 'Provider memory'),
];

/// Providers whose memory files Meowstro cannot read (so the provider memory section explains why it is empty).
const _noProviderMemory = {'copilot', 'agy', 'grok'};

/// Everything that feeds the cat's context, in the order the provider receives it. Read-only; loads when opened, Refresh reloads.
class ContextTab extends ConsumerWidget {
  final Agent agent;
  const ContextTab(this.agent, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final ctx = ref.watch(agentContextProvider(agent.id));
    final accounts = ref.watch(accountsProvider).value ?? const <Account>[];
    final provider =
        accounts.where((a) => a.id == agent.accountId).firstOrNull?.provider ??
        '';
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 760),
            child: ctx.when(
              loading: () => const Padding(
                padding: EdgeInsets.all(24),
                child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
              ),
              error: (e, _) => Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'Could not load the context: ${apiErrorText(e)}',
                    style: const TextStyle(color: C.bad),
                  ),
                  const SizedBox(height: 8),
                  OutlinedButton(
                    key: const ValueKey('context-retry'),
                    onPressed: () =>
                        ref.invalidate(agentContextProvider(agent.id)),
                    child: const Text('Try again'),
                  ),
                ],
              ),
              data: (c) => _body(context, ref, c, provider),
            ),
          ),
        ),
      ],
    );
  }

  Widget _body(
    BuildContext context,
    WidgetRef ref,
    AgentContext c,
    String provider,
  ) {
    final known = {for (final s in _sections) s.$1};
    final sections = [
      for (final s in _sections)
        (
          title: s.$2,
          kind: s.$1,
          layers: c.layers.where((l) => l.kind == s.$1).toList(),
        ),
      if (c.layers.any((l) => !known.contains(l.kind)))
        (
          title: 'Other',
          kind: '',
          layers: c.layers.where((l) => !known.contains(l.kind)).toList(),
        ),
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Expanded(
              child: Text(
                c.layers.isEmpty
                    ? 'Nothing feeds this cat\'s context yet.'
                    : '~${_tokens(c.estTokens)} tokens · ${_size(c.totalBytes)} in total',
                key: const ValueKey('context-total'),
                style: const TextStyle(fontWeight: FontWeight.w600),
              ),
            ),
            IconButton(
              key: const ValueKey('context-refresh'),
              tooltip: 'Refresh',
              icon: const Icon(Icons.refresh, size: 18, color: C.dim),
              onPressed: () => ref.invalidate(agentContextProvider(agent.id)),
            ),
          ],
        ),
        for (final s in sections)
          if (s.layers.isNotEmpty || s.kind == 'provider_memory')
            _section(s.title, s.kind, s.layers, provider),
      ],
    );
  }

  Widget _section(
    String title,
    String kind,
    List<ContextLayer> layers,
    String provider,
  ) {
    final note = switch (kind) {
      'provider_memory'
          when layers.isEmpty && _noProviderMemory.contains(provider) =>
        'Not available for ${switch (provider) { 'agy' => 'Agy', 'grok' => 'Grok', _ => 'Copilot' }} accounts: Meowstro cannot read their memory files.',
      'provider_memory' when layers.isEmpty =>
        'No memory files for this cat yet.',
      'repo_file' when layers.isEmpty =>
        'No instruction files in the cat\'s folder.',
      _ => null,
    };
    return Padding(
      key: ValueKey('section-$kind'),
      padding: const EdgeInsets.only(top: 18, bottom: 6),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            title,
            style: const TextStyle(
              color: C.dim,
              fontSize: 12,
              fontWeight: FontWeight.w600,
            ),
          ),
          const SizedBox(height: 6),
          if (note != null)
            Text(note, style: const TextStyle(color: C.dim, height: 1.4)),
          for (final l in layers) _LayerTile(l, key: ValueKey('layer-${l.id}')),
        ],
      ),
    );
  }
}

/// One layer: title, source, delivery and size; expands into its text (selectable, monospace).
class _LayerTile extends StatefulWidget {
  final ContextLayer layer;
  const _LayerTile(this.layer, {super.key});
  @override
  State<_LayerTile> createState() => _LayerTileState();
}

class _LayerTileState extends State<_LayerTile> {
  bool _open = false;

  @override
  Widget build(BuildContext context) {
    final l = widget.layer;
    return Container(
      margin: const EdgeInsets.symmetric(vertical: 4),
      decoration: BoxDecoration(
        color: C.panel,
        border: Border.all(color: C.line),
        borderRadius: BorderRadius.circular(10),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          InkWell(
            borderRadius: BorderRadius.circular(10),
            onTap: () => setState(() => _open = !_open),
            child: Padding(
              padding: const EdgeInsets.all(12),
              child: Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          l.title,
                          style: const TextStyle(fontWeight: FontWeight.w600),
                        ),
                        if (l.source.isNotEmpty)
                          Text(
                            l.source,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: mono.copyWith(fontSize: 11, color: C.dim),
                          ),
                      ],
                    ),
                  ),
                  if (l.delivery.isNotEmpty)
                    Padding(
                      padding: const EdgeInsets.only(left: 8),
                      child: Pill(l.delivery, key: const ValueKey('delivery')),
                    ),
                  if (l.truncated)
                    const Padding(
                      padding: EdgeInsets.only(left: 8),
                      child: Pill(
                        'truncated',
                        dot: C.warn,
                        key: ValueKey('truncated'),
                      ),
                    ),
                  Padding(
                    padding: const EdgeInsets.only(left: 8),
                    child: Text(
                      _size(l.bytes),
                      style: const TextStyle(color: C.dim, fontSize: 12),
                    ),
                  ),
                  Icon(
                    _open ? Icons.expand_less : Icons.expand_more,
                    size: 18,
                    color: C.dim,
                  ),
                ],
              ),
            ),
          ),
          if (_open)
            Container(
              padding: const EdgeInsets.all(12),
              decoration: const BoxDecoration(
                color: C.code,
                border: Border(top: BorderSide(color: C.line)),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  if (l.truncated)
                    Padding(
                      padding: const EdgeInsets.only(bottom: 8),
                      child: Text(
                        'Only the first ${_size(_cap)} are shown; the file is ${_size(l.bytes)}.',
                        style: const TextStyle(color: C.warn, fontSize: 12),
                      ),
                    ),
                  SelectableText(
                    l.text.isEmpty ? '(empty)' : l.text,
                    style: mono.copyWith(
                      color: l.text.isEmpty ? C.dim : C.text,
                      height: 1.4,
                    ),
                  ),
                ],
              ),
            ),
        ],
      ),
    );
  }
}

/// The backend cuts repo and memory files at this many bytes.
const _cap = 64 * 1024;

String _size(int bytes) {
  if (bytes < 1024) return '$bytes B';
  final kb = bytes / 1024;
  return '${kb < 10 ? kb.toStringAsFixed(1) : kb.round()} KB';
}

String _tokens(int n) =>
    n >= 1000 ? '${(n / 1000).toStringAsFixed(n < 100000 ? 1 : 0)}k' : '$n';
