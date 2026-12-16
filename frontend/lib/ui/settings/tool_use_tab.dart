import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/models.dart';
import '../../state/providers.dart';
import '../common/widgets.dart';
import '../theme.dart';

const _meowPrefix = 'mcp__meowstro__';

/// Splits a tool name into its shared prefix (dimmed in the table) and the name that is shown.
(String, String) splitToolName(String name) => name.startsWith(_meowPrefix) ? (_meowPrefix, name.substring(_meowPrefix.length)) : ('', name);

/// Average result size in characters: 850, 2.4k, 12k.
String formatChars(int n) {
  if (n < 1000) return '$n';
  if (n < 10000) {
    final k = (n / 1000).toStringAsFixed(1);
    return '${k.endsWith('.0') ? k.substring(0, k.length - 2) : k}k';
  }
  return '${(n / 1000).round()}k';
}

/// Most called first; equal counts sort by name.
List<ToolStat> sortedByCalls(List<ToolStat> tools) =>
    [...tools]..sort((a, b) => a.calls != b.calls ? b.calls.compareTo(a.calls) : a.name.compareTo(b.name));

/// Tool use settings: a table of the tools by calls over a chosen window, and the tools never called in it.
class ToolUseTab extends ConsumerStatefulWidget {
  const ToolUseTab({super.key});
  @override
  ConsumerState<ToolUseTab> createState() => _ToolUseTabState();
}

class _ToolUseTabState extends ConsumerState<ToolUseTab> {
  static const windows = [7, 30, 90];
  int days = 30;

  @override
  Widget build(BuildContext context) {
    final stats = ref.watch(toolStatsProvider(days));
    return ListView(padding: const EdgeInsets.all(20), children: [
      Row(children: [
        const Text('Window', style: TextStyle(color: C.dim, fontSize: 12)),
        const SizedBox(width: 10),
        for (final d in windows)
          Padding(
            padding: const EdgeInsets.only(right: 6),
            child: ChoiceChip(key: ValueKey('window-$d'), label: Text('$d days'), selected: d == days, onSelected: (_) => setState(() => days = d)),
          ),
      ]),
      const SizedBox(height: 16),
      stats.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: _body,
      ),
    ]);
  }

  Widget _body(ToolStats s) {
    final tools = sortedByCalls(s.tools);
    final window = s.days > 0 ? s.days : days;
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      if (tools.isEmpty)
        Text('No tool calls in the last $window days.', style: const TextStyle(color: C.dim))
      else
        _table(tools),
      if (s.neverCalled.isNotEmpty) ...[
        const SizedBox(height: 22),
        Text('Never called in $window days', style: const TextStyle(color: C.dim, fontSize: 12)),
        const SizedBox(height: 6),
        Wrap(spacing: 6, runSpacing: 6, children: [
          for (final n in s.neverCalled)
            Container(
              key: ValueKey('never-$n'),
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
              decoration: BoxDecoration(color: C.panel2, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
              child: Text(splitToolName(n).$2, style: mono.copyWith(fontSize: 11, color: C.dim)),
            ),
        ]),
      ],
    ]);
  }

  Widget _table(List<ToolStat> tools) {
    const head = TextStyle(color: C.dim, fontSize: 11);
    Widget num(String t, {TextStyle? style}) => Align(alignment: Alignment.centerRight, child: Text(t, style: style ?? const TextStyle(fontSize: 12.5)));
    Widget cell(Widget w) => Padding(padding: const EdgeInsets.symmetric(vertical: 5, horizontal: 8), child: w);
    return Table(
      columnWidths: const {0: FlexColumnWidth(3), 1: IntrinsicColumnWidth(), 2: IntrinsicColumnWidth(), 3: IntrinsicColumnWidth(), 4: IntrinsicColumnWidth()},
      border: const TableBorder(horizontalInside: BorderSide(color: C.line)),
      children: [
        TableRow(children: [
          cell(const Text('Tool', style: head)),
          cell(const Align(alignment: Alignment.centerRight, child: Text('Calls', style: head))),
          cell(const Align(alignment: Alignment.centerRight, child: Text('Cats', style: head))),
          cell(const Align(alignment: Alignment.centerRight, child: Text('Avg result', style: head))),
          cell(const Align(alignment: Alignment.centerRight, child: Text('Last used', style: head))),
        ]),
        for (final t in tools)
          TableRow(key: ValueKey('tool-${t.name}'), children: [
            cell(_name(t.name)),
            cell(num('${t.calls}')),
            cell(num('${t.cats}')),
            cell(num(formatChars(t.avgResultChars))),
            cell(num(t.lastUsed <= 0 ? '—' : relTime(t.lastUsed), style: const TextStyle(fontSize: 12.5, color: C.dim))),
          ]),
      ],
    );
  }

  Widget _name(String name) {
    final (prefix, short) = splitToolName(name);
    return Text.rich(
      TextSpan(children: [
        if (prefix.isNotEmpty) TextSpan(text: prefix, style: const TextStyle(color: C.dim)),
        TextSpan(text: short),
      ]),
      style: mono.copyWith(fontSize: 12),
      overflow: TextOverflow.ellipsis,
    );
  }
}
