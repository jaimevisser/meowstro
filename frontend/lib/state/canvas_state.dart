import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';

// ---- canvas ------------------------------------------------------------

class CanvasNotifier extends AsyncNotifier<CanvasData> {
  CanvasNotifier(this.projectId);
  final String projectId;
  StreamSubscription<ApiEvent>? _sub;
  bool dragging = false;

  @override
  Future<CanvasData> build() async {
    final api = ref.watch(apiProvider);
    _sub = ref.watch(eventBusProvider).stream.listen((e) async {
      if (e.type == 'canvas.changed' && (e.projectId == projectId || e.projectId.isEmpty) && !dragging) {
        try {
          state = AsyncData(await ref.read(apiProvider).canvas(projectId));
        } catch (_) {}
      }
    });
    ref.onDispose(() => _sub?.cancel());
    return api.canvas(projectId);
  }

  CanvasData get _cur => state.value ?? const CanvasData([], []);

  void updateLocal(CanvasItem it) =>
      state = AsyncData(CanvasData([for (final i in _cur.items) i.id == it.id ? it : i], _cur.edges));

  Future<void> persist(CanvasItem it) async {
    try {
      await ref.read(apiProvider).patchCanvasItem(it.id, {'x': it.x, 'y': it.y, 'w': it.w, 'h': it.h, 'data': it.data});
    } catch (_) {}
  }

  Future<CanvasItem> add(String type, double x, double y, Json data, {double w = 260, double h = 170}) async {
    final it = await ref.read(apiProvider).addCanvasItem(projectId, {'type': type, 'x': x, 'y': y, 'w': w, 'h': h, 'data': data});
    state = AsyncData(CanvasData([..._cur.items, it], _cur.edges));
    return it;
  }

  Future<void> remove(String id) async {
    await ref.read(apiProvider).deleteCanvasItem(id);
    state = AsyncData(CanvasData(_cur.items.where((i) => i.id != id).toList(), _cur.edges.where((e) => e.from != id && e.to != id).toList()));
  }

  Future<void> connectItems(String a, String b) async {
    final e = await ref.read(apiProvider).addCanvasEdge(projectId, {'from_item': a, 'to_item': b, 'label': ''});
    state = AsyncData(CanvasData(_cur.items, [..._cur.edges, e]));
  }

  Future<void> removeEdge(String id) async {
    await ref.read(apiProvider).deleteCanvasEdge(id);
    state = AsyncData(CanvasData(_cur.items, _cur.edges.where((e) => e.id != id).toList()));
  }
}

final canvasProvider = AsyncNotifierProvider.family<CanvasNotifier, CanvasData, String>(CanvasNotifier.new);
