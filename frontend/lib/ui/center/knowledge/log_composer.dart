import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/knowledge.dart';
import 'package:meowstro/ui/center/knowledge/scope_picker.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/theme.dart';

/// "Add a note" field: the user's line in the log (as cat `User`). With [pickScope] the note goes to General or to
/// a project picked here; otherwise it goes to [project].
class LogComposer extends ConsumerStatefulWidget {
  final String project;
  final bool pickScope;
  final String initialScope;
  const LogComposer({
    super.key,
    this.project = '',
    this.pickScope = false,
    this.initialScope = generalScope,
  });

  @override
  ConsumerState<LogComposer> createState() => _LogComposerState();
}

class _LogComposerState extends ConsumerState<LogComposer> {
  final _text = TextEditingController();
  late String _scope = widget.pickScope ? widget.initialScope : widget.project;
  String? _hint;
  bool _busy = false;

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    final text = _text.text.trim();
    if (text.isEmpty || _busy) return;
    setState(() => _busy = true);
    try {
      final toGeneral = _scope == generalScope;
      final w = await ref
          .read(apiProvider)
          .addKnowledgeLog(
            text: text,
            scope: toGeneral ? generalScope : 'project',
            project: toGeneral ? '' : _scope,
          );
      if (!mounted) return;
      _text.clear();
      setState(() => _hint = w.truncated ? 'Cut to 400 characters.' : null);
      ref.invalidate(logFeedProvider);
      ref.invalidate(knowledgeCatsProvider);
    } catch (e) {
      if (mounted) toast(context, apiErrorText(e), error: true);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final projects = widget.pickScope
        ? (ref.watch(projectsProvider).value ?? const <Project>[])
        : const <Project>[];
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 6),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              if (widget.pickScope)
                Padding(
                  padding: const EdgeInsets.only(right: 8),
                  child: ScopePicker(
                    value: _scope,
                    projects: projects,
                    onChanged: (v) => setState(() => _scope = v),
                  ),
                ),
              Expanded(
                child: TextField(
                  controller: _text,
                  maxLength: 400,
                  maxLines: 1,
                  textInputAction: TextInputAction.send,
                  onChanged: (_) => setState(() => _hint = null),
                  onSubmitted: (_) => _submit(),
                  decoration: const InputDecoration(
                    hintText: 'Add a note for the cats (a decision, a gotcha, a fact)…',
                  ),
                ),
              ),
              const SizedBox(width: 8),
              FilledButton(
                onPressed: _busy ? null : _submit,
                child: const Text('Add'),
              ),
            ],
          ),
          if (_hint != null)
            Padding(
              padding: const EdgeInsets.only(top: 4),
              child: Text(
                _hint!,
                style: const TextStyle(color: C.warn, fontSize: 12),
              ),
            ),
        ],
      ),
    );
  }
}
