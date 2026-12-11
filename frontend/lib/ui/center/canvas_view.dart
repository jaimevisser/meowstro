import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/models.dart';
import '../../state/providers.dart';
import '../common/widgets.dart';
import '../theme.dart';
import 'chat_view.dart' show AttachmentImage;
import 'task_view.dart';

const _off = 50000.0; // world origin offset inside the large hit-test box
const _worldSize = 100000.0;

const _typeMeta = {
  'note': (Icons.sticky_note_2_outlined, 'Note'),
  'diagram': (Icons.account_tree_outlined, 'Diagram'),
  'file': (Icons.insert_drive_file_outlined, 'File'),
  'terminal': (Icons.terminal, 'Terminal'),
  'image': (Icons.image_outlined, 'Image'),
};

const _fields = {
  'note': ['title', 'text'],
  'diagram': ['title', 'mermaid'],
  'file': ['title', 'path', 'ref'],
  'terminal': ['agent_id', 'task_id'],
  'image': ['title', 'attachment_id'],
};

class CanvasView extends ConsumerStatefulWidget {
  final String projectId;
  const CanvasView(this.projectId, {super.key});
  @override
  ConsumerState<CanvasView> createState() => _CanvasViewState();
}

class _CanvasViewState extends ConsumerState<CanvasView> {
  Offset pan = const Offset(60, 60);
  double scale = 1;
  String? selected;
  bool linking = false;
  Size viewport = const Size(800, 600);
  double _startScale = 1;
  Offset _startPan = Offset.zero, _startFocal = Offset.zero;

  CanvasNotifier get ctl => ref.read(canvasProvider(widget.projectId).notifier);

  void _zoomAt(Offset focal, double factor) {
    final ns = (scale * factor).clamp(0.15, 3.0);
    final world = (focal - pan) / scale;
    setState(() {
      scale = ns;
      pan = focal - world * ns;
    });
  }

  void _fit(List<CanvasItem> items) {
    if (items.isEmpty) {
      setState(() {
        pan = const Offset(60, 60);
        scale = 1;
      });
      return;
    }
    final l = items.map((i) => i.x).reduce(math.min), t = items.map((i) => i.y).reduce(math.min);
    final r = items.map((i) => i.x + i.w).reduce(math.max), b = items.map((i) => i.y + i.h).reduce(math.max);
    final s = math.min((viewport.width - 80) / (r - l), (viewport.height - 80) / (b - t)).clamp(0.15, 1.5);
    setState(() {
      scale = s;
      pan = Offset((viewport.width - (r - l) * s) / 2 - l * s, (viewport.height - (b - t) * s) / 2 - t * s);
    });
  }

