import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/widgets.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat_view.dart';

final png = Uint8List.fromList(base64Decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=='));

/// Serves `total` transcript rows for agent 'a' (seq 1..total) and counts how often it is asked.
class TranscriptApi extends ApiClient {
  TranscriptApi({this.total = 350, this.bytes}) : super('http://127.0.0.1:1', 'x');
  int total;
  final Uint8List? bytes;
  int messageCalls = 0;
  int changeCalls = 0;
  final attachmentCalls = <String>[];
  final List<Message> extra = [];

  Message _msg(int seq) => Message(id: 'm$seq', agentId: 'a', seq: seq, role: seq.isEven ? 'assistant' : 'user', content: [ContentPart(type: 'text', text: 'row $seq')]);

  @override
  Future<List<Message>> messages(String id, {int afterSeq = 0}) async {
    messageCalls++;
    final all = [for (var i = 1; i <= total; i++) _msg(i), ...extra];
    return all.where((m) => m.seq > afterSeq).toList();
  }

  @override
  Future<List<FileChange>> changes(String id) async {
    changeCalls++;
    return const [];
  }

  @override
  Future<Uint8List> attachment(String id) async {
    attachmentCalls.add(id);
    return bytes ?? png;
  }
}

ProviderContainer containerFor(TranscriptApi api, Stream<ApiEvent> events) => ProviderContainer(overrides: [
      apiProvider.overrideWithValue(api),
      eventStreamProvider.overrideWithValue(events),
    ]);

void main() {
  group('messages transcript', () {
    test('keeps only the latest 200 messages in state', () async {
      final api = TranscriptApi(total: 350);
      final c = containerFor(api, const Stream<ApiEvent>.empty());
      addTearDown(c.dispose);
      final sub = c.listen(messagesProvider('a'), (_, _) {});
      final st = await c.read(messagesProvider('a').future);
      expect(st.messages.length, keepLatest);
      expect(st.messages.first.seq, 151);
      expect(st.messages.last.seq, 350);
      sub.close();
    });

    test('a transcript shorter than the window is kept whole', () async {
      final api = TranscriptApi(total: 12);
      final c = containerFor(api, const Stream<ApiEvent>.empty());
      addTearDown(c.dispose);
      final sub = c.listen(messagesProvider('a'), (_, _) {});
      expect((await c.read(messagesProvider('a').future)).messages.length, 12);
      sub.close();
    });

    test('a live message for the open cat arrives and the window still holds 200', () async {
      final api = TranscriptApi(total: 200);
      final ev = StreamController<ApiEvent>.broadcast();
      addTearDown(ev.close);
      final c = containerFor(api, ev.stream);
      addTearDown(c.dispose);
      final sub = c.listen(messagesProvider('a'), (_, _) {});
      await c.read(messagesProvider('a').future);

      api.extra.add(Message(id: 'new', agentId: 'a', seq: 201, role: 'assistant', content: [ContentPart(type: 'text', text: 'hi')]));
      ev.add(const ApiEvent(id: 'e1', type: 'message.created', agentId: 'a'));
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);

      final st = c.read(messagesProvider('a')).requireValue;
      expect(st.messages.last.id, 'new');
      expect(st.messages.length, keepLatest);
      expect(st.messages.first.seq, 2);
      sub.close();
    });

    test('streaming deltas for the open cat accumulate', () async {
      final api = TranscriptApi(total: 3);
      final ev = StreamController<ApiEvent>.broadcast();
      addTearDown(ev.close);
      final c = containerFor(api, ev.stream);
      addTearDown(c.dispose);
      final sub = c.listen(messagesProvider('a'), (_, _) {});
      await c.read(messagesProvider('a').future);
      ev.add(const ApiEvent(id: 'd1', type: 'message.delta', agentId: 'a', payload: {'text': 'He'}));
      ev.add(const ApiEvent(id: 'd2', type: 'message.delta', agentId: 'a', payload: {'text': 'llo'}));
      await Future<void>.delayed(Duration.zero);
      expect(c.read(messagesProvider('a')).requireValue.streaming, 'Hello');
      sub.close();
    });

    testWidgets('dropped after 60 s with no listener, refetched on reopen', (t) async {
      final api = TranscriptApi(total: 5);
      final c = containerFor(api, const Stream<ApiEvent>.empty());
      addTearDown(c.dispose);
      final sub = c.listen(messagesProvider('a'), (_, _) {});
      await c.read(messagesProvider('a').future);
      expect(api.messageCalls, 1);

      sub.close();
      await t.pump(const Duration(seconds: 59));
      // still within the grace period: reopening is instant, no new fetch
      final again = c.listen(messagesProvider('a'), (_, _) {});
      await t.pump();
      expect(api.messageCalls, 1);
      again.close();

      await t.pump(const Duration(seconds: 61));
      // grace over: the transcript is gone and comes back fresh on the next open
      final third = c.listen(messagesProvider('a'), (_, _) {});
      await c.read(messagesProvider('a').future);
      expect(api.messageCalls, 2);
      third.close();
      await t.pump(const Duration(seconds: 61));
    });

    testWidgets('a live listener keeps the transcript (no fetch) indefinitely', (t) async {
      final api = TranscriptApi(total: 5);
      final c = containerFor(api, const Stream<ApiEvent>.empty());
      addTearDown(c.dispose);
      final sub = c.listen(messagesProvider('a'), (_, _) {});
      await c.read(messagesProvider('a').future);
      await t.pump(const Duration(minutes: 5));
      expect(api.messageCalls, 1);
      sub.close();
      await t.pump(const Duration(seconds: 61));
    });
  });

  group('autoDispose families', () {
    testWidgets('changes are released when nothing watches them', (t) async {
      final api = TranscriptApi();
      final c = containerFor(api, const Stream<ApiEvent>.empty());
      addTearDown(c.dispose);
      final sub = c.listen(changesProvider('a'), (_, _) {});
      await c.read(changesProvider('a').future);
      sub.close();
      await t.pump(const Duration(seconds: 1));
      final again = c.listen(changesProvider('a'), (_, _) {});
      await c.read(changesProvider('a').future);
      expect(api.changeCalls, 2);
      again.close();
    });

    testWidgets('attachment bytes are released when no image watches them', (t) async {
      final api = TranscriptApi();
      final c = containerFor(api, const Stream<ApiEvent>.empty());
      addTearDown(c.dispose);
      final sub = c.listen(attachmentProvider('img1'), (_, _) {});
      await c.read(attachmentProvider('img1').future);
      sub.close();
      await t.pump(const Duration(seconds: 1));
      final again = c.listen(attachmentProvider('img1'), (_, _) {});
      await c.read(attachmentProvider('img1').future);
      expect(api.attachmentCalls, ['img1', 'img1']);
      again.close();
    });
  });

  group('attachment thumbnails', () {
    testWidgets('thumbnail decodes at display size (cacheWidth from devicePixelRatio)', (t) async {
      t.view.devicePixelRatio = 2;
      addTearDown(t.view.reset);
      final api = TranscriptApi();
      await t.pumpWidget(ProviderScope(
        overrides: [apiProvider.overrideWithValue(api)],
        child: const Directionality(
          textDirection: TextDirection.ltr,
          child: AttachmentImage('img1', width: 200, height: 150),
        ),
      ));
      await t.pump();
      final img = t.widget<Image>(find.byType(Image).first);
      final provider = img.image;
      expect(provider, isA<ResizeImage>());
      expect((provider as ResizeImage).width, 400);
      expect(provider.height, 300);
    });
  });
}
