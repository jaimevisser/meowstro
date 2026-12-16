import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../state/providers.dart';
import '../common/tool_use.dart';
import '../theme.dart';

/// Tool use settings: the tools by calls over a window, for all cats or only the Purrvisors or the kittens
/// (to fine-tune their default toys), and the tools never called in it.
class ToolUseTab extends ConsumerStatefulWidget {
  const ToolUseTab({super.key});
  @override
  ConsumerState<ToolUseTab> createState() => _ToolUseTabState();
}

class _ToolUseTabState extends ConsumerState<ToolUseTab> {
  int days = 30;
  String kind = ''; // '' = all cats, else 'purrvisor' or 'kitten'

  @override
  Widget build(BuildContext context) {
    final stats = ref.watch(toolStatsProvider((days: days, agent: '', kind: kind)));
    return ListView(padding: const EdgeInsets.all(20), children: [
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
              Text('No tool calls in the last $window days.', style: const TextStyle(color: C.dim))
            else
              ToolTable(s.tools),
            if (s.neverCalled.isNotEmpty) ...[
              const SizedBox(height: 22),
              Text('Never called in $window days', style: const TextStyle(color: C.dim, fontSize: 12)),
              const SizedBox(height: 6),
              Wrap(spacing: 6, runSpacing: 6, children: [
                for (final n in s.neverCalled) ToolChip(n, key: ValueKey('never-$n')),
              ]),
            ],
          ]);
        },
      ),
    ]);
  }
}
