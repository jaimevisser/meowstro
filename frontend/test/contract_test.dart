// The Dart models against docs/contract/api.json, the contract generated from the Go types (docs/api.md "Contract").
//
// For every model in lib/models: fromJson on a sample with every contract property must read no key the contract
// lacks (a renamed Go field, or a Dart typo), fromJson on a sample with only the required properties must not throw
// (optionality), the jStr/jInt/jDouble/jList/jMap helper a fromJson uses for a key must fit the key's JSON type, and a
// toJson must write only contract keys with fitting types. The WS event handlers must cover exactly the contract's
// event types.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/home.dart';

import 'contract/contract.dart';

/// A Dart model and the contract schema(s) it parses: `<pkg>.<Type>` from $defs, or `<pkg>.<Type>#<prop>` for an
/// inline struct under a property (or `raw:<field>` for a raw JSON field the contract names in raw_fields).
class Model {
  final List<String> schemas;
  final Object Function(Json) fromJson;
  final Json Function(Object)? toJson;
  const Model(this.schemas, this.fromJson, {this.toJson});
}

final models = <String, Model>{
  'Account': const Model(['store.Account'], Account.fromJson),
  'AccountNode': const Model(['store.AccountNode'], AccountNode.fromJson),
  'NodeCredential': const Model(['api.nodeCredentialResponse'], NodeCredential.fromJson),
  'LoginMethod': const Model(['core.LoginMethod'], LoginMethod.fromJson),
  'ModelOption': const Model(['core.ModelInfo'], ModelOption.fromJson),
  'ProviderInfo': const Model(['core.ProviderInfo'], ProviderInfo.fromJson),
  'InstallResult': const Model(['core.InstallResult'], InstallResult.fromJson),
  'Agent': const Model(['store.Agent'], Agent.fromJson),
  'AssignmentCheck': const Model(['store.AssignmentCheck'], AssignmentCheck.fromJson),
  'AssignmentAck': const Model(['store.AssignmentAck'], AssignmentAck.fromJson),
  'AssignmentEvidence': const Model(['store.AssignmentEvidence'], AssignmentEvidence.fromJson),
  'DeclaredRequirement': const Model(['store.Requirement'], DeclaredRequirement.fromJson),
  'AssignmentReview': const Model(['store.AssignmentReview'], AssignmentReview.fromJson),
  'Assignment': const Model(['store.Assignment'], Assignment.fromJson),
  'RequirementState': const Model(['core.RequirementState'], RequirementState.fromJson),
  'Completion': const Model(['core.Completion'], Completion.fromJson),
  'ReviewResult': const Model(['core.ReviewResult'], ReviewResult.fromJson),
  'VerificationCheck': const Model(['core.CheckStatus'], VerificationCheck.fromJson),
  'Verification': const Model(['core.Verification'], Verification.fromJson),
  'IssueRef': Model(['store.IssueLink'], IssueRef.fromJson, toJson: (o) => (o as IssueRef).toJson()),
  'LostClaim': Model(['store.LostClaim'], LostClaim.fromJson, toJson: (o) => (o as LostClaim).toJson()),
  'BacklogItem': Model(['store.BacklogItem'], BacklogItem.fromJson, toJson: (o) => (o as BacklogItem).toJson()),
  'Backlog': Model(['core.Backlog'], Backlog.fromJson, toJson: (o) => (o as Backlog).toJson()),
  'BacklogClaim': const Model(['api.backlogClaimResponse'], BacklogClaim.fromJson),
  'BacklogNext': const Model(['api.backlogNextResponse'], BacklogNext.fromJson),
  'BalanceSuggestion': const Model(['core.Suggestion'], BalanceSuggestion.fromJson),
  'BalanceSkipped': const Model(['core.Skipped'], BalanceSkipped.fromJson),
  'BalanceExplain': const Model(['api.suggestionsExplainResponse'], BalanceExplain.fromJson),
  'StorageCategory': const Model(['core.StorageCategory'], StorageCategory.fromJson),
  'StorageSettings': Model(['core.StorageSettings'], StorageSettings.fromJson, toJson: (o) => (o as StorageSettings).toJson()),
  'BackupFile': const Model(['deploy.BackupFile'], BackupFile.fromJson),
  'WorktreeStatus': const Model(['core.WorktreeStatus'], WorktreeStatus.fromJson),
  'RemovedWorktree': const Model(['core.RemovedWorktree'], RemovedWorktree.fromJson),
  'WorktreeSweep': const Model(['core.WorktreeSweep'], WorktreeSweep.fromJson),
  'WorktreeReport': const Model(['core.WorktreeReport'], WorktreeReport.fromJson),
  'StoragePlan': const Model(['core.StoragePlan'], StoragePlan.fromJson),
  'StorageUsage': const Model(['core.StorageUsage'], StorageUsage.fromJson),
  'PruneResult': const Model(['deploy.PruneResult'], PruneResult.fromJson),
  'StorageCleanup': const Model(['core.StorageCleanup'], StorageCleanup.fromJson),
  'BalanceSettings': Model(['core.BalanceConfig'], BalanceSettings.fromJson, toJson: (o) => (o as BalanceSettings).toJson()),
  'Boop': const Model(['store.Boop'], Boop.fromJson),
  'CanvasItem': const Model(['store.CanvasItem'], CanvasItem.fromJson),
  'CanvasEdge': const Model(['store.CanvasEdge'], CanvasEdge.fromJson),
  'CanvasData': const Model(['api.canvasResponse'], CanvasData.fromJson),
  'CatRef': const Model(['store.CatRef'], CatRef.fromJson),
  'CatMessage': const Model(['store.CatMessage'], CatMessage.fromJson),
  'Command': const Model(['core.Command'], Command.fromJson),
  'ContextLayer': const Model(['core.ContextLayer'], ContextLayer.fromJson),
  'AgentContext': const Model(['core.ContextView'], AgentContext.fromJson),
  'ApiEvent': const Model(['store.Event'], ApiEvent.fromJson),
  'FeedItem': const Model(['store.FeedItem'], FeedItem.fromJson),
  'TreeEntry': const Model(['gitx.TreeEntry'], TreeEntry.fromJson),
  'ProjectFile': const Model(['gitx.FileContent'], ProjectFile.fromJson),
  'FileChange': const Model(['gitx.File', 'gitx.CommitFile'], FileChange.fromJson),
  'ChangeSet': const Model(['core.AgentChangeLayers'], ChangeSet.fromJson),
  'DiffResult': const Model(['api.diffResponse'], DiffResult.fromJson),
  'GithubRepo': const Model(['core.GHRepo'], GithubRepo.fromJson),
  'GitCommit': const Model(['gitx.GraphCommit'], GitCommit.fromJson),
  'GitGraph': const Model(['core.ProjectGraphResult'], GitGraph.fromJson),
  'GitRefs': const Model(['core.ProjectRefsResult'], GitRefs.fromJson),
  'CommitDetail': const Model(['gitx.CommitDetail'], CommitDetail.fromJson),
  'CommitDiff': const Model(['core.ProjectCommitDiffResult'], CommitDiff.fromJson),
  'GitCredential': const Model(['store.GitCredential'], GitCredential.fromJson),
  'IssueSync': Model(['issuesync.Status'], IssueSync.fromJson, toJson: (o) => (o as IssueSync).toJson()),
  'LogEntry': const Model(['core.LogEntry'], LogEntry.fromJson),
  'ManualSummary': const Model(['core.ManualInfo'], ManualSummary.fromJson),
  'Manual': const Model(['core.ManualInfo'], Manual.fromJson),
  'LocalSetup': const Model(['localmodel.SetupInfo'], LocalSetup.fromJson),
  'LocalInstalled': const Model(['localmodel.ModelInfo'], LocalInstalled.fromJson),
  'LocalSuggestion': const Model(['localmodel.Suggestion'], LocalSuggestion.fromJson),
  'LocalModelStatus': const Model(['localmodel.Status'], LocalModelStatus.fromJson),
  'LocalPullEvent': const Model(['localmodel.PullStatus'], LocalPullEvent.fromJson),
  'LoginAction': const Model(['core.LoginAction'], LoginAction.fromJson),
  'Login': const Model(['core.Login'], Login.fromJson),
  'McpServer': const Model(['core.McpServerView'], McpServer.fromJson),
  'Message': const Model(['store.Message'], Message.fromJson),
  'NodeCaps': const Model(['raw:store.Node.capabilities'], NodeCaps.fromJson),
  'MNode': const Model(['store.Node'], MNode.fromJson),
  'Replica': const Model(['store.Replica'], Replica.fromJson),
  'Project': const Model(['store.Project'], Project.fromJson),
  'Changes': const Model(['store.Changes'], Changes.fromJson),
  'SearchHit': const Model(['store.SearchHit'], SearchHit.fromJson),
  'ProjectSearchResult': const Model(['core.ProjectSearchResult'], ProjectSearchResult.fromJson),
  'VaultSecret': const Model(['store.VaultSecret'], VaultSecret.fromJson),
  'VaultAccess': const Model(['store.VaultAccess'], VaultAccess.fromJson),
  'ToolStat': const Model(['api.statTool'], ToolStat.fromJson),
  'ToolTotals': const Model(['api.toolTotals'], ToolTotals.fromJson),
  'ToolStats': const Model(['api.toolStatsResponse'], ToolStats.fromJson),
  'SyncStatus': const Model(['core.SyncStatusView'], SyncStatus.fromJson),
  'SyncPeer': const Model(['core.SyncPeerStatus'], SyncPeer.fromJson),
  'SyncSecrets': const Model(['core.SecretsStatus'], SyncSecrets.fromJson),
  'SyncOps': const Model(['core.SyncPeerStatus#ops'], SyncOps.fromJson),
  'SyncRepo': const Model(['core.SyncRepoStatus'], SyncRepo.fromJson),
  'ParkedChange': const Model(['store.ParkedOp'], ParkedChange.fromJson),
  'SyncMemory': const Model(['core.SyncPeerStatus#memory'], SyncMemory.fromJson),
  'TaskInfo': const Model(['store.Task'], TaskInfo.fromJson),
  'TaskSlots': const Model(['core.TaskSlots'], TaskSlots.fromJson),
  'KeepAwakeSettings': Model(['api.keepAwakeResponse'], KeepAwakeSettings.fromJson, toJson: (o) => (o as KeepAwakeSettings).toJson()),
  'TaskLimits': Model(['api.taskLimitsResponse'], TaskLimits.fromJson, toJson: (o) => (o as TaskLimits).toJson()),
  'Toy': const Model(['mcp.Toy'], Toy.fromJson),
  'ToyCatalog': const Model(['api.toysResponse'], ToyCatalog.fromJson),
  'UsageWindow': const Model(['store.UsageWindow'], UsageWindow.fromJson),
  'Usage': const Model(['store.Usage'], Usage.fromJson),
  'WorkReceipt': const Model(['core.WorkReceipt'], WorkReceipt.fromJson),
  'WorkItem': const Model(['store.WorkItem'], WorkItem.fromJson),
  'WorkQueue': const Model(['core.WorkQueue'], WorkQueue.fromJson),
  'WorkerCaps': const Model(['core.WorkerAdvert'], WorkerCaps.fromJson),
  'WorkerSettings': Model(['core.WorkerConfig'], WorkerSettings.fromJson, toJson: (o) => (o as WorkerSettings).toJson()),
};

