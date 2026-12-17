
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

/// The header line of a system note: "Boop · name" for a boop, "Task tests · exited 1 · 4m12s" for a task's exit, otherwise its first line.
String systemEventHeader(String text) {
  final first = text.split('\n').first.trim();
  final boop = RegExp(r'^Boop! "([^"]*)"').firstMatch(first);
  if (boop != null) return 'Boop · ${boop.group(1)}';
  final task = RegExp(r'^Background task "([^"]*)" \([^)]*\) finished with exit code (-?\d+)(?: after ([^.]+))?').firstMatch(first);
  if (task != null) {
    final took = task.group(3);
    return 'Task ${task.group(1)} · exited ${task.group(2)}${took == null ? '' : ' · $took'}';
  }
  return first;
}

/// The rest of a system note, below its header line (the output of a task, the prompt of a boop).
String systemEventBody(String text) {
  final i = text.indexOf('\n');
  return i < 0 ? '' : text.substring(i + 1).trim();
}

/// A system note in the transcript (a boop, a task's exit, a notice), laid out like a tool call: one header line, and the rest in the fixed font when opened.
class SystemEventBlock extends StatefulWidget {
  final String text;
  const SystemEventBlock(this.text, {super.key});
  @override
  State<SystemEventBlock> createState() => _SystemEventBlockState();
}

class _SystemEventBlockState extends State<SystemEventBlock> {
  bool open = false;
  @override
  Widget build(BuildContext context) {
    final body = systemEventBody(widget.text);
    return InkWell(
      onTap: body.isEmpty ? null : () => setState(() => open = !open),
      child: Container(
        key: const ValueKey('system-event'),
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        decoration: BoxDecoration(color: C.code, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(6)),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(systemEventHeader(widget.text), maxLines: 1, overflow: TextOverflow.ellipsis, style: mono.copyWith(fontSize: 11.5, color: C.dim)),
          if (open) Padding(padding: const EdgeInsets.only(top: 4), child: SelectableText(body, style: mono.copyWith(fontSize: 11.5, color: C.dim))),
        ]),
      ),
    );
  }
}
