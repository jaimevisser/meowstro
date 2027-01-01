import 'dart:async';
import 'dart:convert';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/theme.dart';

/// Raw-text view over WS /ws/pty/{id} (ANSI stripped). Used for the wizard's "Show details".
class PtyView extends ConsumerStatefulWidget {
  final String wsPath;
  final double height;
  /// The node the PTY runs on (a peer's client for a login there); null = this node.
  final ApiClient? api;
  const PtyView(this.wsPath, {super.key, this.height = 200, this.api});
  @override
  ConsumerState<PtyView> createState() => _PtyViewState();
}

class _PtyViewState extends ConsumerState<PtyView> {
  WebSocketChannel? ch;
  final buf = StringBuffer();
  final scroll = ScrollController();
  StreamSubscription<dynamic>? sub;

  @override
  void initState() {
    super.initState();
    final ApiClient api = widget.api ?? ref.read(apiProvider);
    ch = WebSocketChannel.connect(api.wsUri(widget.wsPath));
    sub = ch!.stream.listen((m) {
      final t = m is String ? m : utf8.decode(m as List<int>, allowMalformed: true);
      if (!mounted) return;
      setState(() => buf.write(t.replaceAll(RegExp(r'\x1B\[[0-9;?]*[A-Za-z]'), '')));
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (scroll.hasClients) scroll.jumpTo(scroll.position.maxScrollExtent);
      });
    }, onError: (Object e) {
      if (mounted) setState(() => buf.write('\n[connection error: $e]'));
    }, onDone: () {
      if (mounted) setState(() => buf.write('\n[closed]'));
    });
  }

  @override
  void dispose() {
    sub?.cancel();
    ch?.sink.close();
    scroll.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Container(
        width: double.infinity,
        height: widget.height,
        color: C.code,
        padding: const EdgeInsets.all(8),
        child: SingleChildScrollView(controller: scroll, child: SelectableText(buf.toString(), style: mono.copyWith(fontSize: 11.5))),
      );
}
