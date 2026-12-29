import 'package:material_ui/material_ui.dart';

/// Scrolls [c] until the widget with [key] is on screen. Lazy lists build only what is near the viewport, so when the
/// target has no context yet the list is first jumped near where it should be ([fraction] of the scroll extent, 0 =
/// start of the scroll direction) and then nudged back and forth a viewport at a time until it gets built.
/// Returns false when it never appears (the caller shows nothing: the source is simply not drawn).
Future<bool> revealKey(ScrollController c, GlobalKey key, double fraction, {int tries = 14}) async {
  for (var i = 0; i < tries; i++) {
    final ctx = key.currentContext;
    if (ctx != null && ctx.mounted) {
      await Scrollable.ensureVisible(ctx, alignment: .3, duration: const Duration(milliseconds: 250), curve: Curves.easeOut);
      return true;
    }
    if (!c.hasClients) {
      await WidgetsBinding.instance.endOfFrame;
      continue;
    }
    final p = c.position;
    // 0, +1, -1, +2, -2 ... viewports around the estimate
    final step = ((i + 1) ~/ 2) * (i.isOdd ? 1 : -1) * p.viewportDimension * .8;
    c.jumpTo((fraction.clamp(0.0, 1.0) * p.maxScrollExtent + step).clamp(p.minScrollExtent, p.maxScrollExtent));
    await WidgetsBinding.instance.endOfFrame;
  }
  return key.currentContext != null;
}
