import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/knowledge_logic.dart';
import 'package:meowstro/ui/theme.dart';

const _catPalette = [
  Color(0xFF4AC98A),
  Color(0xFF3B82F6),
  Color(0xFFFF9F43),
  Color(0xFFB392F0),
  Color(0xFFEF6B6B),
  Color(0xFF38BDF8),
  Color(0xFFF2C14E),
  Color(0xFFF472B6),
];

/// A cat's colour in the logs: the same name always gets the same colour.
Color catColor(String cat) {
  var h = 0;
  for (final c in cat.codeUnits) {
    h = (h * 31 + c) % 1000003;
  }
  return _catPalette[h % _catPalette.length];
}

/// One log line: time, cat chip, text; [label] (a project name or General) is shown under the text when given.
class LogRow extends StatelessWidget {
  final LogEntry entry;
  final String? label;
  const LogRow(this.entry, {super.key, this.label});

  @override
  Widget build(BuildContext context) {
    final color = catColor(entry.cat);
    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 6),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 44,
            child: Text(
              clockTime(entry.ts),
              style: mono.copyWith(fontSize: 11.5, color: C.dim),
            ),
          ),
          Container(
            margin: const EdgeInsets.only(right: 10, top: 1),
            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
            decoration: BoxDecoration(
              color: color.withValues(alpha: .16),
              borderRadius: BorderRadius.circular(10),
            ),
            child: Text(
              entry.cat,
              style: TextStyle(
                fontSize: 11.5,
                color: color,
                fontWeight: FontWeight.w600,
              ),
            ),
          ),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                SelectableText(
                  entry.text,
                  style: const TextStyle(fontSize: 13.5, height: 1.4),
                ),
                if (label != null)
                  Padding(
                    padding: const EdgeInsets.only(top: 2),
                    child: Text(
                      label!,
                      style: const TextStyle(fontSize: 11, color: C.dim),
                    ),
                  ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// A day heading that stays on top while its entries scroll.
class DayHeaderDelegate extends SliverPersistentHeaderDelegate {
  final String label;
  DayHeaderDelegate(this.label);
  static const _height = 28.0;

  @override
  double get minExtent => _height;
  @override
  double get maxExtent => _height;
  @override
  bool shouldRebuild(covariant DayHeaderDelegate old) => old.label != label;

  @override
  Widget build(
    BuildContext context,
    double shrinkOffset,
    bool overlapsContent,
  ) => Container(
    height: _height,
    alignment: Alignment.centerLeft,
    padding: const EdgeInsets.symmetric(horizontal: 16),
    decoration: BoxDecoration(
      color: C.bg.withValues(alpha: .96),
      border: const Border(bottom: BorderSide(color: C.line)),
    ),
    child: Text(
      label,
      style: const TextStyle(
        fontSize: 12,
        fontWeight: FontWeight.w600,
        color: C.dim,
      ),
    ),
  );
}