  Future<Json?> _editDialog(String type, Json data) async {
    final keys = _fields[type]!;
    final cs = {for (final k in keys) k: TextEditingController(text: '${data[k] ?? ''}')};
    final agents = ref.read(agentsProvider).value ?? const <Agent>[];
    final res = await showDialog<Json>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setS) => AlertDialog(
          title: Text('${_typeMeta[type]!.$2} card'),
          content: SizedBox(
            width: 460,
            child: Column(mainAxisSize: MainAxisSize.min, children: [
              for (final k in keys)
                Labeled(
                  k,
                  k == 'agent_id'
                      ? DropdownButtonFormField<String>(
                          initialValue: agents.any((a) => a.id == cs[k]!.text) ? cs[k]!.text : null,
                          items: [for (final a in agents) DropdownMenuItem(value: a.id, child: Text(a.name))],
                          onChanged: (v) => cs[k]!.text = v ?? '',
                        )
                      : TextField(controller: cs[k], minLines: k == 'text' || k == 'mermaid' ? 5 : 1, maxLines: k == 'text' || k == 'mermaid' ? 12 : 1, style: k == 'mermaid' ? mono : null),
                ),
              if (type == 'image') const Text('Attachment id from POST /attachments (upload UI is a later addition).', style: TextStyle(color: C.dim, fontSize: 11)),
            ]),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Cancel')),
            FilledButton(onPressed: () => Navigator.pop(ctx, {for (final k in keys) k: cs[k]!.text}), child: const Text('Save')),
          ],
        ),
      ),
    );
    for (final c in cs.values) {
      c.dispose();
    }
    return res;
  }

  Future<void> _add(String type) async {
    final data = type == 'terminal' ? <String, String>{} : await _editDialog(type, const {});
    if (data == null || !mounted) return;
    final c = (Offset(viewport.width / 2, viewport.height / 2) - pan) / scale;
    final (w, h) = switch (type) { 'terminal' => (420.0, 240.0), 'image' => (280.0, 200.0), 'diagram' => (320.0, 220.0), _ => (260.0, 170.0) };
    await guarded(context, () => ctl.add(type, c.dx - w / 2, c.dy - h / 2, data, w: w, h: h));
  }

  void _tapCard(CanvasItem it) {
    if (linking && selected != null && selected != it.id) {
      final from = selected!;
      setState(() => linking = false);
      guarded(context, () => ctl.connectItems(from, it.id));
      return;
    }
    if (HardwareKeyboard.instance.isShiftPressed && selected != null && selected != it.id) {
      guarded(context, () => ctl.connectItems(selected!, it.id));
      return;
    }
    setState(() => selected = it.id);
  }

  @override
  Widget build(BuildContext context) {
    final proj = ref.watch(projectsProvider).value?.where((p) => p.id == widget.projectId).firstOrNull;
    final cv = ref.watch(canvasProvider(widget.projectId));
    final data = cv.value ?? const CanvasData([], []);
    final sel = data.items.where((i) => i.id == selected).firstOrNull;

    return Column(children: [
      Container(
        height: 44,
        padding: const EdgeInsets.symmetric(horizontal: 12),
        decoration: const BoxDecoration(color: C.panel, border: Border(bottom: BorderSide(color: C.line))),
        child: Row(children: [
          const Icon(Icons.folder_outlined, size: 18, color: C.dim),
          const SizedBox(width: 6),
          Text(proj?.name ?? 'Project', style: const TextStyle(fontWeight: FontWeight.w600)),
          const SizedBox(width: 6),
          TinyIcon(Icons.settings, 'Project settings', () => ref.read(selectionProvider.notifier).go(AppView.projectSettings, id: widget.projectId)),
          const SizedBox(width: 12),
          Expanded(
            child: SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: Row(children: [
                for (final e in _typeMeta.entries)
                  Padding(padding: const EdgeInsets.only(right: 6), child: OutlinedButton.icon(onPressed: () => _add(e.key), icon: Icon(e.value.$1, size: 15), label: Text('+ ${e.value.$2}', style: const TextStyle(fontSize: 12)))),
                const SizedBox(width: 8),
                OutlinedButton.icon(
                    onPressed: sel == null ? null : () => setState(() => linking = !linking),
                    icon: Icon(Icons.link, size: 15, color: linking ? C.accent : null),
                    label: Text(linking ? 'Pick target…' : 'Link', style: const TextStyle(fontSize: 12))),
                const SizedBox(width: 6),
                OutlinedButton.icon(
                    onPressed: sel == null ? null : () => guarded(context, () async {
                          await ctl.remove(sel.id);
                          setState(() => selected = null);
                        }),
                    icon: const Icon(Icons.delete_outline, size: 15),
                    label: const Text('Delete', style: TextStyle(fontSize: 12))),
              ]),
            ),
          ),
          TinyIcon(Icons.remove, 'Zoom out', () => _zoomAt(Offset(viewport.width / 2, viewport.height / 2), 1 / 1.2)),
          Text('${(scale * 100).round()}%', style: const TextStyle(color: C.dim, fontSize: 11)),
          TinyIcon(Icons.add, 'Zoom in', () => _zoomAt(Offset(viewport.width / 2, viewport.height / 2), 1.2)),
          TextButton(onPressed: () => _fit(data.items), child: const Text('Fit')),
        ]),
      ),
      Expanded(
        child: LayoutBuilder(builder: (context, c) {
          viewport = Size(c.maxWidth, c.maxHeight);
          return ClipRect(
            child: Listener(
              onPointerSignal: (e) {
                if (e is PointerScrollEvent) {
                  final zoomKey = HardwareKeyboard.instance.isMetaPressed || HardwareKeyboard.instance.isControlPressed;
                  if (zoomKey) {
                    _zoomAt(e.localPosition, math.exp(-e.scrollDelta.dy / 300));
                  } else {
                    setState(() => pan -= e.scrollDelta);
                  }
                }
              },
              child: Stack(children: [
                Positioned.fill(
                  child: GestureDetector(
                    onTap: () => setState(() {
                      selected = null;
                      linking = false;
                    }),
                    onScaleStart: (d) {
                      _startScale = scale;
                      _startPan = pan;
                      _startFocal = d.localFocalPoint;
                    },
                    onScaleUpdate: (d) {
                      final ns = (_startScale * d.scale).clamp(0.15, 3.0);
                      final world = (_startFocal - _startPan) / _startScale;
                      setState(() {
                        scale = ns;
                        pan = d.localFocalPoint - world * ns;
                      });
                    },
                    child: CustomPaint(painter: _DotsPainter(pan, scale), child: const SizedBox.expand()),
                  ),
                ),
                if (cv.isLoading && !cv.hasValue) const Center(child: CircularProgressIndicator(strokeWidth: 2)),
                if (cv.hasError) Center(child: Text('${cv.error}', style: const TextStyle(color: C.bad))),
                Positioned.fill(
                  child: OverflowBox(
                    alignment: Alignment.topLeft,
                    minWidth: _worldSize,
                    maxWidth: _worldSize,
                    minHeight: _worldSize,
                    maxHeight: _worldSize,
                    child: Transform(
                      alignment: Alignment.topLeft,
                      transform: Matrix4.identity()
                        ..translateByDouble(pan.dx - _off * scale, pan.dy - _off * scale, 0, 1)
                        ..scaleByDouble(scale, scale, 1, 1),
                      child: Stack(clipBehavior: Clip.none, children: [
                        IgnorePointer(child: CustomPaint(size: const Size(_worldSize, _worldSize), painter: _EdgePainter(data, selected))),
                        for (final it in data.items)
                          Positioned(
                            key: ValueKey(it.id),
                            left: it.x + _off,
                            top: it.y + _off,
                            width: it.w,
                            height: it.h,
                            child: _Card(
                              item: it,
                              selected: it.id == selected,
                              scale: scale,
                              onTap: () => _tapCard(it),
                              onData: (patch) async {
                                final cur = ref.read(canvasProvider(widget.projectId)).value?.items.where((i) => i.id == it.id).firstOrNull ?? it;
                                final n = cur.copyWith(data: {...cur.data, ...patch});
                                ctl.updateLocal(n);
                                await ctl.persist(n);
                              },
                              onEdit: () async {
                                final d = await _editDialog(it.type, it.data);
                                if (d != null) {
                                  final n = it.copyWith(data: {...it.data, ...d});
                                  ctl.updateLocal(n);
                                  await ctl.persist(n);
                                }
                              },
                              onMove: (dx, dy) {
                                ctl.dragging = true;
                                final cur = ref.read(canvasProvider(widget.projectId)).value?.items.firstWhere((i) => i.id == it.id, orElse: () => it) ?? it;
                                ctl.updateLocal(cur.copyWith(x: cur.x + dx, y: cur.y + dy));
                              },
                              onResize: (dx, dy) {
                                ctl.dragging = true;
                                final cur = ref.read(canvasProvider(widget.projectId)).value?.items.firstWhere((i) => i.id == it.id, orElse: () => it) ?? it;
                                ctl.updateLocal(cur.copyWith(w: math.max(140, cur.w + dx), h: math.max(90, cur.h + dy)));
                              },
                              onDragEnd: () async {
                                ctl.dragging = false;
                                final cur = ref.read(canvasProvider(widget.projectId)).value?.items.where((i) => i.id == it.id).firstOrNull;
                                if (cur != null) {
                                  // snap to 8px grid
                                  final snapped = cur.copyWith(x: (cur.x / 8).round() * 8.0, y: (cur.y / 8).round() * 8.0);
                                  ctl.updateLocal(snapped);
                                  await ctl.persist(snapped);
                                }
                              },
                            ),
                          ),
                      ]),
                    ),
                  ),
                ),
                Positioned(right: 12, bottom: 12, child: _Minimap(data.items, pan, scale, viewport, (p) => setState(() => pan = p))),
              ]),
            ),
          );
        }),
      ),
    ]);
  }
}

