import 'package:meowstro/models/json.dart';

/// A vault secret (docs/api.md "Vault"). The value is write-only: it is never sent back, so none is held here.
/// [projectId] empty = a global secret; otherwise the project's own. [mode] is how it reaches a cat: `on_demand`
/// (fetched with `meowstro secret`), `ask` (fetched after the user allows it) or `auto` (in the env at spawn).
/// [kittens] false denies agent-kind cats.
class VaultSecret {
  final String id, projectId, name, description, mode;
  final bool expose, kittens, hasValue;
  final int updatedAt;
  const VaultSecret({
    required this.id,
    this.projectId = '',
    required this.name,
    this.description = '',
    this.expose = true,
    this.mode = 'on_demand',
    this.kittens = true,
    this.hasValue = false,
    this.updatedAt = 0,
  });
  factory VaultSecret.fromJson(Json j) => VaultSecret(
    id: jStr(j['id']),
    projectId: jStr(j['project_id']),
    name: jStr(j['name']),
    description: jStr(j['description']),
    expose: j['expose'] is bool ? j['expose'] as bool : true,
    mode: jStr(j['mode']).isEmpty ? 'on_demand' : jStr(j['mode']),
    kittens: j['kittens'] is bool ? j['kittens'] as bool : true,
    hasValue: j['has_value'] == true,
    updatedAt: jInt(j['updated_at']),
  );
}

/// One entry of a secret's access log (`GET /secrets/{id}/access`): which cat asked, why, and what happened.
/// Never a value.
class VaultAccess {
  final String id, name, agentId, agentName, reason, outcome, why;
  final bool asked;
  final int at;
  const VaultAccess({
    required this.id,
    required this.name,
    this.agentId = '',
    this.agentName = '',
    this.reason = '',
    required this.outcome,
    this.why = '',
    this.asked = false,
    this.at = 0,
  });
  bool get granted => outcome == 'granted';
  factory VaultAccess.fromJson(Json j) => VaultAccess(
    id: jStr(j['id']),
    name: jStr(j['name']),
    agentId: jStr(j['agent_id']),
    agentName: jStr(j['agent_name']),
    reason: jStr(j['reason']),
    outcome: jStr(j['outcome']),
    why: jStr(j['why']),
    asked: j['asked'] == true,
    at: jInt(j['at']),
  );
}
