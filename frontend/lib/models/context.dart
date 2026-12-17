import 'package:meowstro/models/json.dart';

/// One piece of a cat's context, in the order the provider receives it (`GET /agents/{id}/context`).
class ContextLayer {
  final String id, title, kind, source, delivery, text;
  final int bytes;
  final bool truncated;
  const ContextLayer({required this.id, required this.title, this.kind = 'node', this.source = '', this.delivery = '', this.text = '', this.bytes = 0, this.truncated = false});
  factory ContextLayer.fromJson(Json j) => ContextLayer(
        id: jStr(j['id']),
        title: jStr(j['title']),
        kind: jStr(j['kind'], 'node'),
        source: jStr(j['source']),
        delivery: jStr(j['delivery']),
        text: jStr(j['text']),
        bytes: jInt(j['bytes']),
        truncated: j['truncated'] == true,
      );
}

/// What feeds a cat's context: the layers, their total size and the estimated token count.
class AgentContext {
  final List<ContextLayer> layers;
  final int totalBytes, estTokens;
  const AgentContext({this.layers = const [], this.totalBytes = 0, this.estTokens = 0});
  factory AgentContext.fromJson(Json j) => AgentContext(
        layers: jList(j['layers'], ContextLayer.fromJson),
        totalBytes: jInt(j['total_bytes']),
        estTokens: jInt(j['est_tokens']),
      );
}
