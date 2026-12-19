import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/assignment_logic.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Every explicit decision on the assignment, across submissions. A decision on an older submission is stale: it says so and never counts.
class ReviewHistory extends StatelessWidget {
  final Assignment a;
  final Completion completion;
  const ReviewHistory(this.a, this.completion, {super.key});

  @override
  Widget build(BuildContext context) {
    if (a.reviews.isEmpty) return const SizedBox.shrink();
    return Padding(
      key: const ValueKey('review-history'),
      padding: const EdgeInsets.only(top: 10),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        const Text('DECISIONS', style: TextStyle(color: C.dim, fontSize: 11, letterSpacing: 1)),
        for (final r in a.reviews)
          Padding(
            padding: const EdgeInsets.only(top: 6),
            child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Expanded(
                child: Text(
                  '${reviewDecisionText(r)} · ${r.requirement} · submission #${r.submission}${r.by.isEmpty ? '' : ' · by ${r.by}'}'
                  '${r.note.isEmpty ? '' : '\n"${r.note}"'}',
                  style: TextStyle(fontSize: 12.5, color: isStaleReview(r, completion) ? C.dim : null),
                ),
              ),
              if (isStaleReview(r, completion)) const Pill('Stale, not counted', key: ValueKey('review-stale'), dot: C.dim),
            ]),
          ),
      ]),
    );
  }
}