class _DotsPainter extends CustomPainter {
  final Offset pan;
  final double scale;
  _DotsPainter(this.pan, this.scale);
  @override
  void paint(Canvas canvas, Size size) {
    canvas.drawRect(Offset.zero & size, Paint()..color = C.bg);
    final step = 24 * scale;
    if (step < 6) return;
    final p = Paint()..color = const Color(0xFF2A2F38);
    for (var x = pan.dx % step; x < size.width; x += step) {
      for (var y = pan.dy % step; y < size.height; y += step) {
        canvas.drawCircle(Offset(x, y), 1, p);
      }
    }
  }

  @override
  bool shouldRepaint(_DotsPainter o) => o.pan != pan || o.scale != scale;
}

Offset _edgePoint(Rect r, Offset toward) {
  final c = r.center;
  final d = toward - c;
  if (d == Offset.zero) return c;
  final sx = d.dx == 0 ? double.infinity : (r.width / 2) / d.dx.abs();
  final sy = d.dy == 0 ? double.infinity : (r.height / 2) / d.dy.abs();
  return c + d * math.min(sx, sy);
}

class _EdgePainter extends CustomPainter {
  final CanvasData data;
  final String? selected;
  _EdgePainter(this.data, this.selected);
  @override
  void paint(Canvas canvas, Size size) {
    final byId = {for (final i in data.items) i.id: i};
    for (final e in data.edges) {
      final a = byId[e.from], b = byId[e.to];
      if (a == null || b == null) continue;
      final ra = Rect.fromLTWH(a.x + _off, a.y + _off, a.w, a.h), rb = Rect.fromLTWH(b.x + _off, b.y + _off, b.w, b.h);
      final p1 = _edgePoint(ra, rb.center), p2 = _edgePoint(rb, ra.center);
      final hot = e.from == selected || e.to == selected;
      final paint = Paint()
        ..color = hot ? C.accent : const Color(0xFF5A6272)
        ..strokeWidth = 2
        ..style = PaintingStyle.stroke;
      canvas.drawLine(p1, p2, paint);
      final ang = math.atan2(p2.dy - p1.dy, p2.dx - p1.dx);
      final arrow = Path()
        ..moveTo(p2.dx, p2.dy)
        ..lineTo(p2.dx - 10 * math.cos(ang - .4), p2.dy - 10 * math.sin(ang - .4))
        ..lineTo(p2.dx - 10 * math.cos(ang + .4), p2.dy - 10 * math.sin(ang + .4))
        ..close();
      canvas.drawPath(arrow, paint..style = PaintingStyle.fill);
      if (e.label.isNotEmpty) {
        final tp = TextPainter(text: TextSpan(text: e.label, style: const TextStyle(color: C.dim, fontSize: 11)), textDirection: TextDirection.ltr)..layout();
        tp.paint(canvas, (p1 + p2) / 2 - Offset(tp.width / 2, tp.height / 2));
      }
    }
  }

