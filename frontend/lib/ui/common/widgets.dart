import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_svg/flutter_svg.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/theme.dart';

/// The context window the status ring is measured against when the cat does not report its own.
const kContextWindowTokens = 200000;

/// The window a cat's ring uses: its reported `context_window`, or the default when unknown (0).
int effectiveContextWindow(int reported) => reported > 0 ? reported : kContextWindowTokens;

/// Above half the window the ring turns accent.
int contextWarnTokens(int window) => effectiveContextWindow(window) ~/ 2;

/// Share of the context window in use, 0..1.
double contextFraction(int tokens, [int window = 0]) => (tokens / effectiveContextWindow(window)).clamp(0.0, 1.0).toDouble();

/// Compact token count: 512, 112k, 1.2M.
String formatTokens(int n) {
  if (n >= 1000000) {
    final m = (n / 1000000).toStringAsFixed(1);
    return '${m.endsWith('.0') ? m.substring(0, m.length - 2) : m}M';
  }
  if (n >= 1000) return '${(n / 1000).round()}k';
  return '$n';
}

/// AI credits of a Copilot turn to two decimals: 2.17.
String formatCredits(double n) => n.toStringAsFixed(2);

/// Tooltip of a status dot, e.g. "Working · 112k / 200k context · tasks running". Unknown context (0) is left out; an unknown window shows only the tokens.
String statusDotTooltip({required String status, int contextTokens = 0, int contextWindow = 0, int tasksRunning = 0}) {
  final word = status.isEmpty ? '' : '${status[0].toUpperCase()}${status.substring(1)}';
  final context = contextWindow > 0 ? '${formatTokens(contextTokens)} / ${formatTokens(contextWindow)} context' : '${formatTokens(contextTokens)} context';
  final parts = [
    if (word.isNotEmpty) word,
    if (contextTokens > 0) context,
    if (tasksRunning > 0) 'tasks running',
  ];
  return parts.join(' · ');
}

/// Draws the context ring: a faint track with the used share as an arc from the top.
class ContextRingPainter extends CustomPainter {
  final double fraction;
  final Color color;
  const ContextRingPainter(this.fraction, this.color);
  static const stroke = 2.0;
  @override
  void paint(Canvas canvas, Size size) {
    final center = size.center(Offset.zero);
    final radius = (size.shortestSide - stroke) / 2;
    canvas.drawCircle(
        center,
        radius,
        Paint()
          ..style = PaintingStyle.stroke
          ..strokeWidth = stroke
          ..color = C.dim.withValues(alpha: .25));
    canvas.drawArc(
        Rect.fromCircle(center: center, radius: radius),
        -math.pi / 2,
        2 * math.pi * fraction,
        false,
        Paint()
          ..style = PaintingStyle.stroke
          ..strokeWidth = stroke
          ..strokeCap = StrokeCap.round
          ..color = color);
  }

  @override
  bool shouldRepaint(ContextRingPainter old) => old.fraction != fraction || old.color != color;
}

class StatusDot extends StatefulWidget {
  final String status;
  /// Background tasks still running for this cat: a blue pulse, unless the cat is working (green) or failed (red).
  final int tasksRunning;
  /// The cat's last-call context size in tokens; a ring fills with it. 0 = unknown: no ring.
  final int contextTokens;
  /// The model's context window in tokens; 0 = unknown (the ring then uses the default window).
  final int contextWindow;
  const StatusDot(this.status, {super.key, this.tasksRunning = 0, this.contextTokens = 0, this.contextWindow = 0});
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
    final col = switch (widget.status) { 'working' => C.ok, 'failed' => C.bad, _ when tasks => C.blue, 'waiting' => C.accent, _ => C.dim };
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
    final tip = statusDotTooltip(status: widget.status, contextTokens: tokens, contextWindow: widget.contextWindow, tasksRunning: widget.tasksRunning);
    return tip.isEmpty ? child : Tooltip(message: tip, waitDuration: const Duration(milliseconds: 600), child: child);
  }
}

