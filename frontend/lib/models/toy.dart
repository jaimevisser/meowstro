import 'package:meowstro/models/json.dart';

/// A toy = one Meowstro MCP tool an agent can use.
class Toy {
  final String name, description, group;
  final bool purrvisorOnly, locked, builtin;
  final String providers; // for built-in toys: which providers have it
  const Toy({required this.name, this.description = '', this.group = 'Other', this.purrvisorOnly = false, this.locked = false, this.builtin = false, this.providers = ''});
  factory Toy.fromJson(Json j) => Toy(
      name: jStr(j['name']), description: jStr(j['description']), group: jStr(j['group'], 'Other'), purrvisorOnly: j['purrvisor_only'] == true, locked: j['locked'] == true, builtin: j['builtin'] == true, providers: jStr(j['providers']));
  /// Built-in toys carry "Label: description"; MCP toys show their tool name.
  String get title => builtin ? description.split(': ').first : name;
  String get blurb => builtin ? description.split(': ').skip(1).join(': ') : description;
}

class ToyCatalog {
  final List<Toy> toys;
  /// kind ('agent' | 'purrvisor') -> toys turned off by default
  final Map<String, Set<String>> disabled;
  const ToyCatalog(this.toys, this.disabled);
  factory ToyCatalog.fromJson(Json j) => ToyCatalog(jList(j['toys'], Toy.fromJson), {
        for (final e in jMap(j['defaults']).entries) e.key: jStrs(e.value).toSet(),
      });
  List<Toy> forKind(String kind) => [for (final t in toys) if (kind == 'purrvisor' || !t.purrvisorOnly) t];
}
