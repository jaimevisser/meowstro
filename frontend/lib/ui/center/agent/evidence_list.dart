import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/assignment_logic.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// The references the cat claims for its submission. Each is a label and a reference as text: never validated, fetched or linked.
class EvidenceList extends StatelessWidget {
  final List<AssignmentEvidence> items;
  const EvidenceList(this.items, {super.key});

  @override
  Widget build(BuildContext context) {
    if (items.isEmpty) return const SizedBox.shrink();
    return Padding(
      key: const ValueKey('evidence-list'),
      padding: const EdgeInsets.only(top: 10),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        const Text('EVIDENCE', style: TextStyle(color: C.dim, fontSize: 11, letterSpacing: 1)),
        const Padding(
          padding: EdgeInsets.only(top: 2),
          child: Text('Claimed by the cat, not verified.', style: TextStyle(color: C.dim, fontSize: 12)),
        ),
        for (final e in items)
          Padding(
            padding: const EdgeInsets.only(top: 6),
            child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Pill(evidenceKindText(e.kind)),
              const SizedBox(width: 8),
              Expanded(
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Text(e.ref, style: mono.copyWith(fontSize: 12.5)),
                  if (e.note.isNotEmpty)
                    Padding(
                      padding: const EdgeInsets.only(top: 2),
                      child: Text('Note: ${e.note}', key: const ValueKey('evidence-note'), style: const TextStyle(color: C.dim, fontSize: 12)),
                    ),
                ]),
              ),
            ]),
          ),
      ]),
    );
  }
}
