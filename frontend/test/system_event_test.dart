import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/center/chat/message_bubble.dart';

Future<void> _pump(WidgetTester t, String text) async {
  final msg = Message(id: 'm1', role: 'system', content: [ContentPart(type: 'text', text: text)]);
  await t.pumpWidget(ProviderScope(
    child: MaterialApp(home: Scaffold(body: MessageBubble(msg, Agent(id: 'k1', name: 'Biscuit')))),
  ));
}

void main() {
  testWidgets('a boop shows "Boop · name" and opens to its prompt in the fixed-font box', (t) async {
    await _pump(t, 'Boop! "Morning stand-up" was scheduled for you.\n\nCheck the open PRs.');
    expect(find.byKey(const ValueKey('system-event')), findsOneWidget);
    expect(find.text('Boop · Morning stand-up'), findsOneWidget);
    expect(find.text('Check the open PRs.'), findsNothing);
    await t.tap(find.text('Boop · Morning stand-up'));
    await t.pump();
    expect(find.text('Check the open PRs.'), findsOneWidget);
  });

  testWidgets('a task exit shows "Task name · exited N · took" and opens to its output', (t) async {
    await _pump(t, 'Background task "tests" (01HXYZ) finished with exit code 1 after 4m12s.\nLast output:\nFAIL pkg/x');
    expect(find.text('Task tests · exited 1 · 4m12s'), findsOneWidget);
    expect(find.textContaining('FAIL pkg/x'), findsNothing);
    await t.tap(find.text('Task tests · exited 1 · 4m12s'));
    await t.pump();
    expect(find.textContaining('FAIL pkg/x'), findsOneWidget);
  });

  testWidgets('a plain notice shows its first line and has nothing to open', (t) async {
    await _pump(t, 'Nobody answered in time.');
    expect(find.text('Nobody answered in time.'), findsOneWidget);
    await t.tap(find.text('Nobody answered in time.'));
    await t.pump();
    expect(find.byType(SelectableText), findsNothing);
  });
}
