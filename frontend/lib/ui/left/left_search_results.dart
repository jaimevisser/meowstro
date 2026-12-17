import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/theme.dart';

class LeftSearchResults extends ConsumerWidget {
  final List<Agent> agents;
  final List<Project> projects;
  const LeftSearchResults({super.key, required this.agents, required this.projects});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final res = ref.watch(searchResultsProvider);
    return res.when(
      loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
      error: (e, _) => Padding(padding: const EdgeInsets.all(12), child: Text('$e', style: const TextStyle(color: C.bad))),
      data: (hits) => hits.isEmpty
          ? const Padding(padding: EdgeInsets.all(12), child: Text('No results', style: TextStyle(color: C.dim)))
          : ListView(children: [
              for (final h in hits)
                ListTile(
                  dense: true,
                  title: Text(h.title, maxLines: 1, overflow: TextOverflow.ellipsis),
                  subtitle: Text('${h.kind} · ${h.snippet}', maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim, fontSize: 11)),
                  onTap: () {
                    final nav = ref.read(selectionProvider.notifier);
                    if (h.kind == 'project') {
                      nav.go(AppView.project, id: h.refId);
                    } else if (h.kind == 'feed') {
                      nav.go(AppView.hairballs);
                    } else if (agents.any((a) => a.id == h.refId)) {
                      nav.go(AppView.agent, id: h.refId);
                    } else if (projects.any((p) => p.id == h.refId)) {
                      nav.go(AppView.project, id: h.refId);
                    }
                  },
                ),
            ]),
    );
  }
}
