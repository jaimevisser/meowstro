
import 'package:flutter_riverpod/flutter_riverpod.dart';


/// Unsent composer text per cat (agent id). In memory: outlives the chat widget, so switching chats or views keeps each draft.
class DraftsNotifier extends Notifier<Map<String, String>> {
  @override
  Map<String, String> build() => const {};
  void set(String agentId, String text) {
    if ((state[agentId] ?? '') == text) return;
    final m = {...state};
    if (text.isEmpty) {
      m.remove(agentId);
    } else {
      m[agentId] = text;
    }
    state = m;
  }
}

final draftsProvider = NotifierProvider<DraftsNotifier, Map<String, String>>(DraftsNotifier.new);
