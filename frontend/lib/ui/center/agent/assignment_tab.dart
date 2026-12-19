import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/assignment_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/agent/completion_section.dart';
import 'package:meowstro/ui/center/agent/evidence_list.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// The cat's active assignment, and two separate sections: what the cat reported, and what is verified.
/// Verified is only shown when the API says so; an unknown state reads as unverified.
class AssignmentTab extends ConsumerWidget {
  final Agent agent;
  const AssignmentTab(this.agent, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final assignments = ref.watch(assignmentsProvider(agent.id));
    final verification = ref.watch(verificationProvider(agent.id));
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 760),
            child: assignments.when(
              loading: () => const Padding(padding: EdgeInsets.all(24), child: Center(child: CircularProgressIndicator(strokeWidth: 2))),
              error: (e, _) => Padding(padding: const EdgeInsets.all(12), child: Text(apiErrorText(e), style: const TextStyle(color: C.bad))),
              data: (all) {
                final active = activeAssignment(all);
                final previous = latestClosed(all);
                final v = verification.value ?? const Verification();
                final activeVerdict = active == null ? null : verdictFor(active, v) ?? _noVerdict;
                return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
                  if (active == null)
                    const Padding(
                      key: ValueKey('no-assignment'),
                      padding: EdgeInsets.all(24),
                      child: Text('No active assignment. Plain tasks are not checked; a supervisor gives an assignment with checks to get a verdict.', textAlign: TextAlign.center, style: TextStyle(color: C.dim, height: 1.5)),
                    )
                  else
                    _AssignmentCard(
                      active,
                      verdictChecks: activeVerdict?.checks ?? const [],
                      checksRequired: active.kind == 'code' || (activeVerdict ?? _noVerdict).completion.requirements.any((r) => r.type == 'check'),
                    ),
                  if (active != null) _Reported(active),
                  if (active != null) _Verified(agent, active, activeVerdict!, key: const ValueKey('verified-section')),
                  if (previous != null) _Superseded(agent, previous, replacedBy: active?.seq ?? 0),
                ]);
              },
            ),
          ),
        ),
      ],
    );
  }
}

/// Used when the verdict the API sent is not for this assignment (or none is sent yet): never verified.
const _noVerdict = Verification(state: 'unverified', reasons: ['no verdict for this assignment yet']);

/// A replaced or closed assignment: its goal and state, and its own verdict only. The newer assignment's verdict is never shown here.
/// A replaced or closed assignment: its goal and state, its own report, and its own verdict only, fetched for this assignment
/// (`?assignment=`). The newer assignment's verdict is never shown here.
class _Superseded extends ConsumerWidget {
  final Agent agent;
  final Assignment a;
  final int replacedBy;
  const _Superseded(this.agent, this.a, {required this.replacedBy});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final fetched = ref.watch(assignmentVerificationProvider((agent.id, a.id)));
    final verdict = fetched.value == null ? null : verdictFor(a, fetched.value!);
    final head = replacedBy > 0 ? 'Assignment ${a.seq} · superseded by $replacedBy' : 'Assignment ${a.seq} · closed';
    return Container(
      key: const ValueKey('superseded-section'),
      margin: const EdgeInsets.only(top: 10),
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text(head, style: const TextStyle(color: C.dim, fontSize: 12)),
        const SizedBox(height: 4),
        Text(a.goal, style: const TextStyle(fontSize: 13.5)),
        _Reported(a, key: const ValueKey('superseded-reported')),
        if (fetched.hasError)
          Padding(
            padding: const EdgeInsets.only(top: 10),
            child: Text(apiErrorText(fetched.error!), key: const ValueKey('superseded-error'), style: const TextStyle(color: C.bad, fontSize: 12.5)),
          )
        else if (verdict == null)
          Padding(
            padding: const EdgeInsets.only(top: 10),
            child: Text(
              fetched.isLoading
                  ? "Loading this assignment's verdict…"
                  : replacedBy > 0
                      ? "No verdict kept for this assignment. The current verdict belongs to assignment $replacedBy and is not shown here."
                      : 'No verdict kept for this assignment.',
              style: const TextStyle(color: C.dim, fontSize: 12.5),
            ),
          )
        else
          _Verified(agent, null, verdict, key: const ValueKey('superseded-verdict')),
      ]),
    );
  }
}

class _AssignmentCard extends StatelessWidget {
  final Assignment a;
  /// The verdict's checks, matched by command. An informational one is a reference command, never required.
  final List<VerificationCheck> verdictChecks;
  /// The fallback when the verdict does not list a command: false for a non-code assignment, whose checks are reference commands.
  final bool checksRequired;
  const _AssignmentCard(this.a, {this.verdictChecks = const [], this.checksRequired = true});

