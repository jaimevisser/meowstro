import 'package:meowstro/models/json.dart';

/// A vault secret (docs/api.md "Vault"). The value is write-only: it is never sent back, so none is held here.
/// [projectId] empty = a global secret; otherwise the project's own.
class VaultSecret {
  final String id, projectId, name, description;
  final bool expose, hasValue;
  final int updatedAt;
  const VaultSecret({
    required this.id,
    this.projectId = '',
    required this.name,
    this.description = '',
    this.expose = true,
    this.hasValue = false,
    this.updatedAt = 0,
  });
  factory VaultSecret.fromJson(Json j) => VaultSecret(
    id: jStr(j['id']),
    projectId: jStr(j['project_id']),
    name: jStr(j['name']),
    description: jStr(j['description']),
    expose: j['expose'] is bool ? j['expose'] as bool : true,
    hasValue: j['has_value'] == true,
    updatedAt: jInt(j['updated_at']),
  );
}
