import 'dart:async';
import 'dart:convert';

import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:web_socket_channel/web_socket_channel.dart';
import 'package:xterm/xterm.dart';

import '../../models/models.dart';
import '../../state/connection.dart';
import '../common/widgets.dart';
import '../theme.dart';

/// Polls GET /tasks/{id}/output?since= and renders plain text (xterm is a later upgrade).
class TaskOutputView extends ConsumerStatefulWidget {
  final String taskId;
  final bool allowInput;
  const TaskOutputView(this.taskId, {super.key, this.allowInput = false});
  @override
  ConsumerState<TaskOutputView> createState() => _TaskOutputViewState();
}

class _TaskOutputViewState extends ConsumerState<TaskOutputView> {
  final _buf = StringBuffer();
  int _since = 0;
  Timer? _timer;
  StreamSubscription<ApiEvent>? _sub;
  bool _busy = false;
  String? _err;
  final _scroll = ScrollController();
  final _input = TextEditingController();

  @override
  void initState() {
    super.initState();
    _poll();
    _timer = Timer.periodic(const Duration(seconds: 2), (_) => _poll());
    _sub = ref.read(eventBusProvider).stream.listen((e) {
      if (e.type == 'task.output') _poll();
    });
  }

  Future<void> _poll() async {
    if (_busy || !mounted) return;
    _busy = true;
    try {
      final (text, next) = await ref.read(apiProvider).taskOutput(widget.taskId, since: _since);
      if (!mounted) return;
      if (text.isNotEmpty || next != _since) {
        setState(() {
          _buf.write(text);
          _since = next;
          _err = null;
        });
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (_scroll.hasClients) _scroll.jumpTo(_scroll.position.maxScrollExtent);
        });
      }
    } catch (e) {
      if (mounted) setState(() => _err = '$e');
    } finally {
      _busy = false;
    }
  }

  @override
  void dispose() {
    _timer?.cancel();
    _sub?.cancel();
    _scroll.dispose();
    _input.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Column(children: [
      Expanded(
        child: Container(
          width: double.infinity,
          color: C.code,
          padding: const EdgeInsets.all(8),
          child: SingleChildScrollView(
            controller: _scroll,
            child: SelectableText(_err != null && _buf.isEmpty ? _err! : _buf.toString(), style: mono.copyWith(fontSize: 11.5, color: _err != null && _buf.isEmpty ? C.bad : const Color(0xFFB7F0C8))),
          ),
        ),
      ),
      if (widget.allowInput)
        Padding(
          padding: const EdgeInsets.all(6),
          child: TextField(
            controller: _input,
            style: mono,
            decoration: const InputDecoration(hintText: 'stdin…'),
            onSubmitted: (v) async {
              _input.clear();
              await guarded(context, () => ref.read(apiProvider).taskInput(widget.taskId, '$v\n'));
            },
          ),
        ),
    ]);
  }
}

Future<void> showTaskDialog(BuildContext context, TaskInfo t) => showDialog<void>(
      context: context,
      builder: (_) => Consumer(
        builder: (context, ref, _) => Dialog(
          child: SizedBox(
            width: 760,
            height: 480,
            child: Column(children: [
              ListTile(
                title: Text('${t.name.isEmpty ? t.command : t.name}  (${t.state}${t.exitCode != null ? ' ${t.exitCode}' : ''})'),
                subtitle: Text(t.command, style: mono.copyWith(fontSize: 11, color: C.dim)),
                trailing: t.running
                    ? OutlinedButton(onPressed: () => guarded(context, () => ref.read(apiProvider).taskStop(t.id), ok: 'Stop requested'), child: const Text('Kill'))
                    : null,
              ),
              Expanded(child: TaskOutputView(t.id, allowInput: t.running)),
            ]),
          ),
        ),
      ),
    );

/// Terminal card body: a live shell. A card that was created for a task shows that task's output first (with an
/// "Open shell" button once the task has finished) so the history stays readable; the shell takes over on demand.
class TerminalCardBody extends ConsumerStatefulWidget {
  final Json data;
  final String itemId;
  final VoidCallback? onActivate; // the card was clicked: select it
  const TerminalCardBody(this.data, {super.key, this.itemId = '', this.onActivate});
  @override
  ConsumerState<TerminalCardBody> createState() => _TerminalCardBodyState();
}

class _TerminalCardBodyState extends ConsumerState<TerminalCardBody> {
  bool _shell = false;

  @override
  Widget build(BuildContext context) {
    final taskId = (widget.data['task_id'] ?? '').toString();
    final hasShell = (widget.data['pty_id'] ?? '').toString().isNotEmpty;
    if (widget.itemId.isEmpty) return const Center(child: Text('No terminal', style: TextStyle(color: C.dim)));
    if (taskId.isEmpty || hasShell || _shell) return InteractiveTerminal(widget.itemId, key: ValueKey('term-${widget.itemId}'), onActivate: widget.onActivate);
    return Stack(children: [
      Positioned.fill(child: TaskOutputView(taskId)),
      Positioned(
        right: 8,
        top: 6,
        child: OutlinedButton.icon(onPressed: () => setState(() => _shell = true), icon: const Icon(Icons.terminal, size: 14), label: const Text('Open shell', style: TextStyle(fontSize: 11))),
      ),
    ]);
  }
}

/// Decodes shell output bytes (UTF-8, tolerant of sequences split across chunks) and writes each chunk to [term] as it
/// arrives. Not `StringConversionSink.withCallback`: that one only delivers on close, so nothing would ever show.
ByteConversionSink terminalFeed(Terminal term) => const Utf8Decoder(allowMalformed: true).startChunkedConversion(_TerminalSink(term));

