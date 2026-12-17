import 'package:meowstro/models/json.dart';

class TaskInfo {
  final String id, agentId, name, command, cwd, state;
  final int? exitCode;
  final int startedAt, endedAt;
  const TaskInfo({required this.id, this.agentId = '', this.name = '', this.command = '', this.cwd = '', this.state = 'running', this.exitCode, this.startedAt = 0, this.endedAt = 0});
  bool get running => state == 'running';
  factory TaskInfo.fromJson(Json j) => TaskInfo(
        id: jStr(j['id']),
        agentId: jStr(j['agent_id']),
        name: jStr(j['name']),
        command: jStr(j['command']),
        cwd: jStr(j['cwd']),
        state: jStr(j['state'], 'running'),
        exitCode: j['exit_code'] == null ? null : jInt(j['exit_code']),
        startedAt: jInt(j['started_at']),
        endedAt: jInt(j['ended_at']),
      );
}
