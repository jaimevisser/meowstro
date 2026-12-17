import 'package:meowstro/models/json.dart';

class Command {
  final String name, args, description, scope, handler;
  const Command({required this.name, this.args = '', this.description = '', this.scope = 'both', this.handler = 'node'});
  String get bare => name.startsWith('/') ? name.substring(1) : name;
  factory Command.fromJson(Json j) => Command(name: jStr(j['name']), args: jStr(j['args']), description: jStr(j['description']), scope: jStr(j['scope'], 'both'), handler: jStr(j['handler'], 'node'));
}
