import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/models.dart';
import '../../state/providers.dart';
import '../common/widgets.dart';
import '../theme.dart';
import 'canvas_card.dart';
import 'canvas_paint.dart';


const _worldSize = 100000.0;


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
          title: Text('${canvasTypeMeta[type]!.$2} card'),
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
                for (final e in canvasTypeMeta.entries)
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
                    // A scrollable under the cursor (terminal scrollback, a long note) claims the wheel first via the
                    // pointer-signal arbiter; only an unclaimed wheel pans the canvas.
                    GestureBinding.instance.pointerSignalResolver.register(e, (_) => setState(() => pan -= e.scrollDelta));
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
                    child: CustomPaint(painter: DotsPainter(pan, scale), child: const SizedBox.expand()),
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
                        ..translateByDouble(pan.dx - canvasOff * scale, pan.dy - canvasOff * scale, 0, 1)
                        ..scaleByDouble(scale, scale, 1, 1),
                      child: Stack(clipBehavior: Clip.none, children: [
                        IgnorePointer(child: CustomPaint(size: const Size(_worldSize, _worldSize), painter: EdgePainter(data, selected))),
                        for (final it in data.items)
                          Positioned(
                            key: ValueKey(it.id),
                            left: it.x + canvasOff,
                            top: it.y + canvasOff,
                            width: it.w,
                            height: it.h,
                            child: CanvasCard(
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
                Positioned(right: 12, bottom: 12, child: CanvasMinimap(data.items, pan, scale, viewport, (p) => setState(() => pan = p))),
              ]),
            ),
          );
        }),
      ),
    ]);
  }
}

