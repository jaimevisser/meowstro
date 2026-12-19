import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/common/git_kind_icon.dart';
import 'package:meowstro/ui/settings/form_helpers.dart';

/// The project's repo credential: [value] null is automatic (match by host, else this machine's gh login).
/// [resolved] is the credential the backend actually uses, named in the automatic choice.
Widget repoCredentialPicker({
  required List<GitCredential> creds,
  required String? value,
  required GitCredential? resolved,
  required void Function(String?) onChanged,
}) {
  final auto = resolved == null ? "Automatic (this machine's gh login)" : 'Automatic (${resolved.label})';
  return dropdownField<String>(
    value,
    [for (final c in creds) (c.id, '${c.label} · ${c.kind == 'gitlab' ? 'GitLab' : 'GitHub'} · ${c.host}')],
    onChanged,
    none: auto,
    leadingOf: (id) => GitKindIcon(creds.where((c) => c.id == id).firstOrNull?.kind ?? ''),
  );
}
