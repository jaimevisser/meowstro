import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

class LeftRow extends StatefulWidget {
  final Widget leading;
  final String title, sub;
  final String? status;
  final int tasksRunning, contextTokens, contextWindow;
  final bool compacting;
  /// A Purrvisor's busy kittens (pink dot when nothing else applies).
  final List<String> activeKittens;
  final bool selected;
  final VoidCallback onTap;
  /// Pins (or unpins) the row as the left pane's filter.
  final VoidCallback? onDoubleTap;
  /// This row is the pinned filter: a filter icon follows the title.
  final bool pinned;
  /// Opens the row's menu at a global position (secondary tap or long-press).
  final void Function(Offset at)? onMenu;
  final Widget? trailing;
  final bool indent; // a kitten grouped under its parent
  final String tooltip;
  /// Greyed out (a cat whose owner node is offline).
  final bool dim;
  const LeftRow({super.key, required this.leading, required this.title, required this.sub, this.status, this.tasksRunning = 0, this.contextTokens = 0, this.contextWindow = 0, this.activeKittens = const [], this.compacting = false, required this.selected, required this.onTap, this.onDoubleTap, this.pinned = false, this.onMenu, this.trailing, this.indent = false, this.tooltip = '', this.dim = false});
  @override
  State<LeftRow> createState() => _RowState();
}

class _RowState extends State<LeftRow> {
  bool hover = false;
  @override
  Widget build(BuildContext context) {
    final row = widget.dim ? Opacity(opacity: .45, child: _row()) : _row();
    return widget.tooltip.isEmpty ? row : Tooltip(message: widget.tooltip, waitDuration: const Duration(milliseconds: 600), child: row);
  }

  Widget _row() => MouseRegion(
        onEnter: (_) => setState(() => hover = true),
        onExit: (_) => setState(() => hover = false),
        child: GestureDetector(
          onSecondaryTapUp: widget.onMenu == null ? null : (d) => widget.onMenu!(d.globalPosition),
          onLongPressStart: widget.onMenu == null ? null : (d) => widget.onMenu!(d.globalPosition),
          child: InkWell(
            onTap: widget.onTap,
            onDoubleTap: widget.onDoubleTap,
            child: Container(
              padding: const EdgeInsets.fromLTRB(9, 6, 8, 6),
              decoration: BoxDecoration(
                color: widget.selected || hover ? C.panel2 : null,
                // a kitten under its parent keeps the avatar edge of the other rows; a faint guide in the border slot marks the group
                border: Border(left: BorderSide(color: widget.selected ? C.accent : (widget.indent ? C.line : Colors.transparent), width: 3)),
              ),
              child: Row(children: [
                SizedBox(width: 28, child: Center(child: widget.leading)),
                const SizedBox(width: 8),
                Expanded(
                    child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Row(children: [
                    Flexible(child: Text(widget.title, style: const TextStyle(fontSize: 13), overflow: TextOverflow.ellipsis)),
                    if (widget.pinned) const Padding(padding: EdgeInsets.only(left: 4), child: Icon(Icons.filter_alt, key: ValueKey('pinned-filter'), size: 13, color: C.accent)),
                  ]),
                  if (widget.sub.isNotEmpty) Text(widget.sub, style: const TextStyle(color: C.dim, fontSize: 11), overflow: TextOverflow.ellipsis),
                ])),
                if (widget.trailing != null) Padding(padding: const EdgeInsets.only(left: 4), child: widget.trailing),
                if (widget.status != null) Padding(padding: const EdgeInsets.only(left: 4), child: StatusDot(widget.status!, tasksRunning: widget.tasksRunning, contextTokens: widget.contextTokens, contextWindow: widget.contextWindow, activeKittens: widget.activeKittens, compacting: widget.compacting)),
              ]),
            ),
          ),
        ),
      );
}
