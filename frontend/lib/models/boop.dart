import 'package:meowstro/models/json.dart';

/// An automation that activates ("boops") a cat. Today the only source is a schedule.
class Boop {
  final String id, name, agentId, agentName, avatarSeed, source, prompt, lastError;
  final Json config;
  final bool enabled;
  final int nextFireAt, lastFiredAt, fireCount;
  const Boop({required this.id, this.name = '', this.agentId = '', this.agentName = '', this.avatarSeed = '', this.source = 'schedule', this.prompt = '', this.lastError = '', this.config = const {}, this.enabled = true, this.nextFireAt = 0, this.lastFiredAt = 0, this.fireCount = 0});
  factory Boop.fromJson(Json j) => Boop(
        id: jStr(j['id']),
        name: jStr(j['name']),
        agentId: jStr(j['agent_id']),
        agentName: jStr(j['agent_name']),
        avatarSeed: jStr(j['avatar_seed']).isEmpty ? jStr(j['agent_id']) : jStr(j['avatar_seed']),
        source: jStr(j['source'], 'schedule'),
        prompt: jStr(j['prompt']),
        lastError: jStr(j['last_error']),
        config: jMap(j['config']),
        enabled: j['enabled'] == true,
        nextFireAt: jInt(j['next_fire_at']),
        lastFiredAt: jInt(j['last_fired_at']),
        fireCount: jInt(j['fire_count']),
      );

  /// Human summary of the boop's trigger ("Weekdays at 09:00", "Every time the node starts"). Unknown sources show their name.
  bool get isNodeStart => source == 'node_start';
  /// Watch sources poke when another cat reaches a state (`cat_context`, `cat_idle`); `config.agent` is the watched cat.
  bool get isWatch => source == 'cat_context' || source == 'cat_idle';
  /// `project_idle` watches a project (`config.project`), `queue_drained` a Purrvisor's queue (`config.agent`).
  bool get isProjectIdle => source == 'project_idle';
  bool get isQueueDrained => source == 'queue_drained';
  String get watchedProject => jStr(config['project']);
  /// Watch boops are one-time unless `once` is false (the backend stores it explicitly).
  bool get once => config['once'] != false;
  bool get hasOnce => isWatch || isProjectIdle || isQueueDrained;
  String get watchedId => jStr(config['agent']);
  /// "When Biscuit reaches 100,000 tokens" / "When Biscuit is idle"; [watched] is the watched cat's name.
  String whenWatched(String watched) {
    final who = watched.isEmpty ? 'the cat' : watched;
    if (source == 'cat_idle') return 'When $who is idle';
    return 'When $who reaches ${_grouped(jInt(config['tokens']))} tokens';
  }

  String whenProject(String project) => 'When ${project.isEmpty ? 'the project' : project} is idle';
  String whenDrained(String who) => "When ${who.isEmpty ? 'the Purrvisor' : who}'s queue is drained";

  static String _grouped(int n) => n.toString().replaceAllMapped(RegExp(r'\B(?=(\d{3})+(?!\d))'), (_) => ',');

  String get when {
    if (isNodeStart) return 'Every time the node starts';
    if (isWatch) return whenWatched('');
    if (isProjectIdle) return whenProject('');
    if (isQueueDrained) return whenDrained('');
    if (source != 'schedule') return source;
    final k = jStr(config['kind']);
    final time = jStr(config['time']);
    final days = [for (final d in (config['days'] is List ? config['days'] as List : const [])) jInt(d)]..sort();
    const names = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
    String dayList() => days.map((d) => names[d % 7]).join(', ');
    switch (k) {
      case 'once':
        final t = DateTime.fromMillisecondsSinceEpoch(jInt(config['at']));
        const mon = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
        return 'Once · ${mon[t.month - 1]} ${t.day}, ${t.hour.toString().padLeft(2, '0')}:${t.minute.toString().padLeft(2, '0')}';
      case 'interval':
        final m = jInt(config['every_mins']);
        return m % 60 == 0 ? 'Every ${m ~/ 60} h' : 'Every $m min';
      case 'weekly':
        return 'Every ${dayList()} at $time';
      default:
        if (days.isEmpty || days.length == 7) return 'Every day at $time';
        if (days.join() == '12345') return 'Weekdays at $time';
        return '${dayList()} at $time';
    }
  }
}
