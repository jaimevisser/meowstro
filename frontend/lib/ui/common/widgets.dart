import 'package:material_ui/material_ui.dart';

import '../../models/models.dart';
import '../theme.dart';

class StatusDot extends StatefulWidget {
  final String status;
  const StatusDot(this.status, {super.key});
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
    final col = switch (widget.status) { 'working' => C.ok, 'waiting' => C.accent, 'failed' => C.bad, _ => C.dim };
    final dot = Container(width: 8, height: 8, decoration: BoxDecoration(color: col, shape: BoxShape.circle));
    if (widget.status != 'working') return dot;
    return FadeTransition(opacity: Tween(begin: .4, end: 1.0).animate(_c), child: dot);
  }
}

class Pill extends StatelessWidget {
  final String text;
  final Color? dot;
  final IconData? icon;
  const Pill(this.text, {super.key, this.dot, this.icon});
  @override
  Widget build(BuildContext context) => Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
        decoration: BoxDecoration(color: C.panel2, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
        child: Row(mainAxisSize: MainAxisSize.min, children: [
          if (dot != null) Padding(padding: const EdgeInsets.only(right: 4), child: Icon(Icons.circle, size: 8, color: dot)),
          if (icon != null) Padding(padding: const EdgeInsets.only(right: 4), child: Icon(icon, size: 12, color: C.dim)),
          Text(text, style: const TextStyle(fontSize: 11, color: C.dim)),
        ]),
      );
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
  final VoidCallback onTap;
  final double size;
  const TinyIcon(this.icon, this.tooltip, this.onTap, {super.key, this.size = 16});
  @override
  Widget build(BuildContext context) => IconButton(
        icon: Icon(icon, size: size, color: C.dim),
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

String agentSub(Agent a, Map<String, Project> projects) {
  final p = projects[a.projectId]?.name ?? '';
  return [p, a.branch].where((s) => s.isNotEmpty).join(' · ');
}
