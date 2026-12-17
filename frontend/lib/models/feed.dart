import 'package:meowstro/models/json.dart';

class FeedItem {
  final String id, agentId, agentName, avatarSeed, kind, title, body, diffRef, state, answer;
  final List<String> options, attachments;
  final int createdAt;
  const FeedItem({required this.id, this.agentId = '', this.agentName = '', this.avatarSeed = '', this.kind = 'message', this.title = '', this.body = '', this.options = const [], this.diffRef = '', this.attachments = const [], this.state = 'open', this.answer = '', this.createdAt = 0});
  factory FeedItem.fromJson(Json j) => FeedItem(
        id: jStr(j['id']),
        agentId: jStr(j['agent_id']),
        agentName: jStr(j['agent_name']),
        avatarSeed: jStr(j['avatar_seed']).isEmpty ? jStr(j['agent_id']) : jStr(j['avatar_seed']),
        kind: jStr(j['kind'], 'message'),
        title: jStr(j['title']),
        body: jStr(j['body']),
        options: jStrs(j['options']),
        diffRef: jStr(j['diff_ref']),
        attachments: jStrs(j['attachments']),
        state: jStr(j['state'], 'open'),
        answer: jStr(j['answer']),
        createdAt: jInt(j['created_at']),
      );
}
