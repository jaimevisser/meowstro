import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/secret_logic.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Add a vault secret ([existing] null), or edit one: its description, expose and a replacement value. The value is
/// obscured, is never read back, and is cleared as soon as the save succeeds or the dialog closes. Nothing here logs it.
class SecretDialog extends ConsumerStatefulWidget {
  /// '' = a global secret; otherwise the project's id.
  final String projectId;
  final VaultSecret? existing;

  /// Opens an edit with the value field focused ("Replace value").
  final bool focusValue;
  const SecretDialog({
    super.key,
    this.projectId = '',
    this.existing,
    this.focusValue = false,
  });
  @override
  ConsumerState<SecretDialog> createState() => _SecretDialogState();
}

class _SecretDialogState extends ConsumerState<SecretDialog> {
  late final name = TextEditingController(text: widget.existing?.name ?? '');
  late final description = TextEditingController(
    text: widget.existing?.description ?? '',
  );
  final value = TextEditingController();
  final valueFocus = FocusNode();
  late bool expose = widget.existing?.expose ?? true;
  bool saving = false;
  String? error;

  bool get isEdit => widget.existing != null;

  @override
  void initState() {
    super.initState();
    if (widget.focusValue) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) valueFocus.requestFocus();
      });
    }
  }

  @override
  void dispose() {
    name.dispose();
    description.dispose();
    value.clear();
    value.dispose();
    valueFocus.dispose();
    super.dispose();
  }

  /// Validation text for the form, or null when it can be sent.
  String? _invalid() {
    if (!isEdit) {
      final n = secretNameError(name.text.trim());
      if (n != null) return n;
    }
    return secretValueError(value.text);
  }

  Future<void> _save() async {
    final bad = _invalid();
    if (bad != null) {
      setState(() => error = bad);
      return;
    }
    setState(() {
      saving = true;
      error = null;
    });
    final api = ref.read(apiProvider);
    final scope = widget.projectId;
    try {
      if (isEdit) {
        final e = widget.existing!;
        final body = updateSecretBody(
          description: description.text.trim() != e.description
              ? description.text
              : null,
          expose: expose != e.expose ? expose : null,
          value: value.text,
        );
        if (body.isEmpty) {
          if (mounted) Navigator.pop(context);
          return;
        }
        await api.updateSecret(e.id, body);
        value.clear();
        if (!mounted) return;
        ref.invalidate(secretsProvider(scope));
        Navigator.pop(context);
        toast(context, 'Saved ${e.name}');
      } else {
        final n = name.text.trim();
        await api.createSecret(
          createSecretBody(
            name: n,
            description: description.text,
            expose: expose,
            value: value.text,
          ),
          project: scope.isEmpty ? null : scope,
        );
        value.clear();
        if (!mounted) return;
        ref.invalidate(secretsProvider(scope));
        Navigator.pop(context);
        toast(context, 'Added $n');
      }
    } on ApiException catch (e) {
      // the node's sentence (409 name taken, 400 bad or reserved name); the form stays open for a fix
      if (!mounted) return;
      setState(() {
        saving = false;
        error = null;
      });
      toast(context, e.message, error: true);
    } catch (_) {
      if (!mounted) return;
      setState(() {
        saving = false;
        error = 'Could not save the secret. Try again.';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = widget.existing;
    return AlertDialog(
      key: const ValueKey('secret-dialog'),
      title: Text(isEdit ? 'Edit ${e!.name}' : 'Add secret'),
      content: SizedBox(
        width: 440,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (!isEdit)
              Labeled(
                'Name',
                TextField(
                  key: const ValueKey('secret-name'),
                  controller: name,
                  style: mono,
                  autocorrect: false,
                  decoration: const InputDecoration(hintText: 'STRIPE_API_KEY'),
                  onChanged: (_) => setState(() => error = null),
                ),
              )
            else
              Labeled(
                'Name',
                Text(
                  e!.name,
                  key: const ValueKey('secret-name-fixed'),
                  style: mono,
                ),
              ),
            const SizedBox(height: 10),
            Labeled(
              'Description',
              TextField(
                key: const ValueKey('secret-description'),
                controller: description,
                decoration: const InputDecoration(hintText: 'What it is for'),
              ),
            ),
            const SizedBox(height: 4),
            SwitchListTile(
              key: const ValueKey('secret-expose'),
              value: expose,
              onChanged: saving ? null : (v) => setState(() => expose = v),
              title: const Text('Expose to cats'),
              subtitle: const Text(
                'Off keeps the value stored without giving it to cats.',
                style: TextStyle(color: C.dim, fontSize: 11.5),
              ),
              dense: true,
              contentPadding: EdgeInsets.zero,
            ),
            const SizedBox(height: 6),
            Labeled(
              isEdit ? 'Replace value (optional)' : 'Value (optional)',
              TextField(
                key: const ValueKey('secret-value'),
                controller: value,
                focusNode: valueFocus,
                obscureText: true,
                enableSuggestions: false,
                autocorrect: false,
                decoration: InputDecoration(
                  hintText: isEdit
                      ? 'Leave empty to keep the stored value'
                      : 'Paste the value',
                ),
                onChanged: (_) => setState(() => error = null),
              ),
            ),
            const SizedBox(height: 6),
            Text(
              widget.projectId.isEmpty
                  ? 'Global: every project\'s cats get it, unless the project has its own secret with this name.'
                  : 'Only this project\'s cats get it. It overrides a global secret with the same name.',
              style: const TextStyle(color: C.dim, fontSize: 11.5),
            ),
            if (error != null) ...[
              const SizedBox(height: 10),
              Text(
                error!,
                key: const ValueKey('secret-error'),
                style: const TextStyle(color: C.bad, fontSize: 12),
              ),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: saving ? null : () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          key: const ValueKey('secret-save'),
          onPressed: saving ? null : _save,
          child: saving
              ? const SizedBox(
                  width: 16,
                  height: 16,
                  child: CircularProgressIndicator(strokeWidth: 2),
                )
              : Text(isEdit ? 'Save' : 'Add'),
        ),
      ],
    );
  }
}
