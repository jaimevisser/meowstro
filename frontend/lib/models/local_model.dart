import 'package:meowstro/models/json.dart';

/// The local model (Ollama) as the setup endpoint describes it (docs/local-models.md, "Adding it").
class LocalSetup {
  final bool found;
  final String path, installHint, state;
  final List<LocalInstalled> models;
  final List<LocalSuggestion> suggested;
  const LocalSetup({this.found = false, this.path = '', this.installHint = 'brew install ollama', this.state = 'stopped', this.models = const [], this.suggested = const []});
  factory LocalSetup.fromJson(Json j) {
    final b = jMap(j['binary']);
    return LocalSetup(
      found: b['found'] == true,
      path: jStr(b['path']),
      installHint: jStr(b['install_hint'], 'brew install ollama'),
      state: jStr(j['state'], 'stopped'),
      models: jList(j['models'], LocalInstalled.fromJson),
      suggested: jList(j['suggested'], LocalSuggestion.fromJson),
    );
  }
}

class LocalInstalled {
  final String name;
  final int sizeBytes;
  final bool installed;
  const LocalInstalled({required this.name, this.sizeBytes = 0, this.installed = true});
  factory LocalInstalled.fromJson(Json j) => LocalInstalled(name: jStr(j['name']), sizeBytes: jInt(j['size_bytes']), installed: j['installed'] != false);
}

class LocalSuggestion {
  final String name, note;
  final double sizeGb;
  final bool installed;
  const LocalSuggestion({required this.name, this.sizeGb = 0, this.note = '', this.installed = false});
  factory LocalSuggestion.fromJson(Json j) => LocalSuggestion(name: jStr(j['name']), sizeGb: jDouble(j['size_gb']), note: jStr(j['note']), installed: j['installed'] == true);
}

/// `GET /local-model`: state of the server for the account that holds it (accountId null: no local-llm account).
class LocalModelStatus {
  final String accountId, state, model, error;
  final bool startedByUs;
  final int idleStopInSecs;
  const LocalModelStatus({this.accountId = '', this.state = 'stopped', this.model = '', this.error = '', this.startedByUs = false, this.idleStopInSecs = 0});
  factory LocalModelStatus.fromJson(Json j) => LocalModelStatus(
        accountId: jStr(j['account_id']),
        state: jStr(j['state'], 'stopped'),
        model: jStr(j['model']),
        error: jStr(j['error']),
        startedByUs: j['started_by_us'] == true,
        idleStopInSecs: jInt(j['idle_stop_in_secs']),
      );
}

/// WS `local_model.pull` payload.
class LocalPullEvent {
  final String model, state, error;
  final int completed, total;
  const LocalPullEvent({required this.model, required this.state, this.completed = 0, this.total = 0, this.error = ''});
  factory LocalPullEvent.fromJson(Json j) => LocalPullEvent(model: jStr(j['model']), state: jStr(j['state']), completed: jInt(j['completed']), total: jInt(j['total']), error: jStr(j['error']));
}