/// A tab of a shell (project or cat page). A badge shows a blue count, e.g. running tasks.
class ShellTab extends StatelessWidget {
  final IconData icon;
  final String label;
  final bool selected;
  final VoidCallback onTap;
  final int badge;
  const ShellTab({super.key, required this.icon, required this.label, required this.selected, required this.onTap, this.badge = 0});
  @override
  Widget build(BuildContext context) => InkWell(
        onTap: onTap,
        canRequestFocus: false,
        child: Container(
          height: 40,
          padding: const EdgeInsets.symmetric(horizontal: 12),
          decoration: BoxDecoration(border: Border(bottom: BorderSide(color: selected ? C.accent : Colors.transparent, width: 2))),
          child: Row(children: [
            Icon(icon, size: 16, color: selected ? C.accent : C.dim),
            const SizedBox(width: 6),
            Text(label, style: TextStyle(fontSize: 13, color: selected ? C.text : C.dim)),
            if (badge > 0) ...[
              const SizedBox(width: 6),
              Container(
                key: const ValueKey('tab-badge'),
                padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
                decoration: BoxDecoration(color: C.blue, borderRadius: BorderRadius.circular(8)),
                child: Text('$badge', style: const TextStyle(fontSize: 10.5, color: C.bg, fontWeight: FontWeight.w600)),
              ),
            ],
          ]),
        ),
      );
}

class Pill extends StatelessWidget {
  final String text;
  final Color? dot;
  final IconData? icon;
  final Widget? leading;
  const Pill(this.text, {super.key, this.dot, this.icon, this.leading});
  @override
  Widget build(BuildContext context) => Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
        decoration: BoxDecoration(color: C.panel2, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
        child: Row(mainAxisSize: MainAxisSize.min, children: [
          if (dot != null) Padding(padding: const EdgeInsets.only(right: 4), child: Icon(Icons.circle, size: 8, color: dot)),
          if (icon != null) Padding(padding: const EdgeInsets.only(right: 4), child: Icon(icon, size: 12, color: C.dim)),
          if (leading != null) Padding(padding: const EdgeInsets.only(right: 4), child: leading),
          Text(text, style: const TextStyle(fontSize: 11, color: C.dim)),
        ]),
      );
}

/// Small icon for a provider service (claude, copilot, …).
class ProviderIcon extends StatelessWidget {
  final String provider;
  final double size;
  const ProviderIcon(this.provider, {super.key, this.size = 14});
  @override
  Widget build(BuildContext context) {
    // Brand marks from Simple Icons (CC0), tinted for the dark UI.
    final (asset, color) = switch (provider) {
      'claude' => ('assets/providers/claude.svg', const Color(0xFFD97757)),
      'copilot' => ('assets/providers/copilot.svg', const Color(0xFFE6EDF3)),
      'agy' => ('assets/providers/agy.svg', const Color(0xFF4285F4)),
      _ => (null, C.dim),
    };
    return Tooltip(
      message: provider,
      child: asset == null
          ? Icon(provider == 'fake' ? Icons.science_outlined : Icons.memory, size: size, color: color)
          : SvgPicture.asset(asset, width: size, height: size, colorFilter: ColorFilter.mode(color, BlendMode.srcIn)),
    );
  }
}

/// Provider icon followed by the account name the user gave it. Resolves the account by id so renames show up everywhere.
class AccountTag extends ConsumerWidget {
  final String accountId;
  final String fallback;
  final TextStyle? style;
  final double iconSize;
  const AccountTag(this.accountId, {super.key, this.fallback = '', this.style, this.iconSize = 14});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final a = (ref.watch(accountsProvider).value ?? const <Account>[]).where((a) => a.id == accountId).firstOrNull;
    return Row(mainAxisSize: MainAxisSize.min, children: [
      if (a != null) Padding(padding: const EdgeInsets.only(right: 5), child: ProviderIcon(a.provider, size: iconSize)),
      Flexible(child: Text(a?.label ?? fallback, style: style, overflow: TextOverflow.ellipsis)),
    ]);
  }
}

/// A Pill for an account: provider icon + user-given name.
class AccountPill extends ConsumerWidget {
  final String accountId;
  final String fallback;
  const AccountPill(this.accountId, {super.key, this.fallback = ''});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final a = (ref.watch(accountsProvider).value ?? const <Account>[]).where((a) => a.id == accountId).firstOrNull;
    return Pill(a?.label ?? fallback, leading: a == null ? const Icon(Icons.key, size: 12, color: C.dim) : ProviderIcon(a.provider, size: 12));
  }
}

