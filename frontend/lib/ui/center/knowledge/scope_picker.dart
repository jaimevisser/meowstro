import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/ui/theme.dart';

/// The General log (a note's or a filter's scope).
const generalScope = 'general';

/// Picks General or one project; with [allLabel] an extra first item ('' value) for "everything".
class ScopePicker extends StatelessWidget {
  final String value;
  final List<Project> projects;
  final String? allLabel;
  final ValueChanged<String> onChanged;
  const ScopePicker({
    super.key,
    required this.value,
    required this.projects,
    required this.onChanged,
    this.allLabel,
  });

  @override
  Widget build(BuildContext context) {
    final ids = {for (final p in projects) p.id};
    final known =
        value == generalScope ||
        ids.contains(value) ||
        (allLabel != null && value.isEmpty);
    final current = known ? value : generalScope;
    return DropdownButton<String>(
      value: current,
      isDense: true,
      underline: const SizedBox.shrink(),
      dropdownColor: C.panel2,
      style: const TextStyle(fontSize: 13, color: C.text),
      items: [
        if (allLabel != null)
          DropdownMenuItem(value: '', child: Text(allLabel!)),
        const DropdownMenuItem(value: generalScope, child: Text('General')),
        for (final p in projects)
          DropdownMenuItem(
            value: p.id,
            child: Text(p.name, overflow: TextOverflow.ellipsis),
          ),
      ],
      onChanged: (v) => v == null ? null : onChanged(v),
    );
  }
}
