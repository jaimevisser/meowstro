
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/theme.dart';

/// Case-insensitive highlight of [q] inside [text].
Widget highlightMatch(String text, String q, TextStyle base, {int maxLines = 1}) {
  if (q.isEmpty) return Text(text, style: base, maxLines: maxLines, overflow: TextOverflow.ellipsis);
  final lower = text.toLowerCase(), lq = q.toLowerCase();
  final spans = <TextSpan>[];
  var i = 0;
  while (i < text.length) {
    final j = lower.indexOf(lq, i);
    if (j < 0) {
      spans.add(TextSpan(text: text.substring(i)));
      break;
    }
    if (j > i) spans.add(TextSpan(text: text.substring(i, j)));
    spans.add(TextSpan(text: text.substring(j, j + lq.length), style: TextStyle(color: C.accent, fontWeight: FontWeight.w700, backgroundColor: C.accent.withValues(alpha: 0.15))));
    i = j + lq.length;
  }
  return Text.rich(TextSpan(style: base, children: spans), maxLines: maxLines, overflow: TextOverflow.ellipsis);
}

/// Label of a ref in the picker: a commit id (from "Browse files at this commit") shows as a short detached id.
String refLabel(String ref, GitRefs? refs) {
  if (ref.isEmpty) return refs?.defaultBranch.isNotEmpty == true ? refs!.defaultBranch : 'default branch';
  final known = refs != null && (refs.branches.any((b) => b.name == ref) || refs.tags.any((t) => t.name == ref));
  if (!known && RegExp(r'^[0-9a-f]{7,40}$').hasMatch(ref)) return '${ref.substring(0, 7)} (detached)';
  return ref;
}
