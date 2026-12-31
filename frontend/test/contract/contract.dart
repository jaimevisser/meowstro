import 'dart:collection';
import 'dart:convert';
import 'dart:io';

/// docs/contract/api.json, generated from the Go types (`cd backend && go run ./cmd/gendocs`).
class Contract {
  final Map<String, dynamic> raw;
  Contract(this.raw);

  static Contract load() {
    var dir = Directory.current;
    while (!File('${dir.path}/docs/contract/api.json').existsSync()) {
      final up = dir.parent;
      if (up.path == dir.path) throw StateError('docs/contract/api.json not found above ${Directory.current.path}');
      dir = up;
    }
    return Contract(jsonDecode(File('${dir.path}/docs/contract/api.json').readAsStringSync()) as Map<String, dynamic>);
  }

  Map<String, dynamic> get defs => (raw[r'$defs'] as Map).cast<String, dynamic>();
  List<String> get eventTypes => [for (final e in raw['events'] as List) (e as Map)['type'] as String];

  /// The named schema, with a $ref followed.
  Map<String, dynamic> def(String name) {
    final d = defs[name];
    if (d == null) throw StateError('no schema "$name" in docs/contract/api.json');
    return (d as Map).cast<String, dynamic>();
  }

  Map<String, dynamic> resolve(Map<String, dynamic> s) {
    final ref = s[r'$ref'];
    return ref is String ? def(ref.substring(r'#/$defs/'.length)) : s;
  }

  Map<String, dynamic> props(Map<String, dynamic> s) => ((resolve(s)['properties'] as Map?) ?? const {}).cast<String, dynamic>();
  List<String> required(Map<String, dynamic> s) => [...((resolve(s)['required'] as List?) ?? const []).cast<String>()];

  /// A value for schema [s]: every property ([full]) or only the required ones. Strings are 's', numbers 1, and so
  /// on; recursion stops at [depth] 4.
  dynamic sample(Map<String, dynamic> s, {bool full = true, int depth = 0}) {
    s = resolve(s);
    switch (s['type']) {
      case 'string':
        return 's';
      case 'integer':
        return 1;
      case 'number':
        return 1.5;
      case 'boolean':
        return true;
      case 'array':
        return depth > 4 ? [] : [sample((s['items'] as Map).cast<String, dynamic>(), full: full, depth: depth + 1)];
      case 'object':
        final ps = props(s);
        final ap = s['additionalProperties'];
        if (ps.isEmpty && ap is Map) return depth > 4 ? {} : {'k': sample(ap.cast<String, dynamic>(), full: full, depth: depth + 1)};
        if (depth > 4) return <String, dynamic>{};
        final req = required(s);
        return <String, dynamic>{
          for (final e in ps.entries)
            if (full || req.contains(e.key)) e.key: sample((e.value as Map).cast<String, dynamic>(), full: full, depth: depth + 1),
        };
      default:
        return <String, dynamic>{}; // any
    }
  }

  /// The JSON type name of a property, following a $ref ('object' for a struct, '' for any).
  String typeOf(Map<String, dynamic> s) => (resolve(s)['type'] as String?) ?? '';
}

/// A JSON object that records every key read from it, present or not: what a fromJson consumes.
class RecordingMap extends MapBase<String, dynamic> {
  final Map<String, dynamic> inner;
  final Set<String> read = {};
  RecordingMap(this.inner);

  @override
  dynamic operator [](Object? key) {
    if (key is String) read.add(key);
    return inner[key];
  }

  @override
  bool containsKey(Object? key) {
    if (key is String) read.add(key);
    return inner.containsKey(key);
  }

  @override
  void operator []=(String key, dynamic value) => inner[key] = value;
  @override
  void clear() => inner.clear();
  @override
  Iterable<String> get keys => inner.keys;
  @override
  dynamic remove(Object? key) => inner.remove(key);
}
