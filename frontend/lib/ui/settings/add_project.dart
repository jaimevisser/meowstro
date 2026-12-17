
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

class AddProjectScreen extends ConsumerStatefulWidget {
  const AddProjectScreen({super.key});
  @override
  ConsumerState<AddProjectScreen> createState() => _AddProjectState();
}

class _AddProjectState extends ConsumerState<AddProjectScreen> {
  final q = TextEditingController(), emptyName = TextEditingController();
  List<GithubRepo> repos = [];
  bool loading = false;
  String? error;

  Future<void> _search() async {
    setState(() {
      loading = true;
      error = null;
    });
    try {
      final r = await ref.read(apiProvider).githubRepos(q.text.trim());
      if (mounted) setState(() => repos = r);
    } catch (e) {
      if (mounted) setState(() => error = '$e');
    } finally {
      if (mounted) setState(() => loading = false);
    }
  }

  Future<void> _create(Json body) async {
    final nav = ref.read(selectionProvider.notifier);
    Project? p;
    final ok = await guarded(context, () async => p = await ref.read(apiProvider).createProject(body), ok: 'Project created');
    ref.invalidate(projectsProvider);
    if (ok && p != null) nav.go(AppView.project, id: p!.id);
  }

  @override
  Widget build(BuildContext context) {
    return DefaultTabController(
      length: 3,
      child: PageFrame(
        title: 'Add project',
        child: Column(children: [
          const Align(alignment: Alignment.centerLeft, child: TabBar(isScrollable: true, tabAlignment: TabAlignment.start, indicatorColor: C.accent, tabs: [Tab(text: 'GitHub'), Tab(text: 'From node'), Tab(text: 'Empty')])),
          Expanded(
            child: TabBarView(children: [
              Padding(
                padding: const EdgeInsets.all(16),
                child: Column(children: [
                  Row(children: [
                    Expanded(child: TextField(controller: q, onSubmitted: (_) => _search(), decoration: const InputDecoration(hintText: 'Search your GitHub repos', prefixIcon: Icon(Icons.search, size: 16)))),
                    const SizedBox(width: 8),
                    FilledButton(onPressed: _search, child: const Text('Search')),
                  ]),
                  const SizedBox(height: 8),
                  if (loading) const LinearProgressIndicator(minHeight: 2),
                  if (error != null) Text(error!, style: const TextStyle(color: C.bad)),
                  Expanded(
                    child: ListView(children: [
                      for (final r in repos)
                        ListTile(
                          dense: true,
                          leading: const Icon(Icons.folder_outlined, size: 18),
                          title: Text(r.name),
                          subtitle: Text(r.description, maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim)),
                          trailing: OutlinedButton(onPressed: () => _create({'name': r.name.split('/').last, 'upstream_kind': 'github', 'upstream_url': r.url}), child: const Text('Add')),
                        ),
                    ]),
                  ),
                ]),
              ),
              const Center(child: Text('Listing projects on peer nodes needs an API endpoint (see NOTES.md).', style: TextStyle(color: C.dim))),
              Padding(
                padding: const EdgeInsets.all(16),
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Labeled('Project name', TextField(controller: emptyName)),
                  FilledButton(onPressed: () => _create({'name': emptyName.text.trim(), 'upstream_kind': 'none'}), child: const Text('Create empty project')),
                ]),
              ),
            ]),
          ),
        ]),
      ),
    );
  }
}
