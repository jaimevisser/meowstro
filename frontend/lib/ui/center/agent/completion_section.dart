import 'package:flutter/scheduler.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/assignment_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/sync_logic.dart' show syncAgo;
import 'package:meowstro/ui/center/agent/review_history.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// The requirements of the current submission: each state, its reason, and the decision controls for an open one.
/// Decisions come only from one snapshot (the verdict and the assignment with the same id and submission); otherwise they wait
/// and the tab refetches. A superseded assignment shows its completion read-only.
class CompletionSection extends ConsumerStatefulWidget {
  final Agent agent;
  final Assignment? active;
  final Verification verification;
  const CompletionSection(this.agent, this.active, this.verification, {super.key});

  @override
  ConsumerState<CompletionSection> createState() => _CompletionSectionState();
}

class _CompletionSectionState extends ConsumerState<CompletionSection> {
  /// The snapshot the last refetch was for, so a mismatch that persists refetches once, not in a loop.
  String? _refetchedFor;

  @override
  Widget build(BuildContext context) {
    final completion = widget.verification.completion;
    final a = widget.active;
    final waiting = a != null && completion.requirements.any((r) => awaitingSnapshot(a, widget.verification, r));
    if (waiting) {
      final key = '${a.id}:${a.submission}:${completion.submission}:${widget.verification.assignmentId}';
      if (_refetchedFor != key) {
        _refetchedFor = key;
        SchedulerBinding.instance.addPostFrameCallback((_) {
          if (mounted) _refresh();
        });
      }
    }
    final color = completionSatisfied(completion) ? C.ok : C.warn;
    return Padding(
      key: const ValueKey('completion-section'),
      padding: const EdgeInsets.only(top: 10),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        const Text('COMPLETION', style: TextStyle(color: C.dim, fontSize: 11, letterSpacing: 1)),
        const SizedBox(height: 6),
        Row(children: [
          Pill(completionText(completion), key: const ValueKey('completion-chip'), dot: color),
          const SizedBox(width: 8),
          Text(
            completion.submission > 0 ? 'Submission #${completion.submission}' : 'No submission yet',
            key: const ValueKey('completion-submission'),
            style: const TextStyle(color: C.dim, fontSize: 12),
          ),
        ]),
        if (waiting)
          const Padding(
            padding: EdgeInsets.only(top: 6),
            child: Text(
              'Refreshing… decisions wait until the report and the verdict show the same submission.',
              key: ValueKey('decision-refreshing'),
              style: TextStyle(color: C.warn, fontSize: 12),
            ),
          ),
        for (final reason in completion.reasons)
          if (!widget.verification.reasons.contains(reason))
            Padding(
              padding: const EdgeInsets.only(top: 4),
              child: Text('· $reason', key: const ValueKey('completion-reason'), style: const TextStyle(color: C.dim, fontSize: 12.5)),
            ),
        for (final r in completion.requirements) _RequirementRow(widget.agent, a, widget.verification, r),
        if (a != null) ReviewHistory(a, completion),
      ]),
    );
  }

  void _refresh() {
    ref.invalidate(assignmentsProvider);
    ref.invalidate(verificationProvider);
    ref.invalidate(assignmentVerificationProvider);
  }
}

