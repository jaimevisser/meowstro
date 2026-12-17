import 'dart:convert';

import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/theme.dart';

class ToolChip extends StatefulWidget {
  final ContentPart part;
  final bool result;
  const ToolChip(this.part, {super.key, this.result = false});
  @override
  State<ToolChip> createState() => _ToolChipState();
}

class _ToolChipState extends State<ToolChip> {
  bool open = false;
  @override
  Widget build(BuildContext context) {
    final p = widget.part;
    final spawn = p.name.contains('spawn');
    final summary = widget.result ? p.text.split('\n').first : jsonEncode(p.input);
    final full = widget.result ? p.text : const JsonEncoder.withIndent('  ').convert(p.input);
    return InkWell(
      onTap: () => setState(() => open = !open),
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        decoration: BoxDecoration(color: C.code, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(6)),
        child: Text(
          widget.result ? '↳ ${open ? full : summary}' : '⚙ ${p.name}  ${open ? '\n$full' : summary}',
          maxLines: open ? null : 1,
          overflow: open ? null : TextOverflow.ellipsis,
          style: mono.copyWith(fontSize: 11.5, color: spawn ? C.accent : C.dim),
        ),
      ),
    );
  }
}
