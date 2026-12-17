import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

/// Three-pane layout: fixed-ish left, flexible center, optional right, with drag handles.
class SplitPane extends StatefulWidget {
  final Widget left, center;
  final Widget? right;
  const SplitPane({super.key, required this.left, required this.center, this.right});
  @override
  State<SplitPane> createState() => _SplitPaneState();
}

class _SplitPaneState extends State<SplitPane> {
  double leftW = 280, rightW = 400;

  Widget _handle(void Function(double) onDrag) => MouseRegion(
        cursor: SystemMouseCursors.resizeColumn,
        child: GestureDetector(
          behavior: HitTestBehavior.translucent,
          onHorizontalDragUpdate: (d) => setState(() => onDrag(d.delta.dx)),
          child: Container(width: 5, color: C.line),
        ),
      );

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(builder: (context, c) {
      final maxW = c.maxWidth;
      final l = leftW.clamp(200.0, maxW * 0.4);
      final r = rightW.clamp(260.0, maxW * 0.5);
      return Row(children: [
        SizedBox(width: l, child: widget.left),
        _handle((dx) => leftW = (leftW + dx).clamp(200.0, 520.0)),
        Expanded(child: widget.center),
        if (widget.right != null) ...[
          _handle((dx) => rightW = (rightW - dx).clamp(260.0, 800.0)),
          SizedBox(width: r, child: widget.right),
        ],
      ]);
    });
  }
}
