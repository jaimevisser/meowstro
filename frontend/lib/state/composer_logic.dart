import 'package:meowstro/models/models.dart';

/// Fallback list (docs/slash-commands.md) used when GET /commands fails.
const fallbackCommands = <Command>[
  Command(name: 'help', description: 'list commands for this chat', handler: 'ui'),
  Command(name: 'status', description: 'agent state, tasks, node, account, branch, usage'),
  Command(name: 'stop', description: 'interrupt the current turn'),
  Command(name: 'new', description: 'start a fresh session'),
  Command(name: 'resume', description: 'resume an earlier session'),
  Command(name: 'compact', args: '[focus]', description: 'summarize history to free context', handler: 'provider'),
  Command(name: 'model', args: '[name]', description: 'show/switch model', handler: 'provider'),
  Command(name: 'account', args: '[name]', description: 'switch the provider account'),
  Command(name: 'context', description: 'show the composed context'),
  Command(name: 'tasks', description: 'list background tasks'),
  Command(name: 'attach', args: '<file>', description: 'attach a file or image', handler: 'ui'),
  Command(name: 'pin', description: 'pin the last reply to the canvas', handler: 'ui'),
  Command(name: 'fork', args: '[task]', description: 'branch into a new agent'),
  Command(name: 'usage', description: 'credit/limits of the current account'),
  Command(name: 'rename', args: '<name>', description: 'rename'),
  Command(name: 'reroll', description: 'generate a new cat face'),
  Command(name: 'pause', description: 'stop work but keep state'),
  Command(name: 'archive', description: 'archive the agent'),
  Command(name: 'copy', description: 'copy last reply', handler: 'ui'),
  Command(name: 'diff', description: 'open changes in the right pane', scope: 'agent', handler: 'ui'),
  Command(name: 'review', description: 'send changes to the feed', scope: 'agent'),
  Command(name: 'commit', args: '[msg]', description: 'commit changes', scope: 'agent', handler: 'prompt'),
  Command(name: 'merge', description: 'merge branch into default', scope: 'agent'),
  Command(name: 'finish', description: 'wrap up: tests, summary', scope: 'agent', handler: 'prompt'),
  Command(name: 'spawn', args: '<project> <task>', description: 'spawn an agent', scope: 'purrvisor'),
  Command(name: 'agents', description: 'list managed agents', scope: 'purrvisor'),
  Command(name: 'tell', args: '<agent> <msg>', description: 'message a child agent', scope: 'purrvisor'),
  Command(name: 'plan', args: '<goal>', description: 'draft a plan and ask before spawning', scope: 'purrvisor', handler: 'prompt'),
  Command(name: 'summary', description: 'status report across agents', scope: 'purrvisor', handler: 'prompt'),
];

/// Returns commands matching a composer input that starts with '/' and has no space yet.
/// Prefix matches rank before substring matches. `kind` is 'agent' or 'purrvisor'.
List<Command> filterCommands(List<Command> all, String input, {String kind = 'agent'}) {
  if (!input.startsWith('/') || input.contains(RegExp(r'\s'))) return const [];
  final q = input.substring(1).toLowerCase();
  final scoped = all.where((c) => c.scope == 'both' || c.scope == kind);
  final starts = <Command>[], contains = <Command>[];
  for (final c in scoped) {
    final n = c.bare.toLowerCase();
    if (n.startsWith(q)) {
      starts.add(c);
    } else if (q.isNotEmpty && n.contains(q)) {
      contains.add(c);
    }
  }
  return [...starts, ...contains];
}

class Mention {
  final String insert, label, kind;
  const Mention(this.insert, this.label, this.kind);
}

/// Suggestions for the trailing `@token` of [input] (empty if none).
List<Mention> mentionSuggestions(String input, {List<Agent> agents = const [], List<Project> projects = const [], List<MNode> nodes = const [], List<Account> accounts = const []}) {
  final m = RegExp(r'(?:^|\s)@(\S*)$').firstMatch(input);
  if (m == null) return const [];
  final q = m.group(1)!.toLowerCase();
  final all = <Mention>[
    const Mention('@file ', '@file <path>', 'file'),
    for (final a in agents) Mention('@agent ${a.name} ', '@agent ${a.name}', 'agent'),
    for (final n in nodes) Mention('@node ${n.name} ', '@node ${n.name}', 'node'),
    for (final a in accounts) Mention('@account ${a.provider}·${a.label} ', '@account ${a.provider}·${a.label}', 'account'),
    for (final p in projects) Mention('@project ${p.name} ', '@project ${p.name}', 'project'),
  ];
  return all.where((x) => x.label.substring(1).toLowerCase().contains(q)).take(8).toList();
}

/// Replaces the trailing `@token` in [input] with the suggestion's insert text.
String applyMention(String input, Mention m) => input.replaceFirst(RegExp(r'@\S*$'), m.insert);
