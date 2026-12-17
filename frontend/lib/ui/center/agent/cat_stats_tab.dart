import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/tool_use.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/center/agent/agent_toys.dart';

/// A cat's own tool use over a window: the same table as Settings, the toys it has enabled but did not call,
/// and a way to turn one of them off for this cat.
class CatStatsTab extends ConsumerStatefulWidget {
  final Agent agent;
  const CatStatsTab(this.agent, {super.key});
  @override
  ConsumerState<CatStatsTab> createState() => _CatStatsTabState();
}

class _CatStatsTabState extends ConsumerState<CatStatsTab> {
  int days = 30;

  @override
  Widget build(BuildContext context) {
    final a = widget.agent;
    final stats = ref.watch(toolStatsProvider((days: days, agent: a.id, kind: '', sort: '')));
    return ListView(padding: const EdgeInsets.all(20), children: [
      if (a.creditsTotal != null) ...[
        Text('${formatCredits(a.creditsTotal!)} AI credits in the last 90 days', key: const ValueKey('cat-credits'), style: const TextStyle(color: C.dim, fontSize: 12)),
        const SizedBox(height: 12),
      ],
      ToolWindowPicker(days: days, onChanged: (d) => setState(() => days = d)),
      const SizedBox(height: 16),
      stats.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (s) {
          final window = s.days > 0 ? s.days : days;
          return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            if (s.tools.isEmpty)
              Text('${a.name} made no toy calls in the last $window days.', style: const TextStyle(color: C.dim))
            else
              ToolTable(s.tools),
            const SizedBox(height: 22),
            Text('Enabled but unused in $window days', style: const TextStyle(color: C.dim, fontSize: 12)),
            const SizedBox(height: 6),
            if (s.enabledUnused.isEmpty)
              const Text('Every enabled toy was used.', style: TextStyle(color: C.dim))
            else
              Wrap(spacing: 6, runSpacing: 6, children: [
                for (final n in s.enabledUnused)
                  ToolChip(
                    n,
                    key: ValueKey('unused-$n'),
                    trailing: InkWell(
                      key: ValueKey('disable-$n'),
                      onTap: () => _disable(n),
                      child: Tooltip(message: 'Turn off for ${a.name}', child: const Icon(Icons.block, size: 13, color: C.dim)),
                    ),
                  ),
              ]),
          ]);
        },
      ),
    ]);
  }

  /// Turns [name] off for this cat, the same way the toys dialog does.
  Future<void> _disable(String name) async {
    final a = widget.agent;
    final api = ref.read(apiProvider);
    final ok = await guarded(context, () async {
      final cat = await ref.read(toysProvider.future);
      await api.patchAgent(a.id, {'settings': toySettingsPatch(a, cat, {...disabledToysOf(a, cat), name})});
    }, ok: '$name is off for ${a.name}');
    ref.invalidate(agentsProvider);
    if (ok) ref.invalidate(toolStatsProvider);
  }
}
