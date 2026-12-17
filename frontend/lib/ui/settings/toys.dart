import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/settings/tool_use_tab.dart';

/// A collapsible section header: chevron, group name, and a slot for counters on the right.
class _GroupHeader extends StatelessWidget {
  final String name;
  final bool open;
  final VoidCallback onTap;
  final List<Widget> trailing;
  const _GroupHeader({required this.name, required this.open, required this.onTap, this.trailing = const []});
  @override
  Widget build(BuildContext context) => InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: 6),
          child: Row(children: [
            Icon(open ? Icons.expand_more : Icons.chevron_right, size: 18, color: C.dim),
            const SizedBox(width: 4),
            Text(name.toUpperCase(), style: const TextStyle(fontSize: 10.5, letterSpacing: .8, color: C.dim)),
            const Spacer(),
            ...trailing,
          ]),
        ),
      );
}

Widget _count(int on, int total) => Text('$on/$total on', style: TextStyle(fontSize: 11, color: on == 0 ? C.dim : C.text));

/// Switches for the toys (MCP tools) of one agent kind, grouped into collapsible sections. [disabled] holds the toys that are turned off.
class ToyList extends StatefulWidget {
  final List<Toy> toys;
  final Set<String> disabled;
  final void Function(Set<String>) onChanged;
  const ToyList({super.key, required this.toys, required this.disabled, required this.onChanged});
  @override
  State<ToyList> createState() => _ToyListState();
}

class _ToyListState extends State<ToyList> {
  final Set<String> _open = {};

  @override
  Widget build(BuildContext context) {
    final disabled = widget.disabled, onChanged = widget.onChanged;
    final groups = <String, List<Toy>>{};
    for (final t in widget.toys) {
      groups.putIfAbsent(t.group, () => []).add(t);
    }
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      for (final g in groups.entries) ...[
        _GroupHeader(
          name: g.key,
          open: _open.contains(g.key),
          onTap: () => setState(() => _open.contains(g.key) ? _open.remove(g.key) : _open.add(g.key)),
          trailing: [
            _count(g.value.where((t) => t.locked || !disabled.contains(t.name)).length, g.value.length),
            if (_open.contains(g.key)) ...[
              TextButton(
                  style: TextButton.styleFrom(visualDensity: VisualDensity.compact, padding: const EdgeInsets.symmetric(horizontal: 6)),
                  onPressed: () => onChanged({...disabled}..removeAll(g.value.map((t) => t.name))),
                  child: const Text('all on', style: TextStyle(fontSize: 11))),
              TextButton(
                  style: TextButton.styleFrom(visualDensity: VisualDensity.compact, padding: const EdgeInsets.symmetric(horizontal: 6)),
                  onPressed: () => onChanged({...disabled, ...g.value.where((t) => !t.locked).map((t) => t.name)}),
                  child: const Text('all off', style: TextStyle(fontSize: 11))),
            ],
          ],
        ),
        if (_open.contains(g.key))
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

/// Settings → Toybox: one table, a row per toy and a column per kind (Purrvisor, Kitten).
class ToyboxTab extends ConsumerStatefulWidget {
  const ToyboxTab({super.key});
  @override
  ConsumerState<ToyboxTab> createState() => _ToyboxTabState();
}

class _ToyboxTabState extends ConsumerState<ToyboxTab> {
  static const _colW = 86.0;
  final Set<String> _open = {};

  @override
  Widget build(BuildContext context) {
    final cat = ref.watch(toysProvider);
    return cat.when(
      loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
      error: (e, _) => Center(child: Text('$e', style: const TextStyle(color: C.bad))),
      data: (c) {
        final groups = <String, List<Toy>>{};
        for (final t in c.toys) {
          groups.putIfAbsent(t.group, () => []).add(t);
        }
        Future<void> set(String kind, Toy t, bool on) async {
          final d = {...(c.disabled[kind] ?? <String>{})};
          on ? d.remove(t.name) : d.add(t.name);
          await guarded(context, () => ref.read(apiProvider).setToyDefaults(kind, d.toList()), ok: 'Saved');
          ref.invalidate(toysProvider);
        }

        Widget cell(String kind, Toy t) {
          if (kind == 'agent' && t.purrvisorOnly) return const SizedBox(width: _colW, child: Center(child: Text('—', style: TextStyle(color: C.dim))));
          final on = t.locked || !(c.disabled[kind] ?? <String>{}).contains(t.name);
          return SizedBox(width: _colW, child: Center(child: Checkbox(value: on, onChanged: t.locked ? null : (v) => set(kind, t, v ?? false))));
        }

        Widget counter(String kind, List<Toy> ts) {
          final mine = ts.where((t) => !(kind == 'agent' && t.purrvisorOnly)).toList();
          if (mine.isEmpty) return const Text('—', style: TextStyle(color: C.dim));
          return _count(mine.where((t) => t.locked || !(c.disabled[kind] ?? <String>{}).contains(t.name)).length, mine.length);
        }

        Widget head(String text) => SizedBox(width: _colW, child: Center(child: Text(text, style: const TextStyle(fontWeight: FontWeight.w600))));
        return ListView(padding: const EdgeInsets.all(20), children: [
          Center(
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 820),
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                const Text('Toys are the tools agents can play with: the Meowstro tools (terminals, git, canvas, feeds…) and each provider\'s built-in tools. These are the defaults for every new Purrvisor and kitten; you can change them per cat on the new-cat screen. Cats that were not customised follow changes here.', style: TextStyle(color: C.dim, fontSize: 12.5)),
                const SizedBox(height: 14),
                Card(
                  child: Padding(
                    padding: const EdgeInsets.fromLTRB(16, 10, 8, 10),
                    child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                      Row(children: [const Expanded(child: SizedBox()), head('Purrvisor'), head('Kitten')]),
                      const Divider(height: 14),
                      for (final g in groups.entries) ...[
                        _GroupHeader(
                          name: g.key,
                          open: _open.contains(g.key),
                          onTap: () => setState(() => _open.contains(g.key) ? _open.remove(g.key) : _open.add(g.key)),
                          trailing: [
                            for (final kind in const ['purrvisor', 'agent'])
                              SizedBox(width: _colW, child: Center(child: counter(kind, g.value))),
                          ],
                        ),
                        if (_open.contains(g.key))
                         for (final t in g.value)
                          Padding(
                            padding: const EdgeInsets.symmetric(vertical: 2),
                            child: Row(children: [
                              Expanded(
                                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                                  t.builtin ? Row(children: [Text(t.title), const SizedBox(width: 8), Pill(t.providers)]) : Text(t.name, style: mono.copyWith(fontSize: 12.5)),
                                  Text(t.locked ? '${_first(t.blurb)} (always on)' : _first(t.blurb), maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim, fontSize: 11.5)),
                                ]),
                              ),
                              cell('purrvisor', t),
                              cell('agent', t),
                            ]),
                          ),
                      ],
                    ]),
                  ),
                ),
                const SizedBox(height: 28),
                const Text('Tool use', style: TextStyle(fontWeight: FontWeight.w600)),
                const SizedBox(height: 4),
                const Text('How the cats use the Meowstro tools. Turn a tool off by default for the cats it is unused with, using the block icon.', style: TextStyle(color: C.dim, fontSize: 12.5)),
                const SizedBox(height: 12),
                const ToolUseSection(),
              ]),
            ),
          ),
        ]);
      },
    );
  }
}
