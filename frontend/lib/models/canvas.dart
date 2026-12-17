import 'package:meowstro/models/json.dart';

class CanvasItem {
  final String id, projectId, type;
  final double x, y, w, h;
  final int z;
  final Json data;
  const CanvasItem({required this.id, this.projectId = '', required this.type, this.x = 0, this.y = 0, this.w = 260, this.h = 160, this.z = 0, this.data = const {}});
  CanvasItem copyWith({double? x, double? y, double? w, double? h, Json? data}) =>
      CanvasItem(id: id, projectId: projectId, type: type, x: x ?? this.x, y: y ?? this.y, w: w ?? this.w, h: h ?? this.h, z: z, data: data ?? this.data);
  factory CanvasItem.fromJson(Json j) => CanvasItem(
        id: jStr(j['id']),
        projectId: jStr(j['project_id']),
        type: jStr(j['type'], 'note'),
        x: jDouble(j['x']),
        y: jDouble(j['y']),
        w: jDouble(j['w'], 260),
        h: jDouble(j['h'], 160),
        z: jInt(j['z']),
        data: jMap(j['data']),
      );
}

class CanvasEdge {
  final String id, projectId, from, to, label;
  const CanvasEdge({required this.id, this.projectId = '', required this.from, required this.to, this.label = ''});
  factory CanvasEdge.fromJson(Json j) => CanvasEdge(id: jStr(j['id']), projectId: jStr(j['project_id']), from: jStr(j['from_item']), to: jStr(j['to_item']), label: jStr(j['label']));
}

class CanvasData {
  final List<CanvasItem> items;
  final List<CanvasEdge> edges;
  const CanvasData(this.items, this.edges);
  factory CanvasData.fromJson(Json j) => CanvasData(jList(j['items'], CanvasItem.fromJson), jList(j['edges'], CanvasEdge.fromJson));
}