class _RequirementRow extends ConsumerWidget {
  final Agent agent;
  final Assignment? active;
  final Verification verification;
  final RequirementState r;
  const _RequirementRow(this.agent, this.active, this.verification, this.r);

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final color = switch (r.state) {
      RequirementStatus.satisfied => C.ok,
      RequirementStatus.failed => C.bad,
      RequirementStatus.returned => C.warn,
      RequirementStatus.pending => C.accent,
    };
    final by = r.by.isEmpty ? '' : '${r.by}${r.at > 0 ? ' ${syncAgo(r.at, DateTime.now().millisecondsSinceEpoch)}' : ''}';
    final label = r.label.isEmpty ? r.id : r.label;
    final closed = verification.completion.state == 'returned' && r.state == RequirementStatus.pending;
    final reviewer = r.type == 'peer_review' ? reviewerLabel(designatedReviewer(active, r.id), ref.watch(agentsProvider).value ?? const []) : '';
    return Container(
      key: ValueKey('requirement-${r.id}'),
      margin: const EdgeInsets.only(top: 6),
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(border: Border.all(color: C.line), borderRadius: BorderRadius.circular(8)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Row(children: [
          Expanded(
            child: Text.rich(TextSpan(children: [
              TextSpan(text: label, style: const TextStyle(fontWeight: FontWeight.w600)),
              TextSpan(text: '  ${requirementTypeText(r.type)}', style: const TextStyle(color: C.dim, fontSize: 11.5)),
            ]), style: const TextStyle(fontSize: 13)),
          ),
          Pill(requirementStatusText(r, closed: closed), key: ValueKey('requirement-state-${r.id}'), dot: closed ? C.dim : color),
        ]),
        if (r.reason.isNotEmpty)
          Padding(padding: const EdgeInsets.only(top: 4), child: Text(r.reason, style: const TextStyle(color: C.dim, fontSize: 12.5))),
        if (by.isNotEmpty && r.state != RequirementStatus.pending)
          Padding(padding: const EdgeInsets.only(top: 4), child: Text('By $by', style: const TextStyle(color: C.dim, fontSize: 11.5))),
        if (reviewer.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(top: 4),
            child: Text('Designated reviewer: $reviewer. Decided by the reviewer over MCP only.', key: ValueKey('reviewer-${r.id}'), style: const TextStyle(color: C.dim, fontSize: 11.5)),
          ),
        if (r.type == 'human_signoff' && r.state == RequirementStatus.pending && !closed)
          const Padding(
            padding: EdgeInsets.only(top: 4),
            child: Text('Your sign-off records this requirement only. It grants no action and approves nothing else.', style: TextStyle(color: C.dim, fontSize: 11.5)),
          ),
        if (canDecide(active, verification, r))
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Row(children: [
              FilledButton(
                key: ValueKey('approve-${r.id}'),
                onPressed: () => _decide(context, ref, 'approve'),
                child: Text(isSignoff(r.type) ? 'Sign off' : 'Approve'),
              ),
              const SizedBox(width: 8),
              OutlinedButton(
                key: ValueKey('return-${r.id}'),
                onPressed: () => _return(context, ref),
                child: const Text('Return'),
              ),
            ]),
          ),
      ]),
    );
  }

  Future<void> _return(BuildContext context, WidgetRef ref) async {
    final note = await showDialog<String>(context: context, builder: (ctx) => const _ReturnDialog());
    if (note == null || !context.mounted) return;
    await _decide(context, ref, 'return', note: note.trim());
  }

  /// Sends the submission that the verdict and the report both show (checked by [canDecide]). A sign-off goes to its own endpoint.
  /// The result is shown as it is: only a plain result reads as success. The assignment and verdict are refetched either way, so a stale review (400) shows the current submission.
  Future<void> _decide(BuildContext context, WidgetRef ref, String decision, {String note = ''}) async {
    final a = active;
    if (a == null) return;
    try {
      final api = ref.read(apiProvider);
      final submission = verification.completion.submission;
      final result = isSignoff(r.type)
          ? await api.signoffAssignment(agent.id, a.id, submission: submission, requirement: r.id, decision: decision, note: note)
          : await api.reviewAssignment(agent.id, a.id, submission: submission, requirement: r.id, decision: decision, note: note);
      if (context.mounted) {
        final o = reviewOutcome(result, decision);
        toast(context, o.text, warn: o.warning);
      }
    } catch (e) {
      if (context.mounted) toast(context, '$e', error: true);
    }
    ref.invalidate(assignmentsProvider);
    ref.invalidate(verificationProvider);
    ref.invalidate(assignmentVerificationProvider);
  }
}

/// A return needs a note: the cat is told why and must resubmit.
class _ReturnDialog extends StatefulWidget {
  const _ReturnDialog();
  @override
  State<_ReturnDialog> createState() => _ReturnDialogState();
}

class _ReturnDialogState extends State<_ReturnDialog> {
  final _note = TextEditingController();
  @override
  void dispose() {
    _note.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final empty = _note.text.trim().isEmpty;
    return AlertDialog(
      title: const Text('Return for changes'),
      content: SizedBox(
        width: 420,
        child: TextField(
          controller: _note,
          autofocus: true,
          minLines: 1,
          maxLines: 4,
          onChanged: (_) => setState(() {}),
          decoration: const InputDecoration(labelText: 'What must change (required)'),
        ),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
        FilledButton(
          key: const ValueKey('return-confirm'),
          onPressed: empty ? null : () => Navigator.pop(context, _note.text),
          child: const Text('Return'),
        ),
      ],
    );
  }
}
