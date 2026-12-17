import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/chat_view.dart';

/// Serves a transcript of [total] messages ('row 1' .. 'row N') with the backend's paging rules.
class PagedApi extends ApiClient {
  PagedApi(this.total) : super('http://127.0.0.1:1', 'x');
  final int total;
  final List<Message> live = [];
  final pageCalls = <({int limit, int? beforeSeq})>[];
  /// When set, a page back waits on this before answering (to look at the loading row).
  Completer<void>? gate;

  Message row(int seq, {String? text}) => Message(
        id: 'm$seq',
        agentId: 'a',
        seq: seq,
        role: seq.isEven ? 'assistant' : 'user',
        content: [ContentPart(type: 'text', text: text ?? 'row $seq')],
      );

  @override
  Future<MessagePage> messagePage(String id, {required int limit, int? beforeSeq}) async {
    pageCalls.add((limit: limit, beforeSeq: beforeSeq));
    if (beforeSeq != null && gate != null) await gate!.future;
    final upTo = [for (var i = 1; i <= total; i++) if (beforeSeq == null || i < beforeSeq) row(i)];
    final items = upTo.length <= limit ? upTo : upTo.sublist(upTo.length - limit);
    return MessagePage(items, hasMoreBefore: upTo.length > items.length);
  }

  @override
  Future<List<Message>> messages(String id, {int afterSeq = 0}) async => [
        for (final m in [...[for (var i = 1; i <= total; i++) row(i)], ...live]) if (m.seq > afterSeq) m,
      ];
}

Future<void> pumpChat(WidgetTester t, PagedApi api, StreamController<ApiEvent> events) async {
  t.view.physicalSize = const Size(1000, 700);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      eventStreamProvider.overrideWithValue(events.stream),
      agentsProvider.overrideWith((_) => [const Agent(id: 'a', name: 'Biscuit')]),
      feedProvider.overrideWith((_) => const <FeedItem>[]),
      tasksProvider.overrideWith((ref, id) => const <TaskInfo>[]),
      commandsProvider.overrideWith((ref, id) => const <Command>[]),
      toysProvider.overrideWith((_) => const ToyCatalog([], {})),
      accountsProvider.overrideWith((_) => const <Account>[]),
      projectsProvider.overrideWith((_) => const <Project>[]),
      nodesProvider.overrideWith((_) => const <MNode>[]),
    ],
    child: const MaterialApp(home: Scaffold(body: ChatView('a'))),
  ));
  await t.pumpAndSettle();
}

ScrollController listOf(WidgetTester t) => t.widget<ListView>(find.descendant(of: find.byType(ChatView), matching: find.byType(ListView)).first).controller!;

/// The top of the chat is the oldest loaded message (the list is reversed: offset 0 is the newest).
void toTop(WidgetTester t) {
  final p = listOf(t).position;
  p.jumpTo(p.maxScrollExtent);
}

/// Scrolls to the top, as a user does, and lets the page (if any) land.
Future<void> scrollToTop(WidgetTester t) async {
  toTop(t);
  await t.pump();
  await t.pumpAndSettle();
}

void main() {
  testWidgets('opens on the newest page and walks back to the start', (t) async {
    final api = PagedApi(450);
    final ev = StreamController<ApiEvent>.broadcast();
    addTearDown(ev.close);
    await pumpChat(t, api, ev);
    expect(api.pageCalls.single, (limit: pageSize, beforeSeq: null));
    expect(find.textContaining('row 451', findRichText: true), findsNothing);

    await scrollToTop(t); // page back: seq 51..250 before the first loaded (251)
    expect(api.pageCalls.last, (limit: pageSize, beforeSeq: 251));
    await scrollToTop(t); // the last page: seq 1..50, header false
    expect(api.pageCalls.last, (limit: pageSize, beforeSeq: 51));

    await scrollToTop(t); // at the very top now: row 1 is there, and nothing older is asked for
    expect(find.textContaining('row 1', findRichText: true), findsWidgets);
    expect(api.pageCalls.length, 3);
  });

  testWidgets('a header saying no more older messages stops the paging', (t) async {
    final api = PagedApi(300); // 200 newest, then 100 more, then nothing
    final ev = StreamController<ApiEvent>.broadcast();
    addTearDown(ev.close);
    await pumpChat(t, api, ev);
    await scrollToTop(t);
    expect(api.pageCalls.length, 2);
    await scrollToTop(t);
    await scrollToTop(t);
    expect(api.pageCalls.length, 2);
  });

  testWidgets('the first visible message stays where it was when an older page lands', (t) async {
    final api = PagedApi(450);
    final ev = StreamController<ApiEvent>.broadcast();
    addTearDown(ev.close);
    await pumpChat(t, api, ev);
    // at the top the first visible row is the oldest one loaded (row 251); its place is the anchor
    toTop(t);
    await t.pump();
    final before = t.getTopLeft(find.textContaining('row 251', findRichText: true)).dy;
    await t.pumpAndSettle();
    expect(api.pageCalls.length, 2, reason: 'the page back was requested');
    expect(t.getTopLeft(find.textContaining('row 251', findRichText: true)).dy, closeTo(before, 1.0));
  });

  testWidgets('"Loading earlier messages" shows while the page is on its way, without moving the messages', (t) async {
    final api = PagedApi(450);
    final ev = StreamController<ApiEvent>.broadcast();
    addTearDown(ev.close);
    await pumpChat(t, api, ev);
    api.gate = Completer<void>();
    toTop(t);
    await t.pump();
    await t.pump();
    expect(find.text('Loading earlier messages'), findsOneWidget);
    api.gate!.complete();
    await t.pumpAndSettle();
    expect(find.text('Loading earlier messages'), findsNothing);
  });

  testWidgets('live messages still arrive at the end after older pages were loaded', (t) async {
    final api = PagedApi(300);
    final ev = StreamController<ApiEvent>.broadcast();
    addTearDown(ev.close);
    await pumpChat(t, api, ev);
    await scrollToTop(t);
    expect(api.pageCalls.length, 2);

    api.live.add(api.row(301, text: 'live reply'));
    ev.add(const ApiEvent(id: 'e1', type: 'message.created', agentId: 'a'));
    await t.pump();
    await t.pumpAndSettle();
    expect(find.textContaining('live reply', findRichText: true), findsOneWidget);
    expect(listOf(t).position.pixels, closeTo(0, 1.0), reason: 'the newest message is at the bottom');
  });
}
