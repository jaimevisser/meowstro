import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/chat_view.dart';

class _Msgs extends MessagesNotifier {
  _Msgs(super.agentId, this.list);
  final List<Message> list;
  @override
  Future<MessagesState> build() async => MessagesState(list);
}

void main() {
  testWidgets('a chat opens scrolled to the most recent message', (t) async {
    t.view.physicalSize = const Size(1200, 800);
    t.view.devicePixelRatio = 1;
    addTearDown(t.view.reset);
    final msgs = [
      for (var i = 0; i < 60; i++) Message(id: 'm$i', seq: i, role: i.isEven ? 'user' : 'assistant', content: [ContentPart(type: 'text', text: 'message number $i\nsecond line of $i')]),
    ];
    await t.pumpWidget(ProviderScope(
      overrides: [
        agentsProvider.overrideWith((_) => [const Agent(id: 'k1', name: 'Biscuit')]),
        feedProvider.overrideWith((_) => const <FeedItem>[]),
        tasksProvider.overrideWith((ref, id) => const <TaskInfo>[]),
        commandsProvider.overrideWith((ref, id) => const <Command>[]),
        toysProvider.overrideWith((_) => const ToyCatalog([], {})),
        accountsProvider.overrideWith((_) => const <Account>[]),
        projectsProvider.overrideWith((_) => const <Project>[]),
        nodesProvider.overrideWith((_) => const <MNode>[]),
        messagesProvider('k1').overrideWith(() => _Msgs('k1', msgs)),
      ],
      child: const MaterialApp(home: Scaffold(body: ChatView('k1'))),
    ));
    await t.pumpAndSettle();
    expect(find.textContaining('message number 59', findRichText: true), findsWidgets);
    expect(find.textContaining('message number 0\n', findRichText: true), findsNothing);
  });
}
