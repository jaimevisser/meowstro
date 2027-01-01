import 'dart:async';

import 'package:flutter/rendering.dart' show SelectedContent;
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

/// Makes the text of [child] selectable and offers "Queue this selection" for what is selected: as an item in the
/// selection's context menu (right click, long press) and as a chip floating under the content (an overlay, no layout) while a selection exists.
/// [onQueue] gets the selection exactly as selected: not trimmed, not rewritten.
/// The child must not contain selectable widgets of its own (`MarkdownText(selectable: false)`, plain `Text`).
class QueueableSelection extends StatefulWidget {
  final Widget child;
  final void Function(String selection) onQueue;

  /// false keeps the selection's own context menu away, for a parent that owns right-click (the feed card menu);
  /// the chip under the content is then the way to queue a selection.
  final bool contextMenu;
  const QueueableSelection({
    super.key,
    required this.child,
    required this.onQueue,
    this.contextMenu = true,
  });
  @override
  State<QueueableSelection> createState() => _QueueableSelectionState();
}

class _QueueableSelectionState extends State<QueueableSelection> {
  String _sel = '';
  // true between pressing the chip and releasing it: a click outside the text clears the selection, which must
  // not take the chip away before its tap lands
  bool _pressing = false;

  void _changed(SelectedContent? c) {
    final t = c?.plainText ?? '';
    if (t.isEmpty && _pressing) return;
    if (t == _sel) return;
    setState(() => _sel = t);
    if (t.isNotEmpty && !_portal.isShowing) {
      _portal.show();
    } else if (t.isEmpty && _portal.isShowing) {
      _portal.hide();
    }
  }

  void _queue(String text) {
    if (text.isNotEmpty) widget.onQueue(text);
  }

  final _portal = OverlayPortalController();

  @override
  Widget build(BuildContext context) {
    // The chip floats in the window's Overlay, pinned bottom right (never part of the layout, always on screen),
    // and the tree around the SelectionArea has the same shape whether or not a selection exists: showing the chip
    // cannot move the text or rebuild the SelectionArea, so the selection survives.
    return OverlayPortal(
      controller: _portal,
      overlayChildBuilder: (ctx) => Align(
        alignment: Alignment.bottomRight,
        child: Listener(
          onPointerDown: (_) => _pressing = true,
          onPointerUp: (_) => scheduleMicrotask(() => _pressing = false),
          onPointerCancel: (_) => _pressing = false,
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: ActionChip(
              key: const ValueKey('queue-selection'),
              avatar: const Icon(Icons.playlist_add, size: 16, color: C.accent),
              label: const Text(
                'Queue this selection',
                style: TextStyle(fontSize: 12),
              ),
              visualDensity: VisualDensity.compact,
              onPressed: () => _queue(_sel),
            ),
          ),
        ),
      ),
      child: SelectionArea(
        onSelectionChanged: _changed,
        contextMenuBuilder: (ctx, state) {
          if (!widget.contextMenu) return const SizedBox.shrink();
          final items = [...state.contextMenuButtonItems];
          if (_sel.isNotEmpty) {
            items.add(
              ContextMenuButtonItem(
                label: 'Queue this selection',
                onPressed: () {
                  final t = _sel;
                  state.hideToolbar();
                  _queue(t);
                },
              ),
            );
          }
          return AdaptiveTextSelectionToolbar.buttonItems(
            anchors: state.contextMenuAnchors,
            buttonItems: items,
          );
        },
        child: widget.child,
      ),
    );
  }
}
