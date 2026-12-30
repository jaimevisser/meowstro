import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/connection.dart';

// ---- messages ----------------------------------------------------------

class MessagesState {
  final List<Message> messages;
  final String streaming;
  /// Older messages exist before the first one loaded (`X-Has-More-Before`).
  final bool hasMoreBefore;
  /// A page of older messages is being fetched (the chat shows "Loading earlier messages").
  final bool loadingEarlier;
  const MessagesState(this.messages, [this.streaming = '', this.hasMoreBefore = false, this.loadingEarlier = false]);

  MessagesState copyWith({List<Message>? messages, String? streaming, bool? hasMoreBefore, bool? loadingEarlier}) => MessagesState(
        messages ?? this.messages,
        streaming ?? this.streaming,
        hasMoreBefore ?? this.hasMoreBefore,
        loadingEarlier ?? this.loadingEarlier,
      );
}

/// Messages per page: the first load and each page back.
const pageSize = 200;

/// How long an unwatched transcript stays in memory, so switching between cats stays instant.
const messagesGrace = Duration(seconds: 60);

class MessagesNotifier extends AsyncNotifier<MessagesState> {
  MessagesNotifier(this.agentId);
  final String agentId;
  StreamSubscription<ApiEvent>? _sub;

  @override
  Future<MessagesState> build() async {
    final api = ref.watch(apiProvider);
    _sub = ref.watch(eventStreamProvider).listen(_onEvent);
    Timer? grace;
    final link = ref.keepAlive();
    // keep the transcript for a while after the last listener goes; a new listener cancels the timer
    ref.onCancel(() => grace = Timer(messagesGrace, link.close));
    ref.onResume(() => grace?.cancel());
    ref.onDispose(() {
      grace?.cancel();
      _sub?.cancel();
    });
    final page = await api.messagePage(agentId, limit: pageSize);
    return MessagesState(page.items, '', page.hasMoreBefore);
  }

  /// Fetches the page just before the oldest loaded message and prepends it. No-op unless the server said there is more.
  Future<void> loadEarlier() async {
    final cur = state.value;
    if (cur == null || !cur.hasMoreBefore || cur.loadingEarlier || cur.messages.isEmpty) return;
    state = AsyncData(cur.copyWith(loadingEarlier: true));
    try {
      final page = await ref.read(apiProvider).messagePage(agentId, limit: pageSize, beforeSeq: cur.messages.first.seq);
      if (!ref.mounted) return;
      final now = state.value ?? cur;
      final ids = now.messages.map((m) => m.id).toSet();
      state = AsyncData(now.copyWith(
        messages: [...page.items.where((m) => !ids.contains(m.id)), ...now.messages],
        hasMoreBefore: page.hasMoreBefore,
        loadingEarlier: false,
      ));
    } catch (_) {
      if (ref.mounted) state = AsyncData((state.value ?? cur).copyWith(loadingEarlier: false));
    }
  }

  Future<void> _onEvent(ApiEvent e) async {
    if (e.agentId != agentId) return;
    final cur = state.value ?? const MessagesState([]);
    if (e.type == 'message.updated') {
      // a queued message was delivered (or dropped): replace it in place, its payload is the full message
      final upd = Message.fromJson(e.payload);
      if (upd.id.isEmpty || !cur.messages.any((m) => m.id == upd.id)) return;
      state = AsyncData(cur.copyWith(messages: [for (final m in cur.messages) m.id == upd.id ? upd : m]));
    } else if (e.type == 'message.delta') {
      state = AsyncData(cur.copyWith(streaming: cur.streaming + (e.payload['text']?.toString() ?? '')));
    } else if (e.type == 'message.created') {
      final after = cur.messages.isEmpty ? 0 : cur.messages.last.seq;
      try {
        final fresh = await ref.read(apiProvider).messages(agentId, afterSeq: after);
        if (!ref.mounted) return;
        // read again: an older page may have been prepended while we waited
        final now = state.value ?? cur;
        final ids = now.messages.map((m) => m.id).toSet();
        final hasAssistant = fresh.any((m) => m.role == 'assistant');
        state = AsyncData(now.copyWith(
          messages: [...now.messages, ...fresh.where((m) => !ids.contains(m.id))],
          streaming: hasAssistant ? '' : now.streaming,
        ));
      } catch (_) {}
    }
  }

  Future<void> send(String text, {List<String> attachments = const []}) async {
    await ref.read(apiProvider).sendMessage(agentId, text, attachments: attachments);
    // Optimistic echo; server copy arrives via message.created (deduped by refetch of seq > last).
  }
}

final messagesProvider = AsyncNotifierProvider.autoDispose.family<MessagesNotifier, MessagesState, String>(MessagesNotifier.new);
