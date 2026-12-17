import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

/// A left pane section header: the title (and a chevron) toggles the section; [trailing] (the ＋) stays separate.
/// [filterTooltip] set = the section is narrowed by the selection; the icon's tooltip says how.
class LeftSectionHeader extends StatelessWidget {
  final String title, section;
  final bool collapsed;
  final void Function(String section) onToggle;
  final String? filterTooltip;
  final Widget trailing;
  const LeftSectionHeader(this.title, {super.key, required this.section, required this.collapsed, required this.onToggle, required this.trailing, this.filterTooltip});
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.fromLTRB(12, 14, 8, 4),
        child: Row(children: [
          Expanded(
            child: InkWell(
              key: ValueKey('section-$section'),
              onTap: () => onToggle(section),
              child: Row(children: [
                Icon(collapsed ? Icons.chevron_right : Icons.expand_more, size: 16, color: C.dim),
                const SizedBox(width: 2),
                Flexible(child: Text(title.toUpperCase(), style: const TextStyle(fontSize: 10.5, letterSpacing: .8, color: C.dim), overflow: TextOverflow.ellipsis)),
                if (filterTooltip != null) ...[
                  const SizedBox(width: 6),
                  Tooltip(message: filterTooltip!, child: Icon(Icons.filter_alt_outlined, key: ValueKey('section-filter-$section'), size: 13, color: C.dim)),
                ],
              ]),
            ),
          ),
          trailing,
        ]),
      );
}
