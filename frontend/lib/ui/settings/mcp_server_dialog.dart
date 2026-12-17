import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/mcp_server_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/key_value_editor.dart';
import 'package:meowstro/ui/theme.dart';

/// Add or edit a registry MCP server. Edits load the real secret values with `reveal=true`.
class McpServerDialog extends ConsumerStatefulWidget {
  final McpServer? existing;
  const McpServerDialog({super.key, this.existing});
  @override
  ConsumerState<McpServerDialog> createState() => _McpServerDialogState();
}

class _McpServerDialogState extends ConsumerState<McpServerDialog> {
  late McpServerDraft d;
  final name = TextEditingController(), command = TextEditingController(), args = TextEditingController(), url = TextEditingController(), description = TextEditingController();
  bool loading = false, saving = false;
  String? error, loadError;

  bool get isNew => widget.existing == null;

  @override
  void initState() {
    super.initState();
    final s = widget.existing;
    _apply(s == null ? McpServerDraft() : McpServerDraft.fromServer(s));
    if (s != null) _reveal(s.name);
  }

  @override
  void dispose() {
    for (final c in [name, command, args, url, description]) {
      c.dispose();
    }
    super.dispose();
  }

  /// Replaces the form with [next] (the draft's env and header rows are new objects, so the row editors rebuild).
  void _apply(McpServerDraft next) {
    d = next;
    name.text = d.name;
    command.text = d.command;
    args.text = d.argsText;
    url.text = d.url;
    description.text = d.description;
  }

  Future<void> _reveal(String server) async {
    setState(() => loading = true);
    try {
      final s = await ref.read(apiProvider).mcpServer(server, reveal: true);
      if (mounted) setState(() => _apply(McpServerDraft.fromServer(s)));
    } catch (e) {
      if (mounted) setState(() => loadError = 'Could not load the secret values: ${apiErrorText(e)}. Saving keeps the stored ones.');
    } finally {
      if (mounted) setState(() => loading = false);
    }
  }

  Future<void> _save() async {
    final problem = d.validate();
    if (problem != null) {
      setState(() => error = problem);
      return;
    }
    setState(() {
      error = null;
      saving = true;
    });
    final ok = await guarded(context, () async => ref.read(apiProvider).putMcpServer(d.name.trim(), d.toBody()), ok: 'Saved');
    if (!mounted) return;
    setState(() => saving = false);
    if (ok) {
      ref.invalidate(mcpServersProvider);
      Navigator.pop(context, true);
    }
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text(isNew ? 'Add MCP server' : 'Edit ${widget.existing!.name}'),
    content: SizedBox(
      width: 560,
      child: loading
          ? const Padding(
              padding: EdgeInsets.all(40),
              child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
            )
          : SingleChildScrollView(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  if (isNew) _PresetHint(onUse: () => setState(() => _apply(McpServerDraft.playwright()))),
                  if (loadError != null)
                    Padding(
                      padding: const EdgeInsets.only(bottom: 10),
                      child: Text(loadError!, style: const TextStyle(color: C.bad, fontSize: 12)),
                    ),
                  Labeled(
                    'Name',
                    TextField(
                      controller: name,
                      enabled: isNew,
                      style: mono,
                      decoration: const InputDecoration(hintText: 'playwright'),
                      onChanged: (v) => d.name = v,
                    ),
                  ),
                  Labeled(
                    'Type',
                    SegmentedButton<String>(
                      segments: const [
                        ButtonSegment(value: 'stdio', label: Text('Command (stdio)')),
                        ButtonSegment(value: 'http', label: Text('URL (http)')),
                      ],
                      selected: {d.type},
                      onSelectionChanged: (s) => setState(() => d.type = s.first),
                    ),
                  ),
                  if (d.isStdio) ...[
                    Labeled(
                      'Command',
                      TextField(
                        controller: command,
                        style: mono,
                        decoration: const InputDecoration(hintText: 'npx'),
                        onChanged: (v) => d.command = v,
                      ),
                    ),
                    Labeled(
                      'Arguments',
                      TextField(
                        controller: args,
                        minLines: 1,
                        maxLines: 6,
                        style: mono,
                        decoration: const InputDecoration(hintText: 'One per line'),
                        onChanged: (v) => d.argsText = v,
                      ),
                    ),
                    KeyValueEditor(title: 'Environment', rows: d.env, keyHint: 'KEY', valueHint: 'value'),
                  ] else ...[
                    Labeled(
                      'URL',
                      TextField(
                        controller: url,
                        style: mono,
                        decoration: const InputDecoration(hintText: 'https://…'),
                        onChanged: (v) => d.url = v,
                      ),
                    ),
                    KeyValueEditor(title: 'Headers', rows: d.headers, keyHint: 'Header', valueHint: 'value'),
                  ],
                  Labeled(
                    'Description',
                    TextField(
                      controller: description,
                      decoration: const InputDecoration(hintText: 'Shown in the settings list'),
                      onChanged: (v) => d.description = v,
                    ),
                  ),
                  if (error != null) Text(error!, style: const TextStyle(color: C.bad, fontSize: 12)),
                ],
              ),
            ),
    ),
    actions: [
      TextButton(onPressed: saving ? null : () => Navigator.pop(context), child: const Text('Cancel')),
      FilledButton(onPressed: saving || loading ? null : _save, child: const Text('Save')),
    ],
  );
}

class _PresetHint extends StatelessWidget {
  final VoidCallback onUse;
  const _PresetHint({required this.onUse});
  @override
  Widget build(BuildContext context) => Container(
    margin: const EdgeInsets.only(bottom: 14),
    padding: const EdgeInsets.all(10),
    decoration: BoxDecoration(color: C.accent.withValues(alpha: .08), borderRadius: BorderRadius.circular(8)),
    child: Row(
      children: [
        const Expanded(
          child: Text('Playwright (your browser): drives your own browser through its extension. Fill in the profile path and the browser path.', style: TextStyle(fontSize: 12, color: C.dim)),
        ),
        TextButton(key: const ValueKey('mcp-preset'), onPressed: onUse, child: const Text('Use preset')),
      ],
    ),
  );
}
