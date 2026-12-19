import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/git_kind_icon.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/form_helpers.dart';
import 'package:meowstro/ui/theme.dart';

/// Where to create the token and which scopes it needs, per kind.
String tokenHelp(String kind) => kind == 'gitlab'
    ? 'Create it under GitLab → Preferences → Access tokens, with the api scope.'
    : 'Create it at github.com → Settings → Developer settings → Personal access tokens: a classic token with the repo scope, or a fine-grained token with Contents and Pull requests read/write.';

/// Add (when [existing] is null) or edit a repo credential. The token is never kept after saving or closing.
class RepoCredentialDialog extends ConsumerStatefulWidget {
  final GitCredential? existing;
  const RepoCredentialDialog({super.key, this.existing});
  @override
  ConsumerState<RepoCredentialDialog> createState() => _RepoCredentialDialogState();
}

class _RepoCredentialDialogState extends ConsumerState<RepoCredentialDialog> {
  late String kind = widget.existing?.kind ?? 'github';
  late final label = TextEditingController(text: widget.existing?.label ?? '');
  late final host = TextEditingController(text: widget.existing?.host.isNotEmpty == true ? widget.existing!.host : GitCredential.defaultHost(kind));
  final token = TextEditingController();
  bool saving = false;
  String? error;

  bool get isEdit => widget.existing != null;

  @override
  void dispose() {
    label.dispose();
    host.dispose();
    token.dispose();
    super.dispose();
  }

  Json? _body() {
    final l = label.text.trim();
    final t = token.text.trim();
    if (isEdit) {
      final e = widget.existing!;
      return {if (l.isNotEmpty && l != e.label) 'label': l, if (t.isNotEmpty) 'token': t};
    }
    if (t.isEmpty) return null;
    return {
      'kind': kind,
      'label': l.isEmpty ? (kind == 'gitlab' ? 'GitLab' : 'GitHub') : l,
      if (kind == 'gitlab') 'host': host.text.trim(),
      'token': t,
    };
  }

  Future<void> _save() async {
    final body = _body();
    if (body == null) {
      setState(() => error = isEdit ? null : 'Paste a token first.');
      return;
    }
    if (body.isEmpty) {
      Navigator.pop(context);
      return;
    }
    setState(() {
      saving = true;
      error = null;
    });
    final api = ref.read(apiProvider);
    try {
      final c = isEdit ? await api.patchGitCredential(widget.existing!.id, body) : await api.createGitCredential(body);
      token.clear();
      ref.invalidate(gitCredentialsProvider);
      ref.invalidate(projectsProvider);
      if (!mounted) return;
      Navigator.pop(context);
      toast(context, isEdit ? 'Saved ${c.label}' : 'Added @${c.username} on ${c.host}');
    } catch (e) {
      if (mounted) {
        setState(() {
          saving = false;
          error = apiErrorText(e);
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final gitlab = kind == 'gitlab';
    return AlertDialog(
      key: const ValueKey('repo-cred-dialog'),
      title: Text(isEdit ? 'Edit ${widget.existing!.label}' : 'Add repo credential'),
      content: SizedBox(
        width: 440,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (!isEdit) ...[
              Labeled('Kind', dropdownField<String>(kind, const [('github', 'GitHub'), ('gitlab', 'GitLab')], (v) => setState(() {
                    kind = v ?? 'github';
                    host.text = GitCredential.defaultHost(kind);
                  }), leadingOf: (k) => GitKindIcon(k))),
              const SizedBox(height: 10),
            ],
            Labeled('Label', TextField(key: const ValueKey('repo-cred-label'), controller: label, decoration: const InputDecoration(hintText: 'work-gitlab'))),
            if (gitlab && !isEdit) ...[
              const SizedBox(height: 10),
              Labeled('GitLab host', TextField(key: const ValueKey('repo-cred-host'), controller: host, decoration: const InputDecoration(hintText: 'gitlab.com'))),
            ],
            const SizedBox(height: 10),
            Labeled(
              isEdit ? 'New token (optional)' : 'Personal access token',
              TextField(
                key: const ValueKey('repo-cred-token'),
                controller: token,
                obscureText: true,
                enableSuggestions: false,
                autocorrect: false,
                decoration: InputDecoration(hintText: isEdit ? 'Leave empty to keep the current token' : 'Paste the token'),
              ),
            ),
            const SizedBox(height: 6),
            Text(isEdit ? 'A new token must belong to @${widget.existing!.username}. The token is stored on this node and never shown again.' : tokenHelp(kind), style: const TextStyle(color: C.dim, fontSize: 11.5)),
            if (error != null) ...[
              const SizedBox(height: 10),
              Text(error!, key: const ValueKey('repo-cred-error'), style: const TextStyle(color: C.bad, fontSize: 12)),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(onPressed: saving ? null : () => Navigator.pop(context), child: const Text('Cancel')),
        FilledButton(
          key: const ValueKey('repo-cred-save'),
          onPressed: saving ? null : _save,
          child: saving ? const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)) : Text(isEdit ? 'Save' : 'Add'),
        ),
      ],
    );
  }
}
