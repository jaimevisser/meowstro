
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

/// What the agent ran in its built-in shell, rendered like a terminal: `$ command` and its output.
class ShellBlock extends StatefulWidget {
  final String command;
  final String? output; // null while the command is still running
  const ShellBlock(this.command, this.output, {super.key});
  @override
  State<ShellBlock> createState() => _ShellBlockState();
}

class _ShellBlockState extends State<ShellBlock> {
  bool open = false;
  @override
  Widget build(BuildContext context) {
    final out = (widget.output ?? '').trimRight();
    final lines = out.isEmpty ? const <String>[] : out.split('\n');
    final long = lines.length > 8;
    final shown = open || !long ? lines : lines.take(8).toList();
    return Padding(
      padding: const EdgeInsets.only(left: 36, bottom: 6, top: 2),
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.all(8),
        decoration: BoxDecoration(color: C.code, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(6)),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          SelectableText.rich(TextSpan(children: [const TextSpan(text: r'$ ', style: TextStyle(color: C.accent)), TextSpan(text: widget.command, style: const TextStyle(color: C.text))]), style: mono.copyWith(fontSize: 12)),
          if (widget.output == null) Text('running…', style: mono.copyWith(fontSize: 11.5, color: C.dim)),
          if (shown.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 4), child: SelectableText(shown.join('\n'), style: mono.copyWith(fontSize: 11.5, color: const Color(0xFFB7F0C8)))),
          if (long) InkWell(onTap: () => setState(() => open = !open), child: Padding(padding: const EdgeInsets.only(top: 4), child: Text(open ? 'show less' : '… ${lines.length - 8} more lines', style: const TextStyle(color: C.dim, fontSize: 11)))),
        ]),
      ),
    );
  }
}
