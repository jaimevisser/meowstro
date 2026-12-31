
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/kitten_activity.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/replica_logic.dart';
import 'package:meowstro/ui/center/agent/agent_toys.dart';
import 'package:meowstro/ui/center/chat/account_switch.dart';
import 'package:meowstro/ui/center/chat/project_switcher.dart';
import 'package:meowstro/ui/center/chat/setting_chips.dart';
import 'package:meowstro/ui/common/cat_painter.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

class AgentHeader extends ConsumerWidget {
  final Agent a;
  const AgentHeader(this.a, {super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final all = ref.watch(agentsProvider).value ?? const <Agent>[];
    final parent = parentLabel(a, all);
    final parentAgent = a.parentId.isEmpty ? null : all.where((p) => p.id == a.parentId).firstOrNull;
    final projectName = (ref.watch(projectsProvider).value ?? const <Project>[]).where((p) => p.id == a.projectId).firstOrNull?.name ?? '';
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
      decoration: const BoxDecoration(color: C.panel, border: Border(bottom: BorderSide(color: C.line))),
      child: Row(children: [
        CatAvatar(a.avatarSeed, size: 32, bowtie: a.isPurrvisor),
        const SizedBox(width: 10),
        Text(a.name, style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 14)),
        const SizedBox(width: 8),
        StatusDot(a.status, tasksRunning: a.tasksRunning, contextTokens: a.contextTokens, contextWindow: a.contextWindow, compacting: a.statusText == 'compacting', activeKittens: a.isPurrvisor ? activeKittens(a.id, all) : const []),
        const SizedBox(width: 4),
        // Status text is laid out first at its natural width (capped); chips get the rest.
        ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 320),
          child: Text(a.statusText.isEmpty ? a.status : a.statusText, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim, fontSize: 11.5)),
        ),
        const SizedBox(width: 12),
        Expanded(
          child: Wrap(spacing: 6, runSpacing: 4, alignment: WrapAlignment.end, crossAxisAlignment: WrapCrossAlignment.center, children: [
            if (a.accountLabel.isNotEmpty || a.accountId.isNotEmpty) AccountSwitcher(a),
            if (a.replica) Tooltip(message: replicaNote(a), child: Pill('Read-only · ${a.nodeName}', icon: Icons.lock_outline))
            else if (a.nodeName.isNotEmpty) Pill(a.nodeName, icon: Icons.dns_outlined),
            SettingChips(a),
            ToysChip(a),
            if (a.isScratch) ProjectSwitcher(a),
            if (!a.isScratch && !a.isPurrvisor && projectName.isNotEmpty) Pill(projectName, icon: Icons.folder_outlined),
            if (parent.isNotEmpty)
              Tooltip(
                message: 'Spawned by $parent. Open it.',
                child: InkWell(
                  key: const ValueKey('parent-link'),
                  borderRadius: BorderRadius.circular(10),
                  onTap: a.parentId.isEmpty && parentAgent == null ? null : () => ref.read(selectionProvider.notifier).go(AppView.agent, id: parentAgent?.id ?? a.parentId),
                  child: Pill('↳ $parent'),
                ),
              ),
            // the branch and worktree stay reachable here for debugging
            if (a.branch.isNotEmpty && !a.replica) Tooltip(message: a.worktreePath.isEmpty ? a.branch : 'worktree ${a.worktreePath}', child: Pill(a.branch, icon: Icons.call_split)),
            if (a.readyToLand && !a.replica) const Tooltip(message: 'Done with unlanded commits for a while', child: Pill('ready to land', icon: Icons.flight_land)),
            if (a.status == 'working' && !a.replica) TinyIcon(Icons.stop_circle_outlined, 'Interrupt', () => guarded(context, () => ref.read(apiProvider).cancel(a.id))),
            if (a.changes.files > 0 && !a.replica)
              TextButton(
                  onPressed: () => ref.read(selectionProvider.notifier).go(AppView.agent, id: a.id, forceDiff: true),
                  child: Text('${a.changes.files} files +${a.changes.added} -${a.changes.removed}', style: const TextStyle(fontSize: 11.5))),
          ]),
        ),
      ]),
    );
  }
}
