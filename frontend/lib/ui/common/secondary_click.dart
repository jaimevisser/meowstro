import 'package:flutter/gestures.dart' show kSecondaryMouseButton;
import 'package:material_ui/material_ui.dart';

/// Calls [onClick] with the global position after a right mouse click on [child]. It listens to raw pointer events
/// instead of joining the gesture arena, so it still fires over text that a `SelectionArea` handles itself.
class SecondaryClick extends StatefulWidget {
  final void Function(Offset globalPosition) onClick;
  final Widget child;
  const SecondaryClick({super.key, required this.onClick, required this.child});
  @override
  State<SecondaryClick> createState() => _SecondaryClickState();
}

class _SecondaryClickState extends State<SecondaryClick> {
  int? _pointer;

  @override
  Widget build(BuildContext context) => Listener(
        onPointerDown: (e) => _pointer = e.buttons == kSecondaryMouseButton ? e.pointer : null,
        onPointerUp: (e) {
          if (_pointer == e.pointer) widget.onClick(e.position);
          _pointer = null;
        },
        onPointerCancel: (_) => _pointer = null,
        child: widget.child,
      );
}
