import 'package:meowstro/models/json.dart';
import 'package:meowstro/models/project.dart';

class Agent {
  final String id, name, kind, avatarSeed, projectId, parentId, parentName, nodeId, nodeName, accountId, accountLabel, status, statusText, branch, worktreePath, context;
  final List<String> projectIds;
  /// False when the cat's provider cannot take images; true when the backend does not say (older backends).
  final bool supportsImages;
  final Json settings;
  final Changes changes;
  final int tasksRunning, createdAt;
  /// Tokens of the cat's last model call (its context size); 0 = unknown.
  final int contextTokens;
  /// AI credits of the cat's recorded turns (last 90 days; Copilot only); null when no turn reported credits.
  final double? creditsTotal;
  /// Cost-weighted tokens of the cat's recorded turns (input 1, output 5, cache read 0.1, cache write 1.25; last 90 days); 0 = none.
  final int weightedTokens;
  /// The model's context window in tokens; 0 = unknown (clients assume [kContextWindowTokens]).
  final int contextWindow;
  /// Runs on another node (the owner, [nodeName]): read-only here; see docs/api.md "Replicas are read-only".
  final bool replica;
  /// The janitor flagged this done kitten: unlanded commits waiting for a while (its Purrvisor was told once).
  final bool readyToLand;
  /// Why a spawn without an account picked [accountId] (`account_choice.reason`); only on the spawn response.
  final String accountChoiceReason;
  const Agent({required this.id, required this.name, this.kind = 'agent', String? avatarSeed, this.projectId = '', this.projectIds = const [], this.parentId = '', this.parentName = '', this.supportsImages = true, this.nodeId = '', this.nodeName = '', this.accountId = '', this.accountLabel = '', this.status = 'idle', this.statusText = '', this.branch = '', this.worktreePath = '', this.context = '', this.settings = const {}, this.changes = const Changes(), this.tasksRunning = 0, this.createdAt = 0, this.contextTokens = 0, this.creditsTotal, this.weightedTokens = 0, this.contextWindow = 0, this.replica = false, this.readyToLand = false, this.accountChoiceReason = ''})
      : avatarSeed = avatarSeed ?? id;
  bool get isPurrvisor => kind == 'purrvisor';
  /// Started without a project: works in a scratch dir and can attach to any project later.
  bool get isScratch => !isPurrvisor && settings['cwd'] == 'scratch';
  String get model => (settings['model'] ?? '').toString();
  String get effort => (settings['effort'] ?? '').toString();
  String get contextSize => (settings['context_size'] ?? '').toString();
  /// Allow-list chosen when a Purrvisor spawned this kitten (null = not set; then [disabledToys] or the Toybox defaults apply).
  Set<String>? get enabledToys => settings['enabled_toys'] is List ? jStrs(settings['enabled_toys']).toSet() : null;
  Set<String>? get disabledToys => settings['disabled_toys'] is List ? jStrs(settings['disabled_toys']).toSet() : null;
  factory Agent.fromJson(Json j) => Agent(
        id: jStr(j['id']),
        name: jStr(j['name']),
        kind: jStr(j['kind'], 'agent'),
        avatarSeed: jStr(j['avatar_seed']).isEmpty ? jStr(j['id']) : jStr(j['avatar_seed']),
        projectId: jStr(j['project_id']),
        projectIds: jStrs(j['project_ids']),
        parentId: jStr(j['parent_id']),
        parentName: jStr(j['parent_name']),
        supportsImages: j['supports_images'] != false,
        nodeId: jStr(j['node_id']),
        nodeName: jStr(j['node_name']),
        accountId: jStr(j['account_id']),
        accountLabel: jStr(j['account_label']),
        status: jStr(j['status'], 'idle'),
        statusText: jStr(j['status_text']),
        branch: jStr(j['branch']),
        worktreePath: jStr(j['worktree_path']),
        context: jStr(j['context']),
        settings: jMap(j['settings']),
        changes: Changes.fromJson(jMap(j['changes'])),
        tasksRunning: jInt(j['tasks_running']),
        createdAt: jInt(j['created_at']),
        contextTokens: jInt(j['context_tokens']),
        weightedTokens: jInt(j['weighted_tokens']),
        creditsTotal: j['credits_total'] is num ? (j['credits_total'] as num).toDouble() : null,
        contextWindow: jInt(j['context_window']),
        replica: j['replica'] == true,
        readyToLand: j['ready_to_land'] == true,
        accountChoiceReason: jStr(jMap(j['account_choice'])['reason']),
      );
}