  @override
  bool shouldRepaint(_EdgePainter o) => true;
}

class _Card extends StatelessWidget {
  final CanvasItem item;
  final bool selected;
  final double scale;
  final VoidCallback onTap, onEdit, onDragEnd;
  final void Function(double, double) onMove, onResize;
  final void Function(Json) onData;
  const _Card({required this.item, required this.selected, required this.scale, required this.onTap, required this.onEdit, required this.onData, required this.onMove, required this.onResize, required this.onDragEnd});

  @override
  Widget build(BuildContext context) {
    final meta = _typeMeta[item.type] ?? _typeMeta['note']!;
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
        body = TerminalCardBody(d, itemId: item.id);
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
                            ),
                    ),
                    InkWell(onTap: onEdit, child: const Padding(padding: EdgeInsets.all(4), child: Icon(Icons.edit_outlined, size: 13, color: C.dim))),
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

class _Minimap extends StatelessWidget {
  final List<CanvasItem> items;
  final Offset pan;
  final double scale;
  final Size viewport;
  final void Function(Offset) onPan;
  const _Minimap(this.items, this.pan, this.scale, this.viewport, this.onPan);
  @override
  Widget build(BuildContext context) {
    if (items.isEmpty) return const SizedBox.shrink();
    return Container(
      width: 160,
      height: 100,
      decoration: BoxDecoration(color: C.panel.withValues(alpha: .9), border: Border.all(color: C.line), borderRadius: BorderRadius.circular(8)),
      child: CustomPaint(painter: _MiniPainter(items, pan, scale, viewport)),
    );
  }
}

