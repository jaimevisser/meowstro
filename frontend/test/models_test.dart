import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/right/diff_pane.dart';

void main() {
  test('Agent parses with defaults and seed fallback', () {
    final a = Agent.fromJson({
      'id': 'A1', 'name': 'Biscuit', 'kind': 'agent', 'project_id': 'P1', 'status': 'working',
      'changes': {'files': 2, 'added': 10, 'removed': 3}, 'project_ids': ['P1'], 'tasks_running': 1,
    });
    expect(a.avatarSeed, 'A1');
    expect(a.changes.files, 2);
    expect(a.isPurrvisor, false);
    expect(Agent.fromJson({'id': 'x', 'name': 'y', 'avatar_seed': 's', 'kind': 'purrvisor'}).avatarSeed, 's');
  });

  test('Message content parts', () {
    final m = Message.fromJson({
      'id': 'm', 'role': 'assistant', 'seq': 3,
      'content': [
        {'type': 'text', 'text': 'hi'},
        {'type': 'tool_use', 'name': 'spawn_agent', 'input': {'task': 'x'}},
        {'type': 'image', 'attachment_id': 'att1'},
      ],
    });
    expect(m.content.map((c) => c.type), ['text', 'tool_use', 'image']);
    expect(m.content[1].input['task'], 'x');
    expect(m.content[2].attachmentId, 'att1');
    expect(m.plainText, 'hi');
  });

  test('Node, Usage, Canvas, FeedItem, Event', () {
    final n = MNode.fromJson({'id': 'n', 'name': 'lab', 'is_self': false, 'status': 'online', 'capabilities': {'os': 'linux', 'docker': {'mode': 'isolated'}, 'gh': true}});
    expect(n.online, true);
    expect(n.caps.dockerMode, 'isolated');
    final u = Usage.fromJson({'account_id': 'a', 'label': 'claude', 'windows': [{'window': '5h', 'used': 30, 'quota': 100, 'percent': 30.5, 'resets_at': 1}]});
    expect(u.windows.single.percent, 30.5);
    final cv = CanvasData.fromJson({'items': [{'id': 'i', 'type': 'note', 'x': 1, 'y': 2.5, 'w': 100, 'h': 50, 'z': 1, 'data': {'title': 't'}}], 'edges': [{'id': 'e', 'from_item': 'i', 'to_item': 'j'}]});
    expect(cv.items.single.y, 2.5);
    expect(cv.edges.single.to, 'j');
    final f = FeedItem.fromJson({'id': 'f', 'agent_id': 'a', 'kind': 'question', 'options': ['Yes', 'No'], 'diff_ref': 'd', 'created_at': 5});
    expect(f.options, ['Yes', 'No']);
    expect(f.avatarSeed, 'a');
    final e = ApiEvent.fromJson({'id': 12, 'type': 'message.delta', 'agent_id': 'a', 'payload': {'text': 'x'}});
    expect(e.id, '12');
    expect(e.payload['text'], 'x');
  });

  test('diff line classification', () {
    expect(classifyDiffLine('+foo'), DiffKind.add);
    expect(classifyDiffLine('-foo'), DiffKind.del);
    expect(classifyDiffLine('+++ b/x'), DiffKind.meta);
    expect(classifyDiffLine('@@ -1 +1 @@'), DiffKind.hunk);
    expect(classifyDiffLine(' ctx'), DiffKind.context);
  });

  test('a listed GitHub repo is added by its owner/name', () {
    // what GET /github/repos returns: no url field
    final r = GithubRepo.fromJson({'name': 'acme/widgets', 'description': 'd', 'private': false, 'updated_at': '2026-01-01T00:00:00Z'});
    expect(r.name, 'acme/widgets');
    expect(r.url, 'acme/widgets');
  });
}
