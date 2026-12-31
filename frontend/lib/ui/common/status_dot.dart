
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/common/context_ring.dart';
import 'package:meowstro/ui/common/format.dart';
import 'package:meowstro/ui/theme.dart';

/// Tooltip of a status dot, e.g. "Working · 112k / 200k context · tasks running". Unknown context (0) is left out; an unknown window shows only the tokens.
String statusDotTooltip({required String status, int contextTokens = 0, int contextWindow = 0, int tasksRunning = 0, List<String> activeKittens = const []}) {
  final word = status.isEmpty ? '' : '${status[0].toUpperCase()}${status.substring(1)}';
  final context = contextWindow > 0 ? '${formatTokens(contextTokens)} / ${formatTokens(contextWindow)} context' : '${formatTokens(contextTokens)} context';
  final parts = [
    if (word.isNotEmpty) word,
    if (contextTokens > 0) context,
    if (tasksRunning > 0) 'tasks running',
    if (activeKittens.length == 1) 'kitten working: ${activeKittens.first}' else if (activeKittens.length > 1) '${activeKittens.length} kittens active',
  ];
  return parts.join(' · ');
}

/// Whether a Purrvisor's dot shows the pink "kittens active" state. Lowest priority: only when nothing else applies, i.e. the
/// status is plain idle, no task runs and the context is below the warning level (the ring stays dim).
bool showsKittenActive({required String status, int tasksRunning = 0, int contextTokens = 0, int contextWindow = 0, List<String> activeKittens = const []}) =>
    activeKittens.isNotEmpty && status == 'idle' && tasksRunning == 0 && contextTokens <= contextWarnTokens(contextWindow);

class StatusDot extends StatefulWidget {
  final String status;
  /// Background tasks still running for this cat: a blue pulse, unless the cat is working (green) or failed (red).
  final int tasksRunning;
  /// The cat's last-call context size in tokens; a ring fills with it. 0 = unknown: no ring.
  final int contextTokens;
  /// The model's context window in tokens; 0 = unknown (the ring then uses the default window).
  final int contextWindow;
  /// Names of this Purrvisor's kittens that are not idle (`activeKittens`); pink when nothing else applies, and named in the tooltip.
  final List<String> activeKittens;
  const StatusDot(this.status, {super.key, this.tasksRunning = 0, this.contextTokens = 0, this.contextWindow = 0, this.activeKittens = const []});
  @override
  State<StatusDot> createState() => _StatusDotState();
}

class _StatusDotState extends State<StatusDot> with SingleTickerProviderStateMixin {
  late final AnimationController _c = AnimationController(vsync: this, duration: const Duration(milliseconds: 1200))..repeat(reverse: true);
  @override
  void dispose() {
    _c.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final tasks = widget.tasksRunning > 0 && widget.status != 'working' && widget.status != 'failed';
    final pink = showsKittenActive(status: widget.status, tasksRunning: widget.tasksRunning, contextTokens: widget.contextTokens, contextWindow: widget.contextWindow, activeKittens: widget.activeKittens);
    final col = switch (widget.status) { 'working' => C.ok, 'failed' => C.bad, _ when tasks => C.blue, 'waiting' => C.accent, _ when pink => C.pink, _ => C.dim };
    final dot = Container(width: 8, height: 8, decoration: BoxDecoration(color: col, shape: BoxShape.circle));
    final pulsing = widget.status == 'working' || tasks;
    final animated = pulsing ? FadeTransition(opacity: Tween(begin: .4, end: 1.0).animate(_c), child: dot) : dot;
    final tokens = widget.contextTokens;
    final child = tokens > 0
        ? SizedBox(
            width: 14,
            height: 14,
            child: Stack(alignment: Alignment.center, children: [
              CustomPaint(
                key: const ValueKey('context-ring'),
                size: const Size.square(14),
                painter: ContextRingPainter(contextFraction(tokens, widget.contextWindow), tokens > contextWarnTokens(widget.contextWindow) ? C.accent : C.dim),
              ),
              animated,
            ]),
          )
        : animated;
    final tip = statusDotTooltip(status: widget.status, contextTokens: tokens, contextWindow: widget.contextWindow, tasksRunning: widget.tasksRunning, activeKittens: widget.activeKittens);
    return tip.isEmpty ? child : Tooltip(message: tip, waitDuration: const Duration(milliseconds: 600), child: child);
  }
}
