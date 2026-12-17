import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

class ConnectionTab extends ConsumerStatefulWidget {
  const ConnectionTab({super.key});
  @override
  ConsumerState<ConnectionTab> createState() => _ConnectionTabState();
}

class _ConnectionTabState extends ConsumerState<ConnectionTab> {
  late final url = TextEditingController(text: ref.read(apiProvider).baseUrl);
  final token = TextEditingController();
  @override
  Widget build(BuildContext context) {
    final ws = ref.watch(wsConnectedProvider).value ?? false;
    return ListView(padding: const EdgeInsets.all(16), children: [
      Row(children: [Icon(Icons.circle, size: 10, color: ws ? C.ok : C.warn), const SizedBox(width: 6), Text(ws ? 'Live updates connected' : 'Live updates reconnecting…')]),
      const SizedBox(height: 16),
      Labeled('Server URL', TextField(controller: url)),
      Labeled('Token (leave empty to keep current)', TextField(controller: token, obscureText: true)),
      Align(
          alignment: Alignment.centerLeft,
          child: FilledButton(
              onPressed: () => ref.read(connectionProvider.notifier).connect(url.text, token.text.isEmpty ? ref.read(apiProvider).token : token.text),
              child: const Text('Reconnect'))),
    ]);
  }
}
