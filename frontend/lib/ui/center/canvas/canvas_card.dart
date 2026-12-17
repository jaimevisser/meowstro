import 'dart:math' as math;

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/center/chat/chat_view.dart' show AttachmentImage;
import 'package:meowstro/ui/center/tasks/task_view.dart';

const canvasTypeMeta = {
  'note': (Icons.sticky_note_2_outlined, 'Note'),
  'diagram': (Icons.account_tree_outlined, 'Diagram'),
  'file': (Icons.insert_drive_file_outlined, 'File'),
  'terminal': (Icons.terminal, 'Terminal'),
  'image': (Icons.image_outlined, 'Image'),
};


/// A scrollable note declines wheel offsets while ctrl/cmd is held, so the wheel bubbles up to the canvas and zooms.
/// Plain wheel still scrolls the note.
class NoteWheelPhysics extends ScrollPhysics {
  const NoteWheelPhysics({super.parent = const ClampingScrollPhysics()});
  @override
  NoteWheelPhysics applyTo(ScrollPhysics? ancestor) => NoteWheelPhysics(parent: buildParent(ancestor));
  @override
  bool shouldAcceptUserOffset(ScrollMetrics position) {
    final zoomKey = HardwareKeyboard.instance.isMetaPressed || HardwareKeyboard.instance.isControlPressed;
    return !zoomKey && super.shouldAcceptUserOffset(position);
  }
}

class CanvasCard extends StatelessWidget {
  final CanvasItem item;
  final bool selected;
  final double scale;
  final VoidCallback onTap, onEdit, onDragEnd;
  final void Function(double, double) onMove, onResize;
  final void Function(Json) onData;
  /// Secondary (right) click on the card, with its global position for the context menu.
  final void Function(Offset at) onSecondaryTap;
  /// A note that was just created opens with its title in edit mode and selected, so typing replaces "New note".
  final bool autoEditTitle;
  const CanvasCard({super.key, this.autoEditTitle = false, required this.item, required this.selected, required this.scale, required this.onTap, required this.onEdit, required this.onData, required this.onMove, required this.onResize, required this.onDragEnd, required this.onSecondaryTap});

  @override
  Widget build(BuildContext context) {
    final meta = canvasTypeMeta[item.type] ?? canvasTypeMeta['note']!;
    final d = item.data;
    final title = (d['title'] ?? (item.type == 'terminal' ? 'Terminal' : meta.$2)).toString();
    Widget body;
    switch (item.type) {
      case 'diagram':
        body = SingleChildScrollView(
          padding: const EdgeInsets.all(8),
          child: Container(
            padding: const EdgeInsets.all(8),
            decoration: BoxDecoration(color: C.code, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(6)),
            child: SelectableText((d['mermaid'] ?? '').toString(), style: mono.copyWith(fontSize: 11, color: C.dim)),
          ),
        );
      case 'file':
        body = Padding(
          padding: const EdgeInsets.all(10),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text((d['path'] ?? '').toString(), style: mono),
            if ('${d['ref'] ?? ''}'.isNotEmpty) Text('@ ${d['ref']}', style: const TextStyle(color: C.dim, fontSize: 11)),
          ]),
        );
      case 'terminal':
        body = TerminalCardBody(d, itemId: item.id, onActivate: onTap);
      case 'image':
        body = Center(child: AttachmentImage((d['attachment_id'] ?? '').toString()));
      default:
        body = _InlineText(
          key: ValueKey('${item.id}-text'),
          value: (d['text'] ?? '').toString(),
          hint: 'Click to write…',
          multiline: true,
          style: const TextStyle(fontSize: 12.5, height: 1.4),
          padding: const EdgeInsets.all(10),
          onActivate: onTap,
          onSave: (v) => onData({'text': v}),
        );
    }
    return GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTap: onTap,
      onSecondaryTapUp: (d) => onSecondaryTap(d.globalPosition),
      onDoubleTap: item.type == 'terminal' || item.type == 'note' ? null : onEdit,
      child: Container(
        decoration: BoxDecoration(
          color: C.panel,
          border: Border.all(color: selected ? C.accent : C.line, width: selected ? 1.5 : 1),
          borderRadius: BorderRadius.circular(10),
          boxShadow: const [BoxShadow(color: Color(0x59000000), blurRadius: 18, offset: Offset(0, 6))],
        ),
        clipBehavior: Clip.antiAlias,
        child: Stack(children: [
          Column(children: [
            GestureDetector(
              onPanUpdate: (u) => onMove(u.delta.dx, u.delta.dy),
              onPanEnd: (_) => onDragEnd(),
              onPanCancel: onDragEnd,
              child: MouseRegion(
                cursor: SystemMouseCursors.move,
                child: Container(
                  height: 28,
                  padding: const EdgeInsets.only(left: 10, right: 2),
                  color: C.panel2,
                  child: Row(children: [
                    Icon(meta.$1, size: 13, color: C.dim),
                    const SizedBox(width: 6),
                    Expanded(
                      child: item.type == 'terminal'
                          ? Text(title, style: const TextStyle(fontSize: 11, color: C.dim), overflow: TextOverflow.ellipsis)
                          : _InlineText(
                              key: ValueKey('${item.id}-title'),
                              value: (d['title'] ?? '').toString(),
                              hint: meta.$2,
                              style: const TextStyle(fontSize: 11, color: C.dim),
                              onActivate: onTap,
                              onSave: (v) => onData({'title': v}),
                              autoStart: autoEditTitle,
                            ),
                    ),
                    // notes edit in place, so they have no pencil
                    if (item.type != 'note') InkWell(onTap: onEdit, child: const Padding(padding: EdgeInsets.all(4), child: Icon(Icons.edit_outlined, size: 13, color: C.dim))),
                  ]),
                ),
              ),
            ),
            Expanded(child: body),
          ]),
          Positioned(
            right: 0,
            bottom: 0,
            child: GestureDetector(
              onPanUpdate: (u) => onResize(u.delta.dx, u.delta.dy),
              onPanEnd: (_) => onDragEnd(),
              child: const MouseRegion(cursor: SystemMouseCursors.resizeDownRight, child: SizedBox(width: 18, height: 18, child: Icon(Icons.south_east, size: 12, color: C.dim))),
            ),
          ),
        ]),
      ),
    );
  }
}