  /// The verdict entry for declared check [i]. The backend keeps declaration order and always labels checks (`check N`), so the entry
  /// at the same position is the one with the same command; otherwise the label and command must both match.
  VerificationCheck? _verdictEntry(int i, AssignmentCheck c) {
    if (i < verdictChecks.length && verdictChecks[i].command == c.command) return verdictChecks[i];
    if (c.label.isEmpty) return null;
    return verdictChecks.where((x) => x.label == c.label && x.command == c.command).firstOrNull;
  }

  bool _required(int i, AssignmentCheck c) {
    final v = _verdictEntry(i, c);
    return v == null ? checksRequired : !v.informational;
  }

  @override
  Widget build(BuildContext context) {
    final required = <AssignmentCheck>[];
    final reference = <AssignmentCheck>[];
    for (var i = 0; i < a.checks.length; i++) {
      (_required(i, a.checks[i]) ? required : reference).add(a.checks[i]);
    }
    return Container(
      key: const ValueKey('assignment-card'),
      margin: const EdgeInsets.symmetric(vertical: 6),
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(color: C.panel, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Row(children: [
          Text('Assignment ${a.seq}', style: const TextStyle(color: C.dim, fontSize: 12)),
          const SizedBox(width: 8),
          Pill(a.kind),
        ]),
        const SizedBox(height: 6),
        Text(a.goal, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 14)),
        if (a.scope.isNotEmpty) _Field('Scope', a.scope),
        if (a.constraints.isNotEmpty) _Field('Constraints', a.constraints),
        if (a.deliverables.isNotEmpty) ...[
          const SizedBox(height: 8),
          const Text('Deliverables', style: TextStyle(color: C.dim, fontSize: 12)),
          for (final d in a.deliverables) Padding(padding: const EdgeInsets.only(top: 4), child: Text('· $d', style: const TextStyle(fontSize: 13))),
        ],
        if (a.acceptance.isNotEmpty) _Field('Acceptance', a.acceptance),
        const SizedBox(height: 8),
        const Text('Checks', key: ValueKey('card-required-heading'), style: TextStyle(color: C.dim, fontSize: 12)),
        if (a.checks.isEmpty)
          const Padding(padding: EdgeInsets.only(top: 4), child: Text('No checks declared.', style: TextStyle(color: C.dim, fontSize: 12.5)))
        else if (required.isEmpty)
          const Padding(padding: EdgeInsets.only(top: 4), child: Text('None required.', style: TextStyle(color: C.dim, fontSize: 12.5)))
        else
          for (final c in required) _commandLine(c, const TextStyle(fontSize: 12)),
        if (reference.isNotEmpty) ...[
          const SizedBox(height: 8),
          const Text('Reference checks (informational, not required)', key: ValueKey('card-reference-heading'), style: TextStyle(color: C.dim, fontSize: 12)),
          for (final c in reference) _commandLine(c, mono.copyWith(fontSize: 12, color: C.dim)),
        ],
      ]),
    );
  }

  Widget _commandLine(AssignmentCheck c, TextStyle style) => Padding(
        padding: const EdgeInsets.only(top: 4),
        child: Text('${c.label.isEmpty ? c.command : c.label}  ${c.command}', style: style),
      );
}

class _Field extends StatelessWidget {
  final String label, text;
  const _Field(this.label, this.text);
  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.only(top: 6),
        child: Text.rich(TextSpan(children: [
          TextSpan(text: '$label: ', style: const TextStyle(color: C.dim)),
          TextSpan(text: text),
        ]), style: const TextStyle(fontSize: 13)),
      );
}

/// What the cat says about this assignment's work, from its own report. Nothing here is checked.
class _Reported extends StatelessWidget {
  final Assignment a;
  const _Reported(this.a, {super.key});
  @override
  Widget build(BuildContext context) {
    final summary = reportedSummary(a);
    return Container(
      key: key ?? const ValueKey('reported-section'),
      margin: const EdgeInsets.only(top: 10),
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        const Text('REPORTED', style: TextStyle(color: C.dim, fontSize: 11, letterSpacing: 1)),
        const SizedBox(height: 6),
        Text(summary, key: const ValueKey('reported-text'), style: TextStyle(fontSize: 13, color: summary == notReported ? C.dim : null)),
        const SizedBox(height: 2),
        const Text("The cat's own account. Not checked.", style: TextStyle(color: C.dim, fontSize: 12)),
        EvidenceList(a.evidence),
      ]),
    );
  }
}

