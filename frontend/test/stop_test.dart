import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/composer.dart';

class CancelApi extends ApiClient {
  CancelApi() : super('http://127.0.0.1:1', 'x');
  final cancels = <String>[];
  Object? cancelError;
  @override
  Future<void> cancel(String id) async {
    if (cancelError != null) throw cancelError!;
    cancels.add(id);
  }
}

class RecMsgs extends MessagesNotifier {
  RecMsgs(super.agentId, this.log);
  final List<String> log;
  @override
  Future<MessagesState> build() async => const MessagesState([]);
  @override
  Future<void> send(String text, {List<String> attachments = const []}) async => log.add(text);
}

/// Hosts a composer whose cat status the test can change.
class Host extends ConsumerStatefulWidget {
  const Host(this.statusNotifier, {super.key});
  final ValueNotifier<String> statusNotifier;
  @override
  ConsumerState<Host> createState() => _HostState();
}

class _HostState extends ConsumerState<Host> {
  @override
  void initState() {
    super.initState();
    widget.statusNotifier.addListener(() => setState(() {}));
  }

  @override
  Widget build(BuildContext context) {
    final a = Agent(id: 'k', name: 'Kit', status: widget.statusNotifier.value);
    return Scaffold(body: Composer(agent: a, onLocalNote: (_) {}));
  }
}

Future<(CancelApi, List<String>, ValueNotifier<String>)> pump(WidgetTester t, {String status = 'working'}) async {
  t.view.physicalSize = const Size(1000, 800);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final api = CancelApi();
  final log = <String>[];
  final st = ValueNotifier(status);
  await t.pumpWidget(ProviderScope(
    overrides: [
      apiProvider.overrideWithValue(api),
      agentsProvider.overrideWith((_) => const <Agent>[]),
      nodesProvider.overrideWith((_) => const <MNode>[]),
      accountsProvider.overrideWith((_) => const <Account>[]),
      projectsProvider.overrideWith((_) => const <Project>[]),
      commandsProvider.overrideWith((ref, id) => const <Command>[]),
      messagesProvider('k').overrideWith(() => RecMsgs('k', log)),
    ],
    child: MaterialApp(home: Host(st)),
  ));
  await t.pumpAndSettle();
  return (api, log, st);
}

void main() {
  testWidgets('a working cat shows a Stop button next to Send; an idle one does not', (t) async {
    final (_, _, st) = await pump(t);
    expect(find.byKey(const ValueKey('stop-cat')), findsOneWidget);
    expect(find.byTooltip('Stop (Esc)'), findsOneWidget);
    expect(find.byTooltip('Send'), findsOneWidget); // still there, so typing while working queues
    st.value = 'idle';
    await t.pump(const Duration(seconds: 1));
    expect(find.byKey(const ValueKey('stop-cat')), findsNothing);
  });

  testWidgets('the bar buttons sit inside the chat bar; bar height and send inset do not change with the stop button', (t) async {
    final (_, _, st) = await pump(t);
    Rect bar() => t.getRect(find.byKey(const ValueKey('composer-input')));
    Rect stop() => t.getRect(find.byKey(const ValueKey('stop-cat')));
    Rect send() => t.getRect(find.byTooltip('Send'));
    bool inside(Rect outer, Rect r) => outer.contains(r.topLeft) && outer.contains(r.bottomRight);

    final workingBar = bar();
    expect(inside(workingBar, stop()), isTrue);
    expect(inside(workingBar, send()), isTrue);
    expect(stop().size, const Size(30, 30));
    expect(send().size, const Size(30, 30));
    expect(stop().center.dy, closeTo(workingBar.center.dy, 0.5));
    expect(send().center.dy, closeTo(workingBar.center.dy, 0.5));
    final workingInset = workingBar.right - send().right;

    st.value = 'idle';
    await t.pump(const Duration(seconds: 1));
    final idleBar = bar();
    expect(idleBar.height, workingBar.height);
    expect(idleBar.right - send().right, workingInset);
    expect(inside(idleBar, send()), isTrue);
  });

  testWidgets('idle: no Stop button', (t) async {
    await pump(t, status: 'idle');
    expect(find.byKey(const ValueKey('stop-cat')), findsNothing);
  });

  testWidgets('Stop calls cancel and shows a quiet Stopped toast', (t) async {
    final (api, _, _) = await pump(t);
    await t.tap(find.byKey(const ValueKey('stop-cat')));
    await t.pump();
    expect(api.cancels, ['k']);
    expect(find.text('Stopped'), findsOneWidget);
    // the button waits for the status to change; a second tap does nothing meanwhile
    expect(t.widget<IconButton>(find.byKey(const ValueKey('stop-cat'))).onPressed, isNull);
    await t.tap(find.byKey(const ValueKey('stop-cat')), warnIfMissed: false);
    expect(api.cancels, hasLength(1));
  });

  testWidgets('a failed stop shows the error and frees the button', (t) async {
    final (api, _, _) = await pump(t);
    api.cancelError = ApiException('cannot stop', status: 500);
    await t.tap(find.byKey(const ValueKey('stop-cat')));
    await t.pumpAndSettle();
    expect(find.text('cannot stop'), findsOneWidget);
    expect(t.widget<IconButton>(find.byKey(const ValueKey('stop-cat'))).onPressed, isNotNull);
  });

  testWidgets('Esc stops a working cat; Esc while idle does nothing', (t) async {
    final (api, _, st) = await pump(t);
    await t.tap(find.byType(TextField));
    await t.sendKeyEvent(LogicalKeyboardKey.escape);
    await t.pump();
    expect(api.cancels, ['k']);
    await t.pump(const Duration(seconds: 6)); // the 'Stopped' toast goes away on its own
    st.value = 'idle';
    await t.pump(const Duration(seconds: 1));
    await t.sendKeyEvent(LogicalKeyboardKey.escape);
    await t.pump();
    expect(api.cancels, ['k']);
  });

  testWidgets('Esc with a slash menu open only closes the menu, it does not stop', (t) async {
    final (api, _, _) = await pump(t);
    await t.tap(find.byType(TextField));
    await t.enterText(find.byType(TextField), '/he');
    await t.pump();
    expect(find.byKey(const ValueKey('composer-popup')), findsOneWidget);
    await t.sendKeyEvent(LogicalKeyboardKey.escape);
    await t.pump();
    expect(api.cancels, isEmpty);
  });

  testWidgets('typing and sending while working still queues the message', (t) async {
    final (api, log, _) = await pump(t);
    await t.enterText(find.byType(TextField), 'also check the tests');
    await t.pump();
    await t.tap(find.byTooltip('Send'));
    await t.pumpAndSettle();
    expect(log, ['also check the tests']);
    expect(api.cancels, isEmpty);
  });

  testWidgets('when the status turns idle the button is free again', (t) async {
    final (api, _, st) = await pump(t);
    await t.tap(find.byKey(const ValueKey('stop-cat')));
    await t.pump();
    st.value = 'idle';
    await t.pump(const Duration(seconds: 1));
    st.value = 'working';
    await t.pump(const Duration(seconds: 1));
    expect(t.widget<IconButton>(find.byKey(const ValueKey('stop-cat'))).onPressed, isNotNull);
    expect(api.cancels, hasLength(1));
  });
}