class SectionHeader extends StatelessWidget {
  final String title;
  final Widget? trailing;
  const SectionHeader(this.title, {super.key, this.trailing});
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.fromLTRB(12, 14, 8, 4),
        child: Row(children: [
          Expanded(child: Text(title.toUpperCase(), style: const TextStyle(fontSize: 10.5, letterSpacing: .8, color: C.dim))),
          ?trailing,
        ]),
      );
}

class TinyIcon extends StatelessWidget {
  final IconData icon;
  final String tooltip;
  final VoidCallback? onTap; // null = disabled
  final double size;
  final Color? color;
  const TinyIcon(this.icon, this.tooltip, this.onTap, {super.key, this.size = 16, this.color});
  @override
  Widget build(BuildContext context) => IconButton(
        icon: Icon(icon, size: size, color: onTap == null ? C.line : (color ?? C.dim)),
        tooltip: tooltip,
        onPressed: onTap,
        visualDensity: VisualDensity.compact,
        padding: EdgeInsets.zero,
        constraints: const BoxConstraints(minWidth: 26, minHeight: 26),
      );
}

/// Title + body scaffold used by center-pane screens.
class PageFrame extends StatelessWidget {
  final String title;
  final Widget child;
  final List<Widget> actions;
  final Widget? leading;
  const PageFrame({super.key, required this.title, required this.child, this.actions = const [], this.leading});
  @override
  Widget build(BuildContext context) => Column(children: [
        Container(
          height: 44,
          padding: const EdgeInsets.symmetric(horizontal: 14),
          decoration: const BoxDecoration(color: C.panel, border: Border(bottom: BorderSide(color: C.line))),
          child: Row(children: [
            if (leading != null) Padding(padding: const EdgeInsets.only(right: 8), child: leading),
            Expanded(child: Text(title, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 14), overflow: TextOverflow.ellipsis)),
            ...actions,
          ]),
        ),
        Expanded(child: child),
      ]);
}

class Labeled extends StatelessWidget {
  final String label;
  final Widget child;
  const Labeled(this.label, this.child, {super.key});
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.only(bottom: 12),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(label, style: const TextStyle(color: C.dim, fontSize: 11.5)),
          const SizedBox(height: 4),
          child,
        ]),
      );
}

void toast(BuildContext context, String msg, {bool error = false}) {
  ScaffoldMessenger.maybeOf(context)
    ?..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(content: Text(msg, style: const TextStyle(color: C.text)), backgroundColor: error ? C.bad : C.panel2, behavior: SnackBarBehavior.floating, width: 420));
}

/// Runs an async action, toasting errors. Returns true on success.
Future<bool> guarded(BuildContext context, Future<void> Function() f, {String? ok}) async {
  try {
    await f();
    if (ok != null && context.mounted) toast(context, ok);
    return true;
  } catch (e) {
    if (context.mounted) toast(context, '$e', error: true);
    return false;
  }
}

String relTime(int ms) {
  if (ms <= 0) return '';
  final d = DateTime.now().difference(DateTime.fromMillisecondsSinceEpoch(ms));
  if (d.inSeconds < 60) return 'just now';
  if (d.inMinutes < 60) return '${d.inMinutes}m ago';
  if (d.inHours < 24) return '${d.inHours}h ago';
  return '${d.inDays}d ago';
}

String resetsIn(int ms) {
  if (ms <= 0) return '';
  final d = DateTime.fromMillisecondsSinceEpoch(ms).difference(DateTime.now());
  if (d.isNegative) return 'now';
  if (d.inMinutes < 60) return '${d.inMinutes}m';
  if (d.inHours < 48) return '${d.inHours}h';
  return '${d.inDays}d';
}

/// The cat that spawned [a]: `parent_name` if the backend sent one (works for archived parents), else a lookup by `parent_id` in [all]; '' if none.
String parentLabel(Agent a, Iterable<Agent> all) {
  if (a.parentName.isNotEmpty) return a.parentName;
  if (a.parentId.isEmpty) return '';
  return all.where((p) => p.id == a.parentId).firstOrNull?.name ?? '';
}

/// Sidebar subtitle of a kitten: project and parent (the branch and worktree live in the row tooltip, chat header and kitten settings).
String agentSub(Agent a, Map<String, Project> projects, [Iterable<Agent> all = const []]) {
  final p = projects[a.projectId]?.name ?? '';
  final par = parentLabel(a, all);
  return [p, if (par.isNotEmpty) '↳ $par'].where((s) => s.isNotEmpty).join(' · ');
}
