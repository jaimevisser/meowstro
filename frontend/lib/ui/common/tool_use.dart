import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

const _meowPrefix = 'mcp__meowstro__';

/// The day windows a tool-use view can show.
const toolWindows = [7, 30, 90];

/// Splits a tool name into its shared prefix (dimmed in the table) and the name that is shown.
(String, String) splitToolName(String name) => name.startsWith(_meowPrefix) ? (_meowPrefix, name.substring(_meowPrefix.length)) : ('', name);

/// Sizes in human units: 850 B, 2.4 KB, 12 KB, 1.2 MB.
String formatBytes(int n) {
  if (n < 1000) return '$n B';
  if (n < 1000000) return '${_oneDecimal(n / 1000)} KB';
  return '${_oneDecimal(n / 1000000)} MB';
}

String _oneDecimal(double v) {
  if (v >= 10) return '${v.round()}';
  final s = v.toStringAsFixed(1);
  return s.endsWith('.0') ? s.substring(0, s.length - 2) : s;
}

/// Columns of the Tool use table. Clicking a header sorts by it.
enum ToolColumn { name, calls, cats, resultTotal, resultAvg, resultMax, inputTotal, inputAvg, inputMax, lastUsed }

/// The default sort: most called first.
const defaultToolColumn = ToolColumn.calls;

num _sortValue(ToolColumn c, ToolStat t) => switch (c) {
      ToolColumn.calls => t.calls,
      ToolColumn.cats => t.cats,
      ToolColumn.resultTotal => t.totalResultBytes,
      ToolColumn.resultAvg => t.avgResultBytes,
      ToolColumn.resultMax => t.maxResultBytes,
      ToolColumn.inputTotal => t.totalInputBytes,
      ToolColumn.inputAvg => t.avgInputBytes,
      ToolColumn.inputMax => t.maxInputBytes,
      ToolColumn.lastUsed => t.lastUsed,
      ToolColumn.name => 0,
    };

/// Sorted by [column], descending (largest first) by default; equal values sort by name.
List<ToolStat> sortedTools(List<ToolStat> tools, ToolColumn column, {bool descending = true}) {
  return [...tools]..sort((a, b) {
      final c = column == ToolColumn.name ? a.name.compareTo(b.name) : _sortValue(column, a).compareTo(_sortValue(column, b));
      final r = descending ? -c : c;
      return r != 0 ? r : a.name.compareTo(b.name);
    });
}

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

/// One line over the table: the calls and the bytes of results and input in the listed tools.
class ToolTotalsLine extends StatelessWidget {
  final ToolTotals totals;
  const ToolTotalsLine(this.totals, {super.key});
  @override
  Widget build(BuildContext context) => Text(
        '${totals.calls} calls · ${formatBytes(totals.resultBytes)} of results · ${formatBytes(totals.inputBytes)} of input',
        key: const ValueKey('tool-totals'),
        style: const TextStyle(color: C.dim, fontSize: 12),
      );
}

class _Col {
  final ToolColumn id;
  final String head;
  final String Function(ToolStat t) text;
  /// Only shown when the table has room for it.
  final bool wide, dim;
  const _Col(this.id, this.head, this.text, {this.wide = false, this.dim = false});
}

/// Tools by calls to start with: name (the shared prefix dimmed), calls, cats, result and input sizes (total, average, max) and last used.
/// Click a header to sort by it; click again to flip. Narrow tables drop the less useful columns (cats, max input, last used).
/// A tool that is off for the cat (`enabled == false`) is dimmed.
class ToolTable extends StatefulWidget {
  final List<ToolStat> tools;
  const ToolTable(this.tools, {super.key});

  @override
  State<ToolTable> createState() => _ToolTableState();
}

class _ToolTableState extends State<ToolTable> {
  ToolColumn column = defaultToolColumn;
  bool descending = true;

  void _sortBy(ToolColumn c) => setState(() {
        if (c == column) {
          descending = !descending;
        } else {
          column = c;
          descending = c != ToolColumn.name;
        }
      });

