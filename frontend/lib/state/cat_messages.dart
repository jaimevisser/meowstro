import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/connection.dart';

// ---- cat-to-cat messages -----------------------------------------------------

class CatMsgQuery {
  final String agentId, counterpart, kind;
  const CatMsgQuery(this.agentId, {this.counterpart = '', this.kind = ''});
  @override
  bool operator ==(Object other) => other is CatMsgQuery && other.agentId == agentId && other.counterpart == counterpart && other.kind == kind;
  @override
  int get hashCode => Object.hash(agentId, counterpart, kind);
  bool matches(CatMessage m) =>
      (m.from.id == agentId || m.to.id == agentId || m.cc.any((c) => c.id == agentId)) &&
      (counterpart.isEmpty || m.from.id == counterpart || m.to.id == counterpart) &&
      (kind.isEmpty || m.kind == kind);
}

class CatMessagesState {
  final List<CatMessage> items; // newest first
  final bool hasMore;
  const CatMessagesState(this.items, this.hasMore);
}

class CatMessagesNotifier extends AsyncNotifier<CatMessagesState> {
  CatMessagesNotifier(this.q);
  final CatMsgQuery q;

  @override
  Future<CatMessagesState> build() async {
    final sub = ref.watch(eventStreamProvider).listen(_onEvent);
    ref.onDispose(sub.cancel);
    final page = await ref.watch(apiProvider).catMessages(q.agentId, with_: q.counterpart, kind: q.kind);
    return CatMessagesState(page.items, page.hasMore);
  }

  void _onEvent(ApiEvent e) {
    if (e.type != 'cat_message.created') return;
    final m = CatMessage.fromJson(e.payload);
    final cur = state.value;
    if (cur == null || m.id.isEmpty || !q.matches(m) || cur.items.any((x) => x.id == m.id)) return;
    state = AsyncData(CatMessagesState([m, ...cur.items], cur.hasMore));
  }

  Future<void> loadOlder() async {
    final cur = state.value;
    if (cur == null || !cur.hasMore || cur.items.isEmpty) return;
    final page = await ref.read(apiProvider).catMessages(q.agentId, with_: q.counterpart, kind: q.kind, before: cur.items.last.id);
    final ids = cur.items.map((m) => m.id).toSet();
    state = AsyncData(CatMessagesState([...cur.items, ...page.items.where((m) => !ids.contains(m.id))], page.hasMore));
  }
}

final catMessagesProvider = AsyncNotifierProvider.family<CatMessagesNotifier, CatMessagesState, CatMsgQuery>(CatMessagesNotifier.new);