class _TerminalSink implements Sink<String> {
  final Terminal term;
  _TerminalSink(this.term);
  @override
  void add(String data) => term.write(data);
  @override
  void close() {}
}

/// A real terminal: an interactive shell on the node (WS /ws/pty/{id}) rendered by xterm, so typed input,
/// prompts, colours and full-screen programs all work. Until the shell is attached it shows a blinking cursor.
class InteractiveTerminal extends ConsumerStatefulWidget {
  final String itemId;
  final VoidCallback? onActivate;
  const InteractiveTerminal(this.itemId, {super.key, this.onActivate});
  @override
  ConsumerState<InteractiveTerminal> createState() => _InteractiveTerminalState();
}

class _InteractiveTerminalState extends ConsumerState<InteractiveTerminal> {
  final term = Terminal(maxLines: 5000);
  WebSocketChannel? _ch;
  StreamSubscription<dynamic>? _sub;
  late ByteConversionSink _dec;
  bool connected = false, exited = false;
  String? err;
  final _focus = FocusNode(debugLabel: 'canvas terminal');
  Timer? _blink;
  bool _on = true;

  @override
  void initState() {
    super.initState();
    _dec = terminalFeed(term);
    _blink = Timer.periodic(const Duration(milliseconds: 530), (_) {
      if (mounted && !connected) setState(() => _on = !_on);
    });
    term.onOutput = (d) => _ch?.sink.add(utf8.encode(d));
    term.onResize = (w, h, pw, ph) => _ch?.sink.add(jsonEncode({'resize': {'rows': h, 'cols': w}}));
    _connect();
  }

  Future<void> _connect() async {
    setState(() {
      err = null;
      exited = false;
    });
    try {
      final api = ref.read(apiProvider);
      final ws = await api.canvasTerminal(widget.itemId);
      if (!mounted) return;
      final ch = WebSocketChannel.connect(api.wsUri(ws));
      _ch = ch;
      _sub = ch.stream.listen((m) {
        if (!mounted) return;
        if (!connected) setState(() => connected = true);
        _dec.add(m is String ? utf8.encode(m) : m as List<int>);
      }, onError: (Object e) {
        if (mounted) setState(() => err = '$e');
      }, onDone: () {
        if (mounted) setState(() => exited = true);
      });
      await ch.ready;
      if (mounted) {
        setState(() => connected = true);
        ch.sink.add(jsonEncode({'resize': {'rows': term.viewHeight, 'cols': term.viewWidth}}));
      }
    } catch (e) {
      if (mounted) setState(() => err = '$e');
    }
  }

  @override
  void dispose() {
    _blink?.cancel();
    _focus.dispose();
    _sub?.cancel();
    _ch?.sink.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Stack(children: [
      Positioned.fill(
        // A raw pointer listener always takes keyboard focus on click, whatever the surrounding card gestures do.
        child: Listener(
          behavior: HitTestBehavior.translucent,
          onPointerDown: (_) {
            _focus.requestFocus();
            widget.onActivate?.call(); // the terminal's own gestures win the tap, so select the card here
          },
          // The terminal owns the wheel (scrollback; arrow keys in full-screen programs): claim it so the canvas
          // does not pan underneath. Ctrl/Cmd + wheel still zooms the canvas.
          onPointerSignal: (e) {
            if (e is PointerScrollEvent && !HardwareKeyboard.instance.isMetaPressed && !HardwareKeyboard.instance.isControlPressed) {
              GestureBinding.instance.pointerSignalResolver.register(e, (_) {});
            }
          },
          child: TerminalView(
          term,
          focusNode: _focus,
          autofocus: false,
          alwaysShowCursor: true,
          padding: const EdgeInsets.all(6),
          textStyle: const TerminalStyle(fontSize: 12),
          theme: const TerminalTheme(
            cursor: C.accent,
            selection: Color(0x55FF9F43),
            foreground: Color(0xFFD8DCE3),
            background: C.code,
            black: Color(0xFF2B2F36),
            red: Color(0xFFF25F5C),
            green: Color(0xFF6BD68C),
            yellow: Color(0xFFFFD166),
            blue: Color(0xFF6CB6FF),
            magenta: Color(0xFFC792EA),
            cyan: Color(0xFF63D8E0),
            white: Color(0xFFD8DCE3),
            brightBlack: Color(0xFF5C6370),
            brightRed: Color(0xFFFF7A78),
            brightGreen: Color(0xFF8DE8A6),
            brightYellow: Color(0xFFFFE08A),
            brightBlue: Color(0xFF8CC8FF),
            brightMagenta: Color(0xFFD9ACF5),
            brightCyan: Color(0xFF86E8EE),
            brightWhite: Color(0xFFFFFFFF),
            searchHitBackground: Color(0xFFFFFF2B),
            searchHitBackgroundCurrent: Color(0xFF31FF26),
            searchHitForeground: Color(0xFF000000),
          ),
        ),
        ),
      ),
      // waiting for the shell: a blinking cursor, like a terminal waiting for input
      if (!connected && err == null) Positioned(left: 8, top: 8, child: Container(width: 8, height: 15, color: _on ? C.accent : Colors.transparent)),
      if (err != null || exited)
        Positioned(
          right: 8,
          top: 6,
          child: OutlinedButton.icon(onPressed: _connect, icon: const Icon(Icons.refresh, size: 14), label: Text(exited ? 'Shell exited · restart' : 'Reconnect', style: const TextStyle(fontSize: 11))),
        ),
    ]);
  }
}
