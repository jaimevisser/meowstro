import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/common/tool_use.dart';
import 'package:meowstro/ui/theme.dart';

/// Tool use, shown in Settings → Toybox: the tools by calls over a window, for all cats or only the Purrvisors or the kittens
/// (to fine-tune their default toys), and the tools never called in it.
class ToolUseSection extends ConsumerStatefulWidget {
  const ToolUseSection({super.key});
  @override
  ConsumerState<ToolUseSection> createState() => _ToolUseSectionState();
}

class _ToolUseSectionState extends ConsumerState<ToolUseSection> {
  int days = 30;
  String kind = ''; // '' = all cats, else 'purrvisor' or 'kitten'

  @override
  Widget build(BuildContext context) {
    final stats = ref.watch(toolStatsProvider((days: days, agent: '', kind: kind, sort: '')));
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      Wrap(crossAxisAlignment: WrapCrossAlignment.center, spacing: 16, runSpacing: 10, children: [
        SegmentedButton<String>(
          segments: const [
            ButtonSegment(value: '', label: Text('All')),
            ButtonSegment(value: 'purrvisor', label: Text('Purrvisors')),
            ButtonSegment(value: 'kitten', label: Text('Kittens')),
          ],
          selected: {kind},
          onSelectionChanged: (s) => setState(() => kind = s.first),
        ),
        ToolWindowPicker(days: days, onChanged: (d) => setState(() => days = d)),
      ]),
      const SizedBox(height: 16),
      stats.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (s) {
          final window = s.days > 0 ? s.days : days;
          return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            if (s.tools.isEmpty)
              Text('No toy calls in the last $window days.', style: const TextStyle(color: C.dim))
            else ...[
              ToolTotalsLine(s.totals),
              const SizedBox(height: 8),
              ToolTable(s.tools),
            ],
            if (s.neverCalled.isNotEmpty) ...[
              const SizedBox(height: 22),
              Text('Never called in $window days', style: const TextStyle(color: C.dim, fontSize: 12)),
              const SizedBox(height: 6),
              Wrap(spacing: 6, runSpacing: 6, children: [
                for (final n in s.neverCalled)
                  ToolChip(
                    n,
                    key: ValueKey('never-$n'),
                    trailing: _canDisable(n)
                        ? InkWell(
                            key: ValueKey('disable-$n'),
                            onTap: () => _disable(n),
                            child: Tooltip(message: 'Turn off by default for $_scope', child: const Icon(Icons.block, size: 13, color: C.dim)),
                          )
                        : null,
                  ),
              ]),
            ],
          ]);
        },
      ),
    ]);
  }

  /// Toybox kinds the selected filter covers ('agent' = kittens).
  List<String> get _kinds => switch (kind) { 'purrvisor' => ['purrvisor'], 'kitten' => ['agent'], _ => ['purrvisor', 'agent'] };
  String get _scope => switch (kind) { 'purrvisor' => 'Purrvisors', 'kitten' => 'kittens', _ => 'Purrvisors and kittens' };

  bool _canDisable(String name) {
    final cat = ref.watch(toysProvider).value;
    if (cat == null) return false;
    // Only while it is still on for at least one covered kind.
    return _kinds.any((k) => cat.forKind(k).any((t) => t.name == name && !t.locked) && !(cat.disabled[k] ?? <String>{}).contains(name));
  }

  /// Adds [name] to the default disabled toys of every kind the filter covers.
  Future<void> _disable(String name) async {
    final api = ref.read(apiProvider);
    final ok = await guarded(context, () async {
      final cat = await ref.read(toysProvider.future);
      for (final k in _kinds) {
        if (!cat.forKind(k).any((t) => t.name == name && !t.locked)) continue;
        await api.setToyDefaults(k, ({...?cat.disabled[k], name}).toList()..sort());
      }
    }, ok: '$name is off by default for $_scope');
    if (ok) {
      ref.invalidate(toysProvider);
      ref.invalidate(toolStatsProvider);
    }
  }
}
