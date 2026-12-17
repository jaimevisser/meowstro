
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/theme.dart';

/// Title + body scaffold used by center-pane screens.
class PageFrame extends StatelessWidget {
  final String title;
  final Widget child;
  final List<Widget> actions;
  final Widget? leading;
  const PageFrame({super.key, required this.title, required this.child, this.actions = const [], this.leading});
  @override
  Widget build(BuildContext context) => Column(children: [
        Container(
          height: 44,
          padding: const EdgeInsets.symmetric(horizontal: 14),
          decoration: const BoxDecoration(color: C.panel, border: Border(bottom: BorderSide(color: C.line))),
          child: Row(children: [
            if (leading != null) Padding(padding: const EdgeInsets.only(right: 8), child: leading),
            Expanded(child: Text(title, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 14), overflow: TextOverflow.ellipsis)),
            ...actions,
          ]),
        ),
        Expanded(child: child),
      ]);
}
