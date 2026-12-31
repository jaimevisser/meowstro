import 'package:meowstro/models/json.dart';

/// A project's issue sync status (docs/api.md "Issue sync"): GET/PUT /projects/{id}/issue-sync, POST .../run and `issue_sync.updated`.
class IssueSync {
  final String projectId, label, state, assignee, provider, host, repo, lastError, gateMode, gateNote, writebackError;
  final bool enabled, commentBack, allowLabelOnly, truncated;

  /// Unix ms of the last run and of the last successful one (`last_ok`).
  final int lastRun, lastOkAt, imported, skipped, closed;
  const IssueSync({
    this.projectId = '',
    this.enabled = false,
    this.label = 'meowstro',
    this.state = 'open',
    this.assignee = '',
    this.commentBack = false,
    this.provider = '',
    this.host = '',
    this.repo = '',
    this.lastRun = 0,
    this.lastOkAt = 0,
    this.lastError = '',
    this.gateMode = '',
    this.gateNote = '',
    this.allowLabelOnly = false,
    this.truncated = false,
    this.imported = 0,
    this.skipped = 0,
    this.closed = 0,
    this.writebackError = '',
  });
  factory IssueSync.fromJson(Json j) => IssueSync(
    projectId: jStr(j['project_id']),
    enabled: j['enabled'] == true,
    label: jStr(j['label'], 'meowstro'),
    state: jStr(j['state'], 'open'),
    assignee: jStr(j['assignee']),
    commentBack: j['comment_back'] == true,
    provider: jStr(j['provider']),
    host: jStr(j['host']),
    repo: jStr(j['repo']),
    lastRun: jInt(j['last_run']),
    lastOkAt: jInt(j['last_ok']),
    lastError: jStr(j['last_error']),
    gateMode: jStr(j['gate_mode']),
    gateNote: jStr(j['gate_note']),
    allowLabelOnly: j['allow_label_only'] == true,
    truncated: j['truncated'] == true,
    imported: jInt(j['imported']),
    skipped: jInt(j['skipped']),
    closed: jInt(j['closed']),
    writebackError: jStr(j['writeback_error']),
  );
  Json toJson() => {
    'project_id': projectId,
    'enabled': enabled,
    'label': label,
    'state': state,
    'assignee': assignee,
    'comment_back': commentBack,
    'provider': provider,
    'host': host,
    'repo': repo,
    'last_run': lastRun,
    'last_ok': lastOkAt,
    'last_error': lastError,
    'gate_mode': gateMode,
    'gate_note': gateNote,
    'allow_label_only': allowLabelOnly,
    'truncated': truncated,
    'imported': imported,
    'skipped': skipped,
    'closed': closed,
    'writeback_error': writebackError,
  };

  /// The last run succeeded: the node sets last_ok to last_run when a run succeeds.
  bool get lastOk => lastRun > 0 && lastOkAt >= lastRun;
}
