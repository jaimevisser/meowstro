
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';

/// Dropdown chips for model, effort and context size; only shown for what the agent's provider supports.
class SettingChips extends ConsumerWidget {
  final Agent a;
  const SettingChips(this.a, {super.key});

  Widget _chip(BuildContext context, WidgetRef ref, {required String key, required IconData icon, required String tip, required List<ModelOption> options, required String current, bool enabled = true, String? disabledTip}) {
    final shown = options.where((o) => o.id == current).firstOrNull?.name ?? (current.isEmpty ? options.first.name : current);
    final chip = Pill(shown, icon: icon);
    if (!enabled) return Tooltip(message: disabledTip ?? tip, child: Opacity(opacity: .5, child: chip));
    return PopupMenuButton<String>(
      tooltip: tip,
      initialValue: current,
      onSelected: (v) async {
        await guarded(context, () => ref.read(apiProvider).patchAgent(a.id, {'settings': {key: v.isEmpty ? null : v}}), ok: 'Applies from the next message');
        ref.invalidate(agentsProvider);
      },
      itemBuilder: (_) => [for (final o in options) PopupMenuItem(value: o.id, child: Text(o.name))],
      child: chip,
    );
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final accts = ref.watch(accountsProvider).value ?? const <Account>[];
    final infos = ref.watch(providerInfosProvider).value ?? const <ProviderInfo>[];
    final prov = accts.where((x) => x.id == a.accountId).firstOrNull?.provider;
    final info = infos.where((p) => p.id == prov).firstOrNull;
    if (info == null) return const SizedBox.shrink();
    final kind = a.isPurrvisor ? 'purrvisor' : 'agent';
    String eff(String own, String field) => own.isNotEmpty ? own : info.defaultFor(kind, field);
    final model = eff(a.model, 'model'), effort = eff(a.effort, 'effort'), ctx = eff(a.contextSize, 'context_size');
    final efforts = [for (final e in info.efforts) if (e.id != 'max' || model == 'opus') e];
    return Row(mainAxisSize: MainAxisSize.min, children: [
      if (info.models.length > 1) ...[_chip(context, ref, key: 'model', icon: Icons.memory, tip: 'Model', options: info.models, current: model), const SizedBox(width: 6)],
      if (efforts.length > 1) ...[_chip(context, ref, key: 'effort', icon: Icons.psychology_outlined, tip: 'Reasoning effort', options: efforts, current: effort), const SizedBox(width: 6)],
      if (info.contexts.length > 1)
        _chip(context, ref, key: 'context_size', icon: Icons.data_array, tip: 'Context size', options: info.contexts, current: ctx, enabled: model.isNotEmpty && model != 'haiku', disabledTip: 'Pick Opus or Sonnet to change the context size'),
    ]);
  }
}
