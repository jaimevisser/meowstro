import 'package:meowstro/models/cat_message.dart';
import 'package:meowstro/models/json.dart';
import 'package:meowstro/models/usage.dart';

class ContentPart {
  final String type, text, name, attachmentId;
  final Json input;
  const ContentPart({required this.type, this.text = '', this.name = '', this.attachmentId = '', this.input = const {}});
  factory ContentPart.fromJson(Json j) => ContentPart(
        type: jStr(j['type'], 'text'),
        text: jStr(j['text']),
        name: jStr(j['name']),
        attachmentId: jStr(j['attachment_id']),
        input: jMap(j['input']),
      );
}

class Message {
  final String id, sessionId, agentId, role;
  final int seq, createdAt;
  final List<ContentPart> content;
  /// The cat that wrote this, when it was not the user or the model itself (absent on older backends).
  final CatRef? from;
  /// Set on a `usage` row: the tokens of the cat's turn that ends here.
  final TurnUsage? usage;
  /// Delivery of a message that waited for the cat (docs/api.md "Cat messages"): `queued` (not seen yet), `turn`,
  /// `mid_turn` or `dropped`; empty when not tracked. [deliveredAt] is set once it left `queued`.
  final String delivery;
  final int deliveredAt;
  const Message({required this.id, this.sessionId = '', this.agentId = '', this.seq = 0, required this.role, this.content = const [], this.createdAt = 0, this.from, this.usage, this.delivery = '', this.deliveredAt = 0});
  String get plainText => content.where((c) => c.type == 'text' || c.type == 'tool_result').map((c) => c.text).join('\n');
  factory Message.fromJson(Json j) => Message(
        id: jStr(j['id']),
        sessionId: jStr(j['session_id']),
        agentId: jStr(j['agent_id']),
        seq: jInt(j['seq']),
        role: jStr(j['role'], 'assistant'),
        content: jList(j['content'], ContentPart.fromJson),
        createdAt: jInt(j['created_at']),
        from: CatRef.maybe(j['from']),
        usage: jStr(j['role']) == 'usage' ? TurnUsage.fromContent(j['content']) : null,
        delivery: jStr(j['delivery']),
        deliveredAt: jInt(j['delivered_at']),
      );
}

/// One page of the transcript (`GET /agents/{id}/messages` with `limit`): [hasMoreBefore] is the
/// `X-Has-More-Before` header, whether messages older than the first one exist.
class MessagePage {
  final List<Message> items;
  final bool hasMoreBefore;
  const MessagePage(this.items, {this.hasMoreBefore = false});
}
