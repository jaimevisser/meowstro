import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/left/balance_chip.dart';
import 'package:meowstro/ui/left/heavy_tasks_chip.dart';
import 'package:meowstro/ui/left/node_chips.dart';
import 'package:meowstro/ui/left/usage_pace.dart';
import 'package:meowstro/ui/theme.dart';

class UsageWidget extends ConsumerWidget {
  const UsageWidget({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final usage = ref.watch(usageProvider).value ?? const <Usage>[];
    return Container(
      decoration: const BoxDecoration(color: C.panel, border: Border(top: BorderSide(color: C.line))),
      padding: const EdgeInsets.fromLTRB(12, 8, 12, 10),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
        const NodeChips(),
        const Text('LITTER BOX', style: TextStyle(fontSize: 10.5, letterSpacing: .8, color: C.dim)),
        const SizedBox(height: 6),
        if (usage.isEmpty) const Text('No accounts', style: TextStyle(color: C.dim, fontSize: 11)),
        if (usage.isNotEmpty)
          // one table: the account column and the period-label column take the width they need (shared by all rows, so
          // the bars line up); the bars take the rest
          Table(
            columnWidths: const {0: IntrinsicColumnWidth(), 1: IntrinsicColumnWidth(), 2: FlexColumnWidth()},
            defaultVerticalAlignment: TableCellVerticalAlignment.top,
            children: [for (final u in usage) _accountRow(ref, u)],
          ),
        if (usage.isNotEmpty) ...[const SizedBox(height: 4), const BalanceChip()],
        const HeavyTasksChip(),
      ]),
    );
  }

  // every cell of the row opens the provider in Settings; the meter tooltips inside keep working
  TableRow _accountRow(WidgetRef ref, Usage u) {
    Widget tap(Widget child, {Key? key, bool tooltip = false}) {
      final region = MouseRegion(
        cursor: SystemMouseCursors.click,
        child: InkWell(key: key, onTap: () => _openProviders(ref), child: child),
      );
      return tooltip ? Tooltip(message: 'Open providers settings', waitDuration: const Duration(milliseconds: 600), child: region) : region;
    }
    const rowHeight = 14.0;
    return TableRow(children: [
      tap(
        Padding(
          padding: const EdgeInsets.only(bottom: 6, right: 8),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
            AccountTag(u.accountId, fallback: u.label, style: const TextStyle(fontSize: 11.5), iconSize: 13),
          ]),
        ),
        key: ValueKey('litter-account-${u.accountId}'),
        tooltip: true,
      ),
      tap(
        Padding(
          padding: const EdgeInsets.only(bottom: 6, right: 8),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
            for (final w in u.windows) SizedBox(height: rowHeight, child: Align(alignment: Alignment.centerLeft, child: Text(w.window, style: const TextStyle(fontSize: 9.5, color: C.dim)))),
          ]),
        ),
      ),
      tap(
        Padding(
          padding: const EdgeInsets.only(bottom: 6),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
            // the reason sits in the bars column (the flexible one), so a long message cannot squeeze the bars of the other rows
            if (u.error.isNotEmpty && u.windows.isEmpty)
              Tooltip(
                message: u.error,
                child: const SizedBox(height: rowHeight, child: Align(alignment: Alignment.centerLeft, child: Text('meter unavailable · hover for why', maxLines: 1, overflow: TextOverflow.ellipsis, style: TextStyle(fontSize: 9.5, color: C.warn)))),
              ),
            for (final w in u.windows)
              Tooltip(
                message: w.quota > 0
                    ? '${w.window}: ${w.percent.toStringAsFixed(0)}%${periodElapsed(w.window, w.resetsAt) != null ? ' · ${(periodElapsed(w.window, w.resetsAt)! * 100).round()}% of the period elapsed' : ''}${w.resetsAt > 0 ? ' · resets in ${resetsIn(w.resetsAt)}' : ''}'
                    : '${w.window}: \$${w.used.toStringAsFixed(2)} spent (no quota set)${w.resetsAt > 0 ? ' · window resets in ${resetsIn(w.resetsAt)}' : ''}',
                child: SizedBox(
                  height: rowHeight,
                  child: Align(
                    alignment: Alignment.centerLeft,
                    child: w.quota > 0
                        ? _PacedBar(percent: w.percent, elapsed: periodElapsed(w.window, w.resetsAt))
                        : Text('\$${w.used.toStringAsFixed(2)} spent', style: const TextStyle(fontSize: 9.5, color: C.dim)),
                  ),
                ),
              ),
          ]),
        ),
      ),
    ]);
  }
}

/// Opens Settings on the providers (accounts) tab.
void _openProviders(WidgetRef ref) {
  ref.read(settingsTabProvider.notifier).set(accountsTab);
  ref.read(selectionProvider.notifier).go(AppView.settings);
}

/// Usage bar with a tick showing how far through the usage period we are. The bar is accent-coloured while usage runs
/// ahead of the period (see [burningFaster]); otherwise it is green, or red at 90% and above.
class _PacedBar extends StatelessWidget {
  final double percent;
  final double? elapsed;
  const _PacedBar({required this.percent, this.elapsed});
  @override
  Widget build(BuildContext context) {
    final color = burningFaster(percent, elapsed) ? C.accent : (percent >= 90 ? C.bad : C.ok);
    return LayoutBuilder(
        builder: (context, c) => Stack(clipBehavior: Clip.none, children: [
          ClipRRect(
            borderRadius: BorderRadius.circular(3),
            child: LinearProgressIndicator(
              value: (percent / 100).clamp(0.0, 1.0),
              minHeight: 5,
              backgroundColor: C.panel2,
              color: color,
            ),
          ),
          if (elapsed != null) Positioned(left: (c.maxWidth * elapsed!).clamp(0.0, c.maxWidth > 2 ? c.maxWidth - 1 : 1.0) - 1, top: -2, bottom: -2, child: Container(width: 2, decoration: BoxDecoration(color: C.text, borderRadius: BorderRadius.circular(1)))),
        ]),
      );
  }
}
