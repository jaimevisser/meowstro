// Hand-written models mirroring docs/api.md. All keys are snake_case.
typedef Json = Map<String, dynamic>;

String jStr(dynamic v, [String d = '']) => v == null ? d : v.toString();
int jInt(dynamic v, [int d = 0]) => v is num ? v.toInt() : (int.tryParse(jStr(v)) ?? d);
double jDouble(dynamic v, [double d = 0]) => v is num ? v.toDouble() : (double.tryParse(jStr(v)) ?? d);
List<T> jList<T>(dynamic v, T Function(Json) f) =>
    v is List ? v.whereType<Map>().map((e) => f(Map<String, dynamic>.from(e))).toList() : <T>[];
List<String> jStrs(dynamic v) => v is List ? v.map((e) => e.toString()).toList() : <String>[];
Json jMap(dynamic v) => v is Map ? Map<String, dynamic>.from(v) : <String, dynamic>{};
