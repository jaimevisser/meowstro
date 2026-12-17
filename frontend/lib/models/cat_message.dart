import 'package:meowstro/models/json.dart';

/// A cat as named in a message (resolved by the backend at read time, also for ended cats).
class CatRef {
  final String id, name, avatarSeed, kind;
  const CatRef({required this.id, this.name = '', String? avatarSeed, this.kind = 'agent'}) : avatarSeed = avatarSeed ?? id;
  bool get isPurrvisor => kind == 'purrvisor';
  static CatRef? maybe(dynamic v) => v is Map && jStr(v['id']).isNotEmpty ? CatRef.fromJson(Map<String, dynamic>.from(v)) : null;
  factory CatRef.fromJson(Json j) => CatRef(id: jStr(j['id']), name: jStr(j['name']), avatarSeed: jStr(j['avatar_seed']).isEmpty ? jStr(j['id']) : jStr(j['avatar_seed']), kind: jStr(j['kind'], 'agent'));
}

/// One cat-to-cat message (docs/messaging.md).
class CatMessage {
  final String id, kind, text, replyTo, chatMessageId;
  final CatRef from, to;
  /// Cats that see a copy (their supervising Purrvisor), not the recipient.
  final List<CatRef> cc;
  final int createdAt;
  const CatMessage({required this.id, required this.from, required this.to, this.cc = const [], this.kind = 'prompt', this.text = '', this.replyTo = '', this.chatMessageId = '', this.createdAt = 0});
  /// The other end, seen from [agentId].
  CatRef counterpart(String agentId) => from.id == agentId ? to : from;
  bool outgoing(String agentId) => from.id == agentId;
  /// [agentId] only sees this as a supervisor's copy: it is in cc and neither sender nor recipient.
  bool isCopyFor(String agentId) => from.id != agentId && to.id != agentId && cc.any((c) => c.id == agentId);
  /// Every cat on this message except [agentId] (both ends of a copy, the counterpart of a direct message).
  List<CatRef> others(String agentId) => isCopyFor(agentId) ? [from, to] : [counterpart(agentId)];
  factory CatMessage.fromJson(Json j) => CatMessage(
        id: jStr(j['id']),
        from: CatRef.maybe(j['from']) ?? const CatRef(id: ''),
        to: CatRef.maybe(j['to']) ?? const CatRef(id: ''),
        cc: j['cc'] is List ? (j['cc'] as List).map(CatRef.maybe).whereType<CatRef>().toList() : const [],
        kind: jStr(j['kind'], 'prompt'),
        text: jStr(j['text']),
        replyTo: jStr(j['reply_to']),
        chatMessageId: jStr(j['chat_message_id']),
        createdAt: jInt(j['created_at']),
      );
}

class CatMessagePage {
  final List<CatMessage> items; // newest first, as the API sends them
  final bool hasMore;
  const CatMessagePage(this.items, this.hasMore);
}
