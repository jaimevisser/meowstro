import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';

/// A Purrvisor's work queue. Fetched once; `work.updated` carries the whole queue and replaces it ([applyEvent]).
class WorkQueueNotifier extends AsyncNotifier<WorkQueue> {
  WorkQueueNotifier(this.agentId);
  final String agentId;

  @override
  Future<WorkQueue> build() => ref.watch(apiProvider).workQueue(agentId);

  /// Replaces the cached queue with the payload of a `work.updated` event.
  void applyEvent(Json payload) {
    if (payload.isEmpty) return;
    state = AsyncData(WorkQueue.fromJson({...payload, 'agent_id': agentId}));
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
      state = AsyncData(WorkQueue(agentId: q.agentId, paused: q.paused, items: [...active, ...moved, ...others], finished: q.finished));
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