/// The checked side: the chip, the reasons, each check, and the supervisor's acknowledgement.
class _Verified extends ConsumerWidget {
  final Agent agent;
  final Assignment? active;
  final Verification v;
  const _Verified(this.agent, this.active, this.v, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final ack = active?.ack;
    final state = displayVerificationState(v);
    final color = switch (state) {
      'verified' => C.ok,
      'reviewed' => C.accent,
      'unverified' => C.warn,
      _ => C.dim,
    };
    final required = v.checks.where((c) => !c.informational).toList();
    final reference = v.checks.where((c) => c.informational).toList();
    return Container(
      margin: const EdgeInsets.only(top: 10),
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(color: C.panel, border: Border.all(color: color.withValues(alpha: .5)), borderRadius: BorderRadius.circular(10)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        const Text('Verdict', style: TextStyle(color: C.dim, fontSize: 11, letterSpacing: 1)),
        const SizedBox(height: 6),
        Row(children: [
          Pill(verificationChipText(state), key: const ValueKey('verification-chip'), dot: color),
        ]),
        for (final r in v.reasons)
          Padding(padding: const EdgeInsets.only(top: 4), child: Text('· $r', style: const TextStyle(color: C.dim, fontSize: 12.5))),
        if (v.completion.requirements.isNotEmpty) CompletionSection(agent, active, v),
        if (required.isNotEmpty) ...[
          const SizedBox(height: 8),
          for (final c in required) _CheckRow(c),
        ],
        if (reference.isNotEmpty) ...[
          const SizedBox(height: 8),
          const Text('Reference only, not required', key: ValueKey('informational-heading'), style: TextStyle(color: C.dim, fontSize: 12)),
          for (final c in reference) _CheckRow(c, informational: true),
        ],
        if (ack != null && state == 'reviewed')
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Text(ackLine(ack, DateTime.now().millisecondsSinceEpoch), key: const ValueKey('ack-line'), style: const TextStyle(fontSize: 12.5)),
          ),
        if (canAcknowledge(active, v))
          Padding(
            padding: const EdgeInsets.only(top: 10),
            child: OutlinedButton(
              key: const ValueKey('ack-button'),
              onPressed: () => _acknowledge(context, ref),
              child: const Text('Acknowledge'),
            ),
          ),
      ]),
    );
  }

  Future<void> _acknowledge(BuildContext context, WidgetRef ref) async {
    final a = active;
    if (a == null) return;
    final note = await showDialog<String>(context: context, builder: (ctx) => const _AckDialog());
    if (note == null || !context.mounted) return;
    await guarded(context, () => ref.read(apiProvider).ackAssignment(agent.id, a.id, note: note.trim()), ok: 'Acknowledged');
    ref.invalidate(assignmentsProvider);
    ref.invalidate(verificationProvider);
    ref.invalidate(assignmentVerificationProvider);
  }
}

class _CheckRow extends StatelessWidget {
  final VerificationCheck c;
  /// A reference command: shown with its name and command only, never with a state that could read as required.
  final bool informational;
  const _CheckRow(this.c, {this.informational = false});
  @override
  Widget build(BuildContext context) {
    if (informational) {
      return Padding(
        padding: const EdgeInsets.only(top: 4),
        child: Text('${c.label.isEmpty ? c.command : c.label}  ${c.command}', style: mono.copyWith(fontSize: 12, color: C.dim)),
      );
    }
    final (icon, color) = switch (c.state) {
      CheckState.passed => (Icons.check, C.ok),
      CheckState.failed => (Icons.close, C.bad),
      CheckState.running => (Icons.circle, C.blue),
      _ => (Icons.remove_circle_outline, C.warn),
    };
    final detail = [if (c.taskId.isNotEmpty) 'task ${c.taskId}', if (c.reason.isNotEmpty) c.reason].join(' · ');
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Icon(icon, size: 12, color: color),
        const SizedBox(width: 8),
        Expanded(
          child: Text.rich(TextSpan(children: [
            TextSpan(text: '${c.label.isEmpty ? c.command : c.label} · ${checkStateText(c.state)}'),
            if (detail.isNotEmpty) TextSpan(text: '  $detail', style: const TextStyle(color: C.dim, fontSize: 11.5)),
          ]), style: const TextStyle(fontSize: 12.5)),
        ),
      ]),
    );
  }
}

class _AckDialog extends StatefulWidget {
  const _AckDialog();
  @override
  State<_AckDialog> createState() => _AckDialogState();
}

class _AckDialogState extends State<_AckDialog> {
  final _note = TextEditingController();
  @override
  void dispose() {
    _note.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
        title: const Text('Acknowledge'),
        content: SizedBox(
          width: 420,
          child: TextField(controller: _note, autofocus: true, minLines: 1, maxLines: 4, decoration: const InputDecoration(labelText: 'Note (optional)')),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, _note.text), child: const Text('Acknowledge')),
        ],
      );
}
