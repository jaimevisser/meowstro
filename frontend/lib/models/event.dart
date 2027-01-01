import 'package:meowstro/models/json.dart';

/// Frame from WS /ws/events.
class ApiEvent {
  final int id, at;
  final String type, agentId, projectId;
  final Json payload;
  const ApiEvent({required this.id, this.at = 0, required this.type, this.agentId = '', this.projectId = '', this.payload = const {}});
  factory ApiEvent.fromJson(Json j) => ApiEvent(
        id: jInt(j['id']),
        at: jInt(j['at']),
        type: jStr(j['type']),
        agentId: jStr(j['agent_id']),
        projectId: jStr(j['project_id']),
        payload: jMap(j['payload']),
      );
}
