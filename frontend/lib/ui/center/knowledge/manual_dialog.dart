import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/knowledge.dart';
import 'package:meowstro/state/knowledge_logic.dart';
import 'package:meowstro/ui/theme.dart';

/// Shown in the editor and the New dialog: the first line of a manual is its description.
const manualHint =
    'The first line is the description the cats see in the list: start it with “Use when…”.';

/// Creates a manual (name and body). Returns its name once it is saved, or null when cancelled.
Future<String?> showNewManualDialog(BuildContext context) => showDialog<String>(
  context: context,
  builder: (_) => const _NewManualDialog(),
);

class _NewManualDialog extends ConsumerStatefulWidget {
  const _NewManualDialog();

  @override
  ConsumerState<_NewManualDialog> createState() => _NewManualDialogState();
}

class _NewManualDialogState extends ConsumerState<_NewManualDialog> {
  final _name = TextEditingController(), _body = TextEditingController();
  bool _saving = false;
  String? _error;

  @override
  void dispose() {
    _name.dispose();
    _body.dispose();
    super.dispose();
  }

  bool get _nameOk => isValidManualName(_name.text);
  bool get _canCreate => _nameOk && _body.text.trim().isNotEmpty && !_saving;

  Future<void> _create() async {
    setState(() {
      _saving = true;
      _error = null;
    });
    try {
      final m = await ref.read(apiProvider).putManual(_name.text, _body.text);
      ref.invalidate(manualsProvider);
      if (mounted) Navigator.pop(context, m.name);
    } catch (e) {
      if (mounted) setState(() => _error = apiErrorText(e));
    } finally {
      if (mounted) setState(() => _saving = false);
    }
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('New manual'),
    content: SizedBox(
      width: 480,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          TextField(
            controller: _name,
            autofocus: true,
            onChanged: (_) => setState(() {}),
            decoration: InputDecoration(
              labelText: 'Name',
              hintText: 'deploy-checklist',
              errorText: _name.text.isEmpty || _nameOk ? null : 'Use lowercase letters, digits and dashes, 1 to 64 characters.',
            ),
          ),
          const SizedBox(height: 14),
          const Text(manualHint, style: TextStyle(fontSize: 12, color: C.dim)),
          const SizedBox(height: 6),
          TextField(
            controller: _body,
            minLines: 6,
            maxLines: 12,
            onChanged: (_) => setState(() {}),
            style: mono.copyWith(fontSize: 13),
            decoration: const InputDecoration(
              hintText: 'Use when deploying to a new node.\n\n# Steps\n\n1. …',
            ),
          ),
          if (_error != null)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                _error!,
                style: const TextStyle(color: C.warn, fontSize: 12.5),
              ),
            ),
        ],
      ),
    ),
    actions: [
      TextButton(
        onPressed: _saving ? null : () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: _canCreate ? _create : null,
        child: const Text('Create'),
      ),
    ],
  );
}
