import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

class DiffView extends StatelessWidget {
  final Future<CommitDiff> diff;
  final String path;
  const DiffView(this.diff, this.path, {super.key});
  @override
  Widget build(BuildContext context) => FutureBuilder<CommitDiff>(
        future: diff,
        builder: (context, snap) {
          if (snap.hasError) return Text(apiErrorText(snap.error!), style: const TextStyle(color: C.dim));
          final d = snap.data;
          if (d == null) return const Center(child: Padding(padding: EdgeInsets.all(12), child: CircularProgressIndicator(strokeWidth: 2)));
          final lines = d.unified.split('\n');
          return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Row(children: [
              Expanded(child: Text(path.isEmpty ? 'Whole commit' : path, style: mono.copyWith(fontSize: 11.5, color: C.dim), overflow: TextOverflow.ellipsis)),
              TinyIcon(Icons.copy, 'Copy diff', () => Clipboard.setData(ClipboardData(text: d.unified))),
            ]),
            if (d.truncated) const Text('The diff is cut at 1 MiB.', style: TextStyle(color: C.warn, fontSize: 12)),
            if (d.unified.trim().isEmpty) const Text('No textual changes.', style: TextStyle(color: C.dim, fontSize: 12)),
            Container(
              decoration: BoxDecoration(color: C.code, borderRadius: BorderRadius.circular(6)),
              child: SingleChildScrollView(
                scrollDirection: Axis.horizontal,
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  for (final l in lines)
                    Container(
                      color: diffLineBg(l),
                      padding: const EdgeInsets.symmetric(horizontal: 8),
                      child: Text(l.isEmpty ? ' ' : l, softWrap: false, style: mono.copyWith(fontSize: 12, color: diffLineColor(l))),
                    ),
                ]),
              ),
            ),
          ]);
        },
      );
}

/// Colours for a unified-diff line: added green, removed red, hunk headers accent, file headers dim.
Color diffLineColor(String l) {
  if (l.startsWith('+++') || l.startsWith('---') || l.startsWith('diff ') || l.startsWith('index ')) return C.dim;
  if (l.startsWith('@@')) return C.accent;
  if (l.startsWith('+')) return C.ok;
  if (l.startsWith('-')) return C.bad;
  return C.text;
}

Color? diffLineBg(String l) {
  if (l.startsWith('+++') || l.startsWith('---')) return null;
  if (l.startsWith('+')) return C.ok.withValues(alpha: 0.08);
  if (l.startsWith('-')) return C.bad.withValues(alpha: 0.08);
  return null;
}
