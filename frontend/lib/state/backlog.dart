import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';

/// A project's shared backlog. Fetched once; `backlog.updated` carries the whole backlog and replaces it ([applyEvent]).
class BacklogNotifier extends AsyncNotifier<Backlog> {
  BacklogNotifier(this.projectId);
  final String projectId;

  int _events = 0; // counts `backlog.updated` events applied
  Backlog? _latest; // the backlog of the newest event

  @override
  Future<Backlog> build() async {
    final seen = _events;
    final fetched = await ref.watch(apiProvider).backlog(projectId);
    // an event that arrived after this request started is newer than the answer: it wins
    if (_events != seen && _latest != null) return _latest!;
    return fetched;
  }

  void applyEvent(Json payload) {
    if (payload.isEmpty) return;
    _latest = Backlog.fromJson({...payload, 'project_id': projectId});
    _events++;
    state = AsyncData(_latest!);
  }
}

final backlogProvider =
    AsyncNotifierProvider.family<BacklogNotifier, Backlog, String>(
      BacklogNotifier.new,
    );