/// Models whose JSON has no Go type the contract can describe, and why (docs/api.md "Contract", gaps).
const untyped = <String, String>{
  'ContentPart': 'store.Message.content is raw JSON (provider-specific parts)',
  'SourceRef': 'store.WorkItem.source_ref is raw JSON stored as the client sent it',
};

/// Reads whose helper does not match the contract type but work as intended, and why. Keep this short: a new entry
/// is a decision, not a way to silence the test.
const knownDrift = <String, String>{
};

void main() {
  final c = Contract.load();

  Map<String, dynamic> schemaOf(String ref) {
    if (ref.startsWith('raw:')) {
      final raw = (c.raw['raw_fields'] as Map)[ref.substring(4)];
      if (raw == null) throw StateError('no raw field ${ref.substring(4)} in docs/contract/api.json');
      return (raw as Map).cast<String, dynamic>();
    }
    final parts = ref.split('#');
    var s = c.def(parts.first);
    for (final p in parts.skip(1)) {
      final next = c.props(s)[p];
      if (next == null) throw StateError('$ref: no property $p');
      s = (next as Map).cast<String, dynamic>();
    }
    return c.resolve(s);
  }

  test('every model in lib/models is checked against the contract (or listed as untyped)', () {
    final declared = <String>{};
    for (final f in Directory('lib/models').listSync().whereType<File>().where((f) => f.path.endsWith('.dart'))) {
      declared.addAll(RegExp(r'factory (\w+)\.fromJson\(').allMatches(f.readAsStringSync()).map((m) => m.group(1)!));
    }
    expect(declared.length, greaterThan(80), reason: 'the scan of lib/models found too few models');
    final missing = declared.difference({...models.keys, ...untyped.keys});
    expect(missing, isEmpty, reason: 'add these models to `models` in test/contract_test.dart (or to `untyped`, with why)');
    final stale = {...models.keys, ...untyped.keys}.difference(declared);
    expect(stale, isEmpty, reason: 'no such model in lib/models');
  });

  for (final e in models.entries) {
    for (final ref in e.value.schemas) {
      test('${e.key} reads only $ref keys', () {
        final s = schemaOf(ref);
        final props = c.props(s);
        expect(props, isNotEmpty, reason: '$ref has no properties: the Go side is a map or raw JSON');
        final full = RecordingMap(c.sample(s) as Map<String, dynamic>);
        e.value.fromJson(full);
        final unknown = full.read.difference(props.keys.toSet());
        expect(unknown, isEmpty, reason: '${e.key}.fromJson reads keys $ref does not have (renamed or removed in Go?)');
        expect(full.read, isNotEmpty, reason: '${e.key}.fromJson reads nothing');
        // optionality: only the always-present keys
        e.value.fromJson(c.sample(s, full: false) as Map<String, dynamic>);
      });
    }
  }

  test('fromJson helpers fit the contract types', () {
    final problems = <String>[];
    final sources = {for (final f in Directory('lib/models').listSync().whereType<File>().where((f) => f.path.endsWith('.dart'))) f.path: f.readAsStringSync()};
    for (final e in models.entries) {
      final src = sources.values.firstWhere((s) => s.contains('factory ${e.key}.fromJson('));
      final start = src.indexOf('factory ${e.key}.fromJson(');
      final sig = RegExp(r'fromJson\((?:Json|Map<String, dynamic>) (\w+)\)').firstMatch(src.substring(start))!;
      final v = sig.group(1)!;
      final rest = src.substring(start + sig.end);
      final end = RegExp(r'\n\s*(factory |class |Json toJson|@override|static |[A-Z]\w* get |bool get |String get |int get )').firstMatch(rest);
      final body = end == null ? rest : rest.substring(0, end.start);
      final props = c.props(schemaOf(e.value.schemas.first));
      for (final m in RegExp('(jStr|jInt|jDouble|jStrs|jList|jMap)\\(\\s*$v\\[\'(\\w+)\'\\]').allMatches(body)) {
        final helper = m.group(1)!, key = m.group(2)!;
        final ps = props[key];
        if (ps == null) continue; // a fallback key for older nodes; the read check covers keys that matter
        final t = c.typeOf((ps as Map).cast<String, dynamic>());
        final ok = switch (helper) {
          'jStr' => t == 'string' || t == '',
          'jInt' => t == 'integer' || t == '',
          'jDouble' => t == 'number' || t == 'integer' || t == '',
          'jStrs' || 'jList' => t == 'array' || t == '',
          _ => t == 'object' || t == '',
        };
        if (!ok && !knownDrift.containsKey("${e.key}: $helper($v['$key'])")) {
          problems.add('${e.key}: $helper($v[\'$key\']) but the contract says $key is ${t.isEmpty ? 'any' : t}');
        }
      }
      for (final m in RegExp('$v\\[\'(\\w+)\'\\] == true').allMatches(body)) {
        final ps = props[m.group(1)!];
        if (ps == null) continue;
        final t = c.typeOf((ps as Map).cast<String, dynamic>());
        if (t != 'boolean' && t != '') problems.add('${e.key}: ${m.group(1)} read as a bool but the contract says $t');
      }
    }
    expect(problems, isEmpty);
  });

  for (final e in models.entries.where((e) => e.value.toJson != null)) {
    test('${e.key}.toJson writes only contract keys with contract types', () {
      final s = schemaOf(e.value.schemas.first);
      final props = c.props(s);
      final out = e.value.toJson!(e.value.fromJson(c.sample(s) as Map<String, dynamic>));
      for (final kv in out.entries) {
        final ps = props[kv.key];
        expect(ps, isNotNull, reason: '${e.key}.toJson writes ${kv.key}, not in ${e.value.schemas.first}');
        final t = c.typeOf((ps as Map).cast<String, dynamic>());
        final v = kv.value;
        final ok = v == null ||
            switch (t) {
              'string' => v is String,
              'integer' => v is int,
              'number' => v is num,
              'boolean' => v is bool,
              'array' => v is List,
              'object' => v is Map,
              _ => true,
            };
        expect(ok, isTrue, reason: '${e.key}.toJson writes ${kv.key} as ${v.runtimeType}; the contract says $t');
      }
    });
  }

  test('the WS event handlers cover exactly the contract event types', () {
    final contractTypes = c.eventTypes.toSet();
    expect(contractTypes.length, greaterThan(30));
    expect(liveSyncHandlers.keys.toSet().difference(contractTypes), isEmpty, reason: 'handlers for events the node never sends');
    expect(contractTypes.difference(liveSyncHandlers.keys.toSet()), isEmpty, reason: 'add these event types to liveSyncHandlers in lib/ui/home.dart');
  });
}
