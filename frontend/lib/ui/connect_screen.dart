import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

class ConnectScreen extends ConsumerStatefulWidget {
  final Object? error;
  final bool busy;
  const ConnectScreen({super.key, this.error, this.busy = false});
  @override
  ConsumerState<ConnectScreen> createState() => _ConnectScreenState();
}

class _ConnectScreenState extends ConsumerState<ConnectScreen> {
  late final TextEditingController url;
  final token = TextEditingController();

  @override
  void initState() {
    super.initState();
    url = TextEditingController(text: ref.read(connectionProvider.notifier).lastConfig?.url ?? defaultServerUrl);
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: Center(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 420),
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
              const Text('🐾 Meowstro', style: TextStyle(fontSize: 26, fontWeight: FontWeight.w700)),
              const SizedBox(height: 6),
              const Text('Connect to a Meowstro node.', style: TextStyle(color: C.dim)),
              const SizedBox(height: 20),
              if (widget.error != null)
                Container(
                  padding: const EdgeInsets.all(10),
                  margin: const EdgeInsets.only(bottom: 14),
                  decoration: BoxDecoration(color: C.bad.withValues(alpha: .12), border: Border.all(color: C.bad), borderRadius: BorderRadius.circular(8)),
                  child: Text('Could not connect: ${widget.error}', style: const TextStyle(fontSize: 12.5)),
                ),
              Labeled('Server URL', TextField(controller: url)),
              Labeled('Token', TextField(controller: token, obscureText: true, decoration: const InputDecoration(hintText: 'Leave empty to use the local token'))),
              const SizedBox(height: 4),
              FilledButton(
                onPressed: widget.busy
                    ? null
                    : () => ref.read(connectionProvider.notifier).connect(url.text, token.text.isEmpty ? (ref.read(connectionProvider.notifier).lastConfig?.token ?? '') : token.text),
                child: widget.busy ? const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)) : const Text('Connect'),
              ),
            ]),
          ),
        ),
      ),
    );
  }
}
