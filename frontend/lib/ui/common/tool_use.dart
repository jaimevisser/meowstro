import 'package:material_ui/material_ui.dart';

import '../../models/models.dart';
import 'widgets.dart';
import '../theme.dart';

const _meowPrefix = 'mcp__meowstro__';

/// The day windows a tool-use view can show.
const toolWindows = [7, 30, 90];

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

/// Choice chips for the window in days.
class ToolWindowPicker extends StatelessWidget {
  final int days;
  final ValueChanged<int> onChanged;
  const ToolWindowPicker({super.key, required this.days, required this.onChanged});
  @override
  Widget build(BuildContext context) => Row(children: [
        const Text('Window', style: TextStyle(color: C.dim, fontSize: 12)),
        const SizedBox(width: 10),
        for (final d in toolWindows)
          Padding(
            padding: const EdgeInsets.only(right: 6),
            child: ChoiceChip(key: ValueKey('window-$d'), label: Text('$d days'), selected: d == days, onSelected: (_) => onChanged(d)),
          ),
      ]);
}

/// Tools by calls: name (the shared prefix dimmed), calls, cats, average result size and last used.
/// A tool that is off for the cat (`enabled == false`) is dimmed.
class ToolTable extends StatelessWidget {
  final List<ToolStat> tools;
  const ToolTable(this.tools, {super.key});

  @override
  Widget build(BuildContext context) {
    const head = TextStyle(color: C.dim, fontSize: 11);
    final sorted = sortedByCalls(tools);
    Widget num(String t, {TextStyle? style}) => Align(alignment: Alignment.centerRight, child: Text(t, style: style ?? const TextStyle(fontSize: 12.5)));
    Widget cell(Widget w) => Padding(padding: const EdgeInsets.symmetric(vertical: 5, horizontal: 8), child: w);
    Widget headCell(String t) => cell(Align(alignment: t == 'Tool' ? Alignment.centerLeft : Alignment.centerRight, child: Text(t, style: head)));
    return Table(
      columnWidths: const {0: FlexColumnWidth(3), 1: IntrinsicColumnWidth(), 2: IntrinsicColumnWidth(), 3: IntrinsicColumnWidth(), 4: IntrinsicColumnWidth()},
      border: const TableBorder(horizontalInside: BorderSide(color: C.line)),
      children: [
        TableRow(children: [for (final h in const ['Tool', 'Calls', 'Cats', 'Avg result', 'Last used']) headCell(h)]),
        for (final t in sorted)
          TableRow(key: ValueKey('tool-${t.name}'), children: [
            cell(_name(t)),
            cell(num('${t.calls}')),
            cell(num('${t.cats}')),
            cell(num(formatChars(t.avgResultChars))),
            cell(num(t.lastUsed <= 0 ? '—' : relTime(t.lastUsed), style: const TextStyle(fontSize: 12.5, color: C.dim))),
          ]),
      ],
    );
  }

  Widget _name(ToolStat t) {
    final (prefix, short) = splitToolName(t.name);
    final off = t.enabled == false;
    final color = off ? C.dim : null;
    return Text.rich(
      TextSpan(children: [
        if (prefix.isNotEmpty) TextSpan(text: prefix, style: const TextStyle(color: C.dim)),
        TextSpan(text: short),
      ]),
      style: mono.copyWith(fontSize: 12, color: color),
      overflow: TextOverflow.ellipsis,
    );
  }
}

/// A small chip with a tool's short name, for the "never called" and "enabled but unused" lists.
class ToolChip extends StatelessWidget {
  final String name;
  final Widget? trailing;
  const ToolChip(this.name, {super.key, this.trailing});
  @override
  Widget build(BuildContext context) => Container(
        padding: const EdgeInsets.fromLTRB(8, 3, 4, 3),
        decoration: BoxDecoration(color: C.panel2, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
        child: Row(mainAxisSize: MainAxisSize.min, children: [
          Text(splitToolName(name).$2, style: mono.copyWith(fontSize: 11, color: C.dim)),
          if (trailing != null) ...[const SizedBox(width: 4), trailing!],
        ]),
      );
}
