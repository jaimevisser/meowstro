import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/models.dart';
import '../../state/connection.dart';
import '../../state/providers.dart';
import '../common/widgets.dart';
import '../theme.dart';

/// Switches for the toys (MCP tools) of one agent kind, grouped. [disabled] holds the toys that are turned off.
class ToyList extends StatelessWidget {
  final List<Toy> toys;
  final Set<String> disabled;
  final void Function(Set<String>) onChanged;
  const ToyList({super.key, required this.toys, required this.disabled, required this.onChanged});

  @override
  Widget build(BuildContext context) {
    final groups = <String, List<Toy>>{};
    for (final t in toys) {
      groups.putIfAbsent(t.group, () => []).add(t);
    }
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      for (final g in groups.entries) ...[
        Padding(
          padding: const EdgeInsets.only(top: 10, bottom: 2),
          child: Row(children: [
            Text(g.key.toUpperCase(), style: const TextStyle(fontSize: 10.5, letterSpacing: .8, color: C.dim)),
            const Spacer(),
            TextButton(
                style: TextButton.styleFrom(visualDensity: VisualDensity.compact, padding: const EdgeInsets.symmetric(horizontal: 6)),
                onPressed: () => onChanged({...disabled}..removeAll(g.value.map((t) => t.name))),
                child: const Text('all on', style: TextStyle(fontSize: 11))),
            TextButton(
                style: TextButton.styleFrom(visualDensity: VisualDensity.compact, padding: const EdgeInsets.symmetric(horizontal: 6)),
                onPressed: () => onChanged({...disabled, ...g.value.where((t) => !t.locked).map((t) => t.name)}),
                child: const Text('all off', style: TextStyle(fontSize: 11))),
          ]),
        ),
        for (final t in g.value)
          SwitchListTile(
            dense: true,
            contentPadding: EdgeInsets.zero,
            value: t.locked || !disabled.contains(t.name),
            onChanged: t.locked ? null : (v) => onChanged(v ? ({...disabled}..remove(t.name)) : {...disabled, t.name}),
            title: t.builtin
                ? Row(children: [Text(t.title), const SizedBox(width: 8), Pill(t.providers)])
                : Text(t.name, style: mono.copyWith(fontSize: 12.5)),
            subtitle: Text(t.locked ? '${_first(t.blurb)} (always on)' : _first(t.blurb), maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim, fontSize: 11.5)),
          ),
      ],
    ]);
  }
}

String _first(String s) {
  if (s.isEmpty) return s;
  final i = s.indexOf('. ');
  return i > 0 ? s.substring(0, i + 1) : s;
}

/// Settings → Toybox: which toys Purrvisors and kittens get by default.
class ToyboxTab extends ConsumerWidget {
  const ToyboxTab({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final cat = ref.watch(toysProvider);
    return cat.when(
      loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
      error: (e, _) => Center(child: Text('$e', style: const TextStyle(color: C.bad))),
      data: (c) => ListView(padding: const EdgeInsets.all(20), children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 720),
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              const Text('Toys are the Meowstro tools agents can play with (terminals, git, canvas, feeds…). These are the defaults for every new Purrvisor and kitten; you can still change them per cat when creating one. Changes apply to existing cats that have not been customised.', style: TextStyle(color: C.dim, fontSize: 12.5)),
              for (final kind in const [('purrvisor', 'Purrvisors'), ('agent', 'Kittens')]) ...[
                const SizedBox(height: 16),
                Card(
                  child: ExpansionTile(
                    initiallyExpanded: kind.$1 == 'purrvisor',
                    shape: const Border(),
                    title: Text(kind.$2),
                    subtitle: Text('${c.forKind(kind.$1).where((t) => t.locked || !(c.disabled[kind.$1] ?? {}).contains(t.name)).length} of ${c.forKind(kind.$1).length} toys on', style: const TextStyle(color: C.dim, fontSize: 12)),
                    childrenPadding: const EdgeInsets.fromLTRB(16, 0, 16, 12),
                    children: [
                      ToyList(
                        toys: c.forKind(kind.$1),
                        disabled: c.disabled[kind.$1] ?? {},
                        onChanged: (d) async {
                          await guarded(context, () => ref.read(apiProvider).setToyDefaults(kind.$1, d.toList()), ok: 'Saved');
                          ref.invalidate(toysProvider);
                        },
                      ),
                    ],
                  ),
                ),
              ],
            ]),
          ),
        ),
      ]),
    );
  }
}