/// Text that turns into an editor when clicked (like a Miro board) and saves when it loses focus.
/// Enter saves single-line text, Escape cancels.
class _InlineText extends StatefulWidget {
  final String value, hint;
  final bool multiline, autoStart; // autoStart: open in edit mode with the text selected
  final TextStyle style;
  final EdgeInsets padding;
  final VoidCallback onActivate;
  final void Function(String) onSave;
  const _InlineText({super.key, required this.value, required this.hint, required this.style, required this.onActivate, required this.onSave, this.multiline = false, this.padding = EdgeInsets.zero, this.autoStart = false});
  @override
  State<_InlineText> createState() => _InlineTextState();
}

class _InlineTextState extends State<_InlineText> {
  final _ctl = TextEditingController();
  final _focus = FocusNode();
  bool _editing = false, _cancel = false;

  @override
  void initState() {
    super.initState();
    _focus.addListener(() {
      if (!_focus.hasFocus && _editing) _finish();
    });
    if (widget.autoStart) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        _start();
        _ctl.selection = TextSelection(baseOffset: 0, extentOffset: _ctl.text.length);
      });
    }
  }

  @override
  void dispose() {
    _ctl.dispose();
    _focus.dispose();
    super.dispose();
  }

  void _start() {
    widget.onActivate();
    _ctl.text = widget.value;
    _ctl.selection = TextSelection.collapsed(offset: _ctl.text.length);
    _cancel = false;
    setState(() => _editing = true);
    WidgetsBinding.instance.addPostFrameCallback((_) => _focus.requestFocus());
  }

  void _finish() {
    final v = _ctl.text;
    setState(() => _editing = false);
    if (!_cancel && v != widget.value) widget.onSave(v);
  }

  @override
  Widget build(BuildContext context) {
    final style = widget.style;
    if (!_editing) {
      final empty = widget.value.isEmpty;
      final text = Text(empty ? widget.hint : widget.value, style: empty ? style.copyWith(color: C.dim.withValues(alpha: .6), fontStyle: FontStyle.italic) : style, overflow: widget.multiline ? null : TextOverflow.ellipsis, maxLines: widget.multiline ? null : 1);
      if (!widget.multiline) return GestureDetector(behavior: HitTestBehavior.opaque, onTap: _start, child: Align(alignment: Alignment.centerLeft, child: text));
      return LayoutBuilder(
        builder: (context, c) => GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTap: _start,
          child: SingleChildScrollView(
            physics: const NoteWheelPhysics(),
            padding: widget.padding,
            child: ConstrainedBox(constraints: BoxConstraints(minHeight: math.max(0, c.maxHeight - widget.padding.vertical), minWidth: double.infinity), child: Align(alignment: Alignment.topLeft, child: text)),
          ),
        ),
      );
    }
    final field = Focus(
      onKeyEvent: (_, e) {
        if (e is KeyDownEvent && e.logicalKey == LogicalKeyboardKey.escape) {
          _cancel = true;
          _focus.unfocus();
          return KeyEventResult.handled;
        }
        return KeyEventResult.ignored;
      },
      child: TextField(
        controller: _ctl,
        focusNode: _focus,
        autofocus: true,
        style: style.copyWith(color: widget.multiline ? C.text : C.text),
        cursorColor: C.accent,
        maxLines: widget.multiline ? null : 1,
        expands: widget.multiline,
        scrollPhysics: const NoteWheelPhysics(),
        textAlignVertical: widget.multiline ? TextAlignVertical.top : TextAlignVertical.center,
        decoration: const InputDecoration(isCollapsed: true, border: InputBorder.none, enabledBorder: InputBorder.none, focusedBorder: InputBorder.none, filled: false, contentPadding: EdgeInsets.zero),
        onSubmitted: widget.multiline ? null : (_) => _focus.unfocus(),
      ),
    );
    return Padding(padding: widget.padding, child: field);
  }
}

