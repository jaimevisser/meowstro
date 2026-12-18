import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/ui/center/knowledge/logs_view.dart';
import 'package:meowstro/ui/center/knowledge/manuals_view.dart';
import 'package:meowstro/ui/common/page_frame.dart';
import 'package:meowstro/ui/common/shell_tab.dart';
import 'package:meowstro/ui/theme.dart';

/// Knowledge: what the cats remember. Logs (decisions and gotchas, every scope) and Manuals (shared how-to notes).
class KnowledgePage extends ConsumerStatefulWidget {
  const KnowledgePage({super.key});

  @override
  ConsumerState<KnowledgePage> createState() => _KnowledgePageState();
}

class _KnowledgePageState extends ConsumerState<KnowledgePage> {
  bool _manuals = false;

  @override
  Widget build(BuildContext context) => PageFrame(
    title: 'Knowledge',
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(
          height: 40,
          padding: const EdgeInsets.symmetric(horizontal: 12),
          decoration: const BoxDecoration(
            color: C.panel,
            border: Border(bottom: BorderSide(color: C.line)),
          ),
          child: Row(
            children: [
              ShellTab(
                icon: Icons.notes_outlined,
                label: 'Logs',
                selected: !_manuals,
                onTap: () => setState(() => _manuals = false),
              ),
              ShellTab(
                icon: Icons.menu_book_outlined,
                label: 'Manuals',
                selected: _manuals,
                onTap: () => setState(() => _manuals = true),
              ),
            ],
          ),
        ),
        Expanded(
          child: _manuals
              ? const ManualsView()
              : const LogsView(allScopes: true),
        ),
      ],
    ),
  );
}
