import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/center/chat/message_bubble.dart';

Map<String, dynamic> _usageRow() => {
      'id': 'u1',
      'role': 'usage',
      'seq': 9,
      'content': [
        {'type': 'usage', 'input': 12000, 'output': 300, 'cache_read': 5000, 'cache_write': 0, 'context': 45000, 'model': 'claude-x'},
      ],
    };

Future<void> _pump(WidgetTester t, Message m) async {
  await t.pumpWidget(ProviderScope(
    child: MaterialApp(home: Scaffold(body: MessageBubble(m, const Agent(id: 'k1', name: 'Biscuit')))),
  ));
}

void main() {
  test('a usage row parses its block; the billed tokens are input + cache writes + output', () {
    final m = Message.fromJson(_usageRow());
    expect(m.role, 'usage');
    expect(m.usage!.model, 'claude-x');
    expect(m.usage!.cacheRead, 5000);
    expect(m.usage!.context, 45000);
    expect(m.usage!.billed, 12300);
    expect(Message.fromJson({'id': 'm', 'role': 'assistant', 'content': []}).usage, isNull);
  });

  testWidgets('a usage row renders as a small dim line with a breakdown tooltip, no avatar or bubble', (t) async {
    await _pump(t, Message.fromJson(_usageRow()));
    final line = find.byKey(const ValueKey('turn-usage'));
    expect(t.widget<Text>(line).data, '12k tk');
    expect(find.byType(CatAvatar), findsNothing);
    expect(t.widget<Tooltip>(find.ancestor(of: line, matching: find.byType(Tooltip))).message,
        'in 12k · out 300 · cache read 5k · cache write 0 · context 45k');
  });

  testWidgets('a usage row without a usage block renders nothing', (t) async {
    await _pump(t, const Message(id: 'u2', role: 'usage'));
    expect(find.byKey(const ValueKey('turn-usage')), findsNothing);
    expect(find.byType(CatAvatar), findsNothing);
  });

  Map<String, dynamic> copilotRow(Map<String, dynamic> block) => {
        'id': 'u3',
        'role': 'usage',
        'seq': 10,
        'content': [
          {'type': 'usage', 'input': 0, 'output': 0, 'cache_read': 0, 'cache_write': 0, 'context': 0, 'model': 'gpt-x', ...block},
        ],
      };

  test('a usage block carries its Copilot credits; other providers have none', () {
    expect(Message.fromJson(copilotRow({'credits': 2.1686})).usage!.credits, 2.1686);
    expect(Message.fromJson(_usageRow()).usage!.credits, isNull);
  });

  testWidgets('a Copilot turn with tokens shows tokens; its credits are a hint in the tooltip', (t) async {
    await _pump(t, Message.fromJson(copilotRow({'input': 12000, 'output': 300, 'cache_read': 5000, 'context': 45000, 'credits': 2.1686})));
    final line = find.byKey(const ValueKey('turn-usage'));
    expect(t.widget<Text>(line).data, '12k tk');
    expect(t.widget<Tooltip>(find.ancestor(of: line, matching: find.byType(Tooltip))).message,
        'in 12k · out 300 · cache read 5k · cache write 0 · context 45k · 2.17 credits');
  });

  testWidgets('a Copilot turn with credits but no tokens (log missing) shows the credits', (t) async {
    await _pump(t, Message.fromJson(copilotRow({'credits': 2.1686})));
    expect(t.widget<Text>(find.byKey(const ValueKey('turn-usage'))).data, '2.17 credits');
  });

  testWidgets('a Copilot turn with unknown credits and no tokens shows nothing', (t) async {
    await _pump(t, Message.fromJson(copilotRow({})));
    expect(find.byKey(const ValueKey('turn-usage')), findsNothing);
    expect(find.textContaining('tk'), findsNothing);
  });
}