  static const _columns = [
    _Col(ToolColumn.calls, 'Calls', _calls),
    _Col(ToolColumn.cats, 'Cats', _cats, wide: true),
    _Col(ToolColumn.resultTotal, 'Result', _resultTotal),
    _Col(ToolColumn.resultAvg, 'Avg result', _resultAvg),
    _Col(ToolColumn.resultMax, 'Max result', _resultMax),
    _Col(ToolColumn.inputTotal, 'Input', _inputTotal),
    _Col(ToolColumn.inputAvg, 'Avg input', _inputAvg),
    _Col(ToolColumn.inputMax, 'Max input', _inputMax, wide: true),
    _Col(ToolColumn.lastUsed, 'Last used', _lastUsed, wide: true, dim: true),
  ];
  static String _calls(ToolStat t) => '${t.calls}';
  static String _cats(ToolStat t) => '${t.cats}';
  static String _resultTotal(ToolStat t) => formatBytes(t.totalResultBytes);
  static String _resultAvg(ToolStat t) => formatBytes(t.avgResultBytes);
  static String _resultMax(ToolStat t) => formatBytes(t.maxResultBytes);
  static String _inputTotal(ToolStat t) => formatBytes(t.totalInputBytes);
  static String _inputAvg(ToolStat t) => formatBytes(t.avgInputBytes);
  static String _inputMax(ToolStat t) => formatBytes(t.maxInputBytes);
  static String _lastUsed(ToolStat t) => t.lastUsed <= 0 ? '—' : relTime(t.lastUsed);

  @override
  Widget build(BuildContext context) {
    const head = TextStyle(color: C.dim, fontSize: 11);
    Widget cell(Widget w) => Padding(padding: const EdgeInsets.symmetric(vertical: 5, horizontal: 8), child: w);
    Widget num(String t, {bool dim = false}) => Align(
          alignment: Alignment.centerRight,
          child: Text(t, style: TextStyle(fontSize: 12.5, color: dim ? C.dim : null)),
        );
    return LayoutBuilder(builder: (context, constraints) {
      final wide = constraints.maxWidth >= 900;
      final cols = [for (final c in _columns) if (wide || !c.wide) c];
      // a column hidden by the width cannot stay the sort: fall back to the default
      var key = column;
      var desc = descending;
      if (key != ToolColumn.name && !cols.any((c) => c.id == key)) {
        key = defaultToolColumn;
        desc = true;
      }
      final sorted = sortedTools(widget.tools, key, descending: desc);
      Widget header(ToolColumn id, String label, {bool left = false}) {
        final active = id == key;
        return cell(GestureDetector(
          key: ValueKey('sort-${id.name}'),
          behavior: HitTestBehavior.opaque,
          onTap: () => _sortBy(id),
          child: Align(
            alignment: left ? Alignment.centerLeft : Alignment.centerRight,
            child: Text.rich(
              TextSpan(children: [
                TextSpan(text: label, style: active ? head.copyWith(color: C.text, fontWeight: FontWeight.w600) : head),
                if (active) TextSpan(text: desc ? ' ▼' : ' ▲', style: const TextStyle(color: C.accent, fontSize: 9)),
              ]),
            ),
          ),
        ));
      }

      return SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        child: Table(
          columnWidths: {0: const FixedColumnWidth(200), for (var i = 1; i <= cols.length; i++) i: const IntrinsicColumnWidth()},
          border: const TableBorder(horizontalInside: BorderSide(color: C.line)),
          children: [
            TableRow(children: [
              header(ToolColumn.name, 'Toy', left: true),
              for (final c in cols) header(c.id, c.head),
            ]),
            for (final t in sorted)
              TableRow(key: ValueKey('tool-${t.name}'), children: [
                cell(_name(t)),
                for (final c in cols) cell(num(c.text(t), dim: c.dim)),
              ]),
          ],
        ),
      );
    });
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
