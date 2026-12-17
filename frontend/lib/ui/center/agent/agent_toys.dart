import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/toys.dart';
import 'package:meowstro/ui/theme.dart';

/// The toys that are off for [a]: the complement of its `enabled_toys` allow-list (set by a Purrvisor at spawn),
/// else its own `disabled_toys`, else the Toybox defaults for its kind.
Set<String> disabledToysOf(Agent a, ToyCatalog cat) {
  final kind = a.isPurrvisor ? 'purrvisor' : 'agent';
  final allowed = a.enabledToys;
  if (allowed != null) return {for (final t in cat.forKind(kind)) if (!t.locked && !allowed.contains(t.name)) t.name};
  return a.disabledToys ?? cat.disabled[kind] ?? <String>{};
}

/// Settings patch that stores a new set of disabled toys in the same form the agent already uses (allow-list stays an allow-list).
Map<String, dynamic> toySettingsPatch(Agent a, ToyCatalog cat, Set<String> disabled) {
  final kind = a.isPurrvisor ? 'purrvisor' : 'agent';
  if (a.enabledToys != null) {
    return {'enabled_toys': ([for (final t in cat.forKind(kind)) if (!t.locked && !disabled.contains(t.name)) t.name]..sort())};
  }
  return {'disabled_toys': disabled.toList()..sort()};
}

/// Header chip: how many toys the agent has; opens a dialog to see and change them.
class ToysChip extends ConsumerWidget {
  final Agent a;
  const ToysChip(this.a, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final cat = ref.watch(toysProvider).value;
    if (cat == null) return const SizedBox.shrink();
    final toys = cat.forKind(a.isPurrvisor ? 'purrvisor' : 'agent');
    final disabled = disabledToysOf(a, cat);
    final on = toys.where((t) => t.locked || !disabled.contains(t.name)).length;
    final tag = a.enabledToys != null ? 'chosen by its Purrvisor' : a.disabledToys != null ? 'customised' : 'Toybox defaults';
    return Tooltip(
      message: 'Toys: $on of ${toys.length} on ($tag)',
      child: InkWell(
        borderRadius: BorderRadius.circular(12),
        onTap: () => showDialog(context: context, builder: (_) => _AgentToysDialog(a, cat)),
        child: Pill('$on/${toys.length} toys', icon: Icons.toys_outlined),
      ),
    );
  }
}

class _AgentToysDialog extends ConsumerStatefulWidget {
  final Agent a;
  final ToyCatalog cat;
  const _AgentToysDialog(this.a, this.cat);
  @override
  ConsumerState<_AgentToysDialog> createState() => _AgentToysDialogState();
}

class _AgentToysDialogState extends ConsumerState<_AgentToysDialog> {
  late Set<String> disabled = disabledToysOf(widget.a, widget.cat);
  bool dirty = false;

  @override
  Widget build(BuildContext context) {
    final a = widget.a;
    final toys = widget.cat.forKind(a.isPurrvisor ? 'purrvisor' : 'agent');
    return AlertDialog(
      title: Text('${a.name}\'s toys'),
      content: SizedBox(
        width: 520,
        height: 480,
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(
            a.enabledToys != null
                ? 'Chosen by its Purrvisor when it was spawned: only the toys switched on here are available. Toys added later stay off.'
                : a.disabledToys != null ? 'Customised for this cat.' : 'Follows the Toybox defaults.',
            style: const TextStyle(color: C.dim, fontSize: 12),
          ),
          const SizedBox(height: 8),
          Expanded(child: SingleChildScrollView(child: ToyList(toys: toys, disabled: disabled, onChanged: (d) => setState(() { disabled = d; dirty = true; })))),
        ]),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(context), child: const Text('Close')),
        FilledButton(
          onPressed: !dirty
              ? null
              : () async {
                  final nav = Navigator.of(context);
                  await guarded(context, () => ref.read(apiProvider).patchAgent(a.id, {'settings': toySettingsPatch(a, widget.cat, disabled)}), ok: 'Applies from the next message');
                  ref.invalidate(agentsProvider);
                  nav.pop();
                },
          child: const Text('Save'),
        ),
      ],
    );
  }
}
