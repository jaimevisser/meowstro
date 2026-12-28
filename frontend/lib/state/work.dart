import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';

/// A Purrvisor's work queue. Fetched once; `work.updated` carries the whole queue and replaces it ([applyEvent]).
class WorkQueueNotifier extends AsyncNotifier<WorkQueue> {
  WorkQueueNotifier(this.agentId);
  final String agentId;

  int _events = 0; // counts `work.updated` events applied
  WorkQueue? _latest; // the queue of the newest event

  @override
  Future<WorkQueue> build() async {
    final seen = _events;
    final fetched = await ref.watch(apiProvider).workQueue(agentId);
    // an event that arrived after this request started is newer than the answer: it wins
    if (_events != seen && _latest != null) return _latest!;
    return fetched;
  }

  /// Replaces the cached queue with the payload of a `work.updated` event.
  void applyEvent(Json payload) {
    if (payload.isEmpty) return;
    _latest = WorkQueue.fromJson({...payload, 'agent_id': agentId});
    _events++;
    state = AsyncData(_latest!);
  }

  /// Puts one fresh item (e.g. the answer of a call) into the cached queue.
  void applyItem(WorkItem item) {
    final q = state.value;
    if (q == null) return;
    state = AsyncData(WorkQueue(agentId: q.agentId, paused: q.paused, hold: q.hold, items: [for (final i in q.items) i.id == item.id ? item : i], finished: q.finished));
  }

  /// Shows the new order of the open queued items at once; the server's event confirms (or corrects) it.
  Future<void> reorder(List<String> queuedIds) async {
    final q = state.value;
    if (q != null) {
      final byId = {for (final i in q.items) i.id: i};
      final moved = [for (final id in queuedIds) if (byId[id] != null) byId[id]!];
      final rest = [for (final i in q.items) if (!queuedIds.contains(i.id)) i];
      final active = rest.where((i) => i.state == 'active').toList();
      final others = rest.where((i) => i.state != 'active').toList();
      state = AsyncData(WorkQueue(agentId: q.agentId, paused: q.paused, hold: q.hold, items: [...active, ...moved, ...others], finished: q.finished));
    }
    try {
      await ref.read(apiProvider).reorderWork(agentId, queuedIds);
    } catch (_) {
      ref.invalidateSelf();
      rethrow;
    }
  }
}

final workQueueProvider = AsyncNotifierProvider.family<WorkQueueNotifier, WorkQueue, String>(WorkQueueNotifier.new);
