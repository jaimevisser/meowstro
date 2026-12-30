import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';

/// A project's issue sync status. Fetched once; `issue_sync.updated` carries the whole status and replaces it ([applyEvent]).
class IssueSyncNotifier extends AsyncNotifier<IssueSync> {
  IssueSyncNotifier(this.projectId);
  final String projectId;

  int _events = 0;
  IssueSync? _latest;

  @override
  Future<IssueSync> build() async {
    final seen = _events;
    final fetched = await ref.watch(apiProvider).issueSync(projectId);
    if (_events != seen && _latest != null) return _latest!; // a newer event beats the answer
    return fetched;
  }

  void applyEvent(Json payload) {
    if (payload.isEmpty) return;
    _latest = IssueSync.fromJson({...payload, 'project_id': projectId});
    _events++;
    state = AsyncData(_latest!);
  }

  /// Publishes a status the node returned from PUT or run.
  void set(IssueSync s) => applyEvent(s.toJson());
}

final issueSyncProvider = AsyncNotifierProvider.family<IssueSyncNotifier, IssueSync, String>(IssueSyncNotifier.new);