class _MiniPainter extends CustomPainter {
  final List<CanvasItem> items;
  final Offset pan;
  final double scale;
  final Size vp;
  _MiniPainter(this.items, this.pan, this.scale, this.vp);
  @override
  void paint(Canvas canvas, Size size) {
    var l = items.map((i) => i.x).reduce(math.min), t = items.map((i) => i.y).reduce(math.min);
    var r = items.map((i) => i.x + i.w).reduce(math.max), b = items.map((i) => i.y + i.h).reduce(math.max);
    final vl = -pan.dx / scale, vt = -pan.dy / scale;
    l = math.min(l, vl);
    t = math.min(t, vt);
    r = math.max(r, vl + vp.width / scale);
    b = math.max(b, vt + vp.height / scale);
    final s = math.min((size.width - 8) / (r - l), (size.height - 8) / (b - t));
    Offset m(double x, double y) => Offset(4 + (x - l) * s, 4 + (y - t) * s);
    final p = Paint()..color = const Color(0xFF3A4150);
    for (final i in items) {
      canvas.drawRect(Rect.fromPoints(m(i.x, i.y), m(i.x + i.w, i.y + i.h)), p);
    }
    canvas.drawRect(Rect.fromPoints(m(vl, vt), m(vl + vp.width / scale, vt + vp.height / scale)),
        Paint()
          ..color = C.accent
          ..style = PaintingStyle.stroke);
  }

  @override
  bool shouldRepaint(_MiniPainter o) => true;
}

/// Text that turns into an editor when clicked (like a Miro board) and saves when it loses focus.
/// Enter saves single-line text, Escape cancels.
class _InlineText extends StatefulWidget {
  final String value, hint;
  final bool multiline;
  final TextStyle style;
  final EdgeInsets padding;
  final VoidCallback onActivate;
  final void Function(String) onSave;
  const _InlineText({super.key, required this.value, required this.hint, required this.style, required this.onActivate, required this.onSave, this.multiline = false, this.padding = EdgeInsets.zero});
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
        textAlignVertical: widget.multiline ? TextAlignVertical.top : TextAlignVertical.center,
        decoration: const InputDecoration(isCollapsed: true, border: InputBorder.none, enabledBorder: InputBorder.none, focusedBorder: InputBorder.none, filled: false, contentPadding: EdgeInsets.zero),
        onSubmitted: widget.multiline ? null : (_) => _focus.unfocus(),
      ),
    );
    return Padding(padding: widget.padding, child: field);
  }
}
