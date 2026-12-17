import 'dart:convert';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/theme.dart';

/// Same limit as the backend's `PUT /settings/general-context`.
const generalContextMaxBytes = 32 * 1024;

/// Settings > Cat Trees: the node-wide instructions added to every cat's context, after the built-in layers.
class GeneralInstructionsCard extends ConsumerWidget {
  const GeneralInstructionsCard({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return ref
        .watch(generalContextProvider)
        .when(
          loading: () =>
              const Center(child: CircularProgressIndicator(strokeWidth: 2)),
          error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
          data: (text) => _GeneralInstructionsEditor(initial: text),
        );
  }
}

class _GeneralInstructionsEditor extends ConsumerStatefulWidget {
  const _GeneralInstructionsEditor({required this.initial});
  final String initial;

  @override
  ConsumerState<_GeneralInstructionsEditor> createState() =>
      _GeneralInstructionsEditorState();
}

class _GeneralInstructionsEditorState
    extends ConsumerState<_GeneralInstructionsEditor> {
  late final ctl = TextEditingController(text: widget.initial);
  late String saved = widget.initial;
  bool saving = false;
  String? status;
  bool statusError = false;

  @override
  void dispose() {
    ctl.dispose();
    super.dispose();
  }

  int get bytes => utf8.encode(ctl.text).length;
  bool get tooLong => bytes > generalContextMaxBytes;
  bool get canSave => ctl.text != saved && !saving && !tooLong;

  Future<void> _save() async {
    setState(() {
      saving = true;
      status = null;
    });
    try {
      final text = await ref.read(apiProvider).setGeneralContext(ctl.text);
      if (!mounted) return;
      setState(() {
        saved = text;
        saving = false;
        status = 'Saved';
        statusError = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        saving = false;
        status = apiErrorText(e);
        statusError = true;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const SizedBox(height: 16),
        const Text(
          'General instructions',
          style: TextStyle(fontWeight: FontWeight.w600),
        ),
        const SizedBox(height: 4),
        const Text(
          'Added to the context of every cat, after the built-in instructions.',
          style: TextStyle(color: C.dim, fontSize: 12),
        ),
        const SizedBox(height: 10),
        TextField(
          key: const ValueKey('general-instructions-field'),
          controller: ctl,
          enabled: !saving,
          minLines: 5,
          maxLines: 14,
          onChanged: (_) => setState(() {}),
          decoration: const InputDecoration(
            hintText: 'For example: write tests first, keep answers short.',
          ),
        ),
        const SizedBox(height: 6),
        Row(
          children: [
            Expanded(
              child: Text(
                status ?? '',
                key: const ValueKey('general-instructions-status'),
                style: TextStyle(
                  color: statusError ? C.bad : C.ok,
                  fontSize: 12,
                ),
              ),
            ),
            Text(
              '$bytes / $generalContextMaxBytes bytes${tooLong ? ' · too long' : ''}',
              key: const ValueKey('general-instructions-count'),
              style: TextStyle(color: tooLong ? C.bad : C.dim, fontSize: 12),
            ),
            const SizedBox(width: 12),
            FilledButton(
              key: const ValueKey('general-instructions-save'),
              onPressed: canSave ? _save : null,
              child: Text(saving ? 'Saving…' : 'Save'),
            ),
          ],
        ),
      ],
    );
  }
}
