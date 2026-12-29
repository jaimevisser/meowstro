import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/task_logic.dart';
import 'package:meowstro/ui/theme.dart';

/// Project settings: extra glob patterns left out of this node's snapshots of the project (one per line), on top of the
/// built-in secret excludes that always apply (.env, keys, provider homes). Node-local. Only affects jobs placed on workers.
class SnapshotExcludeSection extends ConsumerStatefulWidget {
  final String projectId;
  const SnapshotExcludeSection(this.projectId, {super.key});
  @override
  ConsumerState<SnapshotExcludeSection> createState() => _SnapshotExcludeSectionState();
}

class _SnapshotExcludeSectionState extends ConsumerState<SnapshotExcludeSection> {
  final _globs = TextEditingController();
  bool _seeded = false, _saving = false;
  String? _error, _saved;

  @override
  void dispose() {
    _globs.dispose();
    super.dispose();
  }

  /// Fills the editor once, from the saved list; after that the user's edit stays.
  void _seed(List<String> globs) {
    if (_seeded) return;
    _seeded = true;
    _globs.text = excludeListText(globs);
  }

  Future<void> _save() async {
    setState(() {
      _saving = true;
      _error = null;
      _saved = null;
    });
    try {
      final saved = await ref.read(apiProvider).setSnapshotExclude(widget.projectId, parseExcludeText(_globs.text));
      if (!mounted) return;
      ref.invalidate(snapshotExcludeProvider(widget.projectId));
      setState(() {
        _saving = false;
        _saved = 'Saved';
        _globs.text = excludeListText(saved);
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = e.message;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final async = ref.watch(snapshotExcludeProvider(widget.projectId));
    return Column(
      key: const ValueKey('snapshot-exclude'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const Text('Snapshot excludes', style: TextStyle(fontWeight: FontWeight.w600)),
        const SizedBox(height: 4),
        const Text(
          'Files left out of the snapshot when this project runs on another node, one git glob per line (for example generated/** or *.local). Secrets such as .env and keys are always left out.',
          style: TextStyle(color: C.dim, fontSize: 12),
        ),
        const SizedBox(height: 6),
        async.when(
          loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
          error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
          data: (globs) {
            _seed(globs);
            return Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
              TextField(key: const ValueKey('snapshot-exclude-field'), controller: _globs, minLines: 3, maxLines: 8, style: mono, decoration: const InputDecoration(hintText: 'generated/**')),
              const SizedBox(height: 8),
              Row(children: [
                FilledButton(key: const ValueKey('snapshot-exclude-save'), onPressed: _saving ? null : _save, child: const Text('Save')),
                const SizedBox(width: 10),
                if (_saved != null) Text(_saved!, key: const ValueKey('snapshot-exclude-saved'), style: const TextStyle(color: C.ok, fontSize: 12)),
                if (_error != null) Expanded(child: Text(_error!, key: const ValueKey('snapshot-exclude-error'), style: const TextStyle(color: C.bad, fontSize: 12))),
              ]),
            ]);
          },
        ),
      ],
    );
  }
}
