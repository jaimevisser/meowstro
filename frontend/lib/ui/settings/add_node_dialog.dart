import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/sync_logic.dart';
import 'package:meowstro/ui/common/widgets.dart';

class AddNodeDialog extends ConsumerStatefulWidget {
  const AddNodeDialog({super.key});
  @override
  ConsumerState<AddNodeDialog> createState() => _AddNodeDialogState();
}

class _AddNodeDialogState extends ConsumerState<AddNodeDialog> {
  final url = TextEditingController(), token = TextEditingController();
  @override
  Widget build(BuildContext context) => AlertDialog(
        title: const Text('Add cat tree'),
        content: SizedBox(
          width: 420,
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Labeled('Node URL', TextField(controller: url, decoration: const InputDecoration(hintText: 'https://lab-box:7777'))),
            Labeled('Pairing key', TextField(controller: token, obscureText: true, decoration: const InputDecoration(hintText: 'run `meowstro pair` on that node'))),
          ]),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(
              onPressed: () async {
                final nav = Navigator.of(context);
                final ok = await guarded(context, () async {
                  try {
                    await ref.read(apiProvider).addNode(url.text.trim(), key: token.text.trim());
                  } on ApiException catch (e) {
                    if (e.code == 'key_changed') throw ApiException(keyChangedPairText, status: e.status, code: e.code);
                    rethrow;
                  }
                }, ok: 'Cat tree added');
                ref.invalidate(nodesProvider);
                if (ok) nav.pop();
              },
              child: const Text('Pair')),
        ],
      );
}
