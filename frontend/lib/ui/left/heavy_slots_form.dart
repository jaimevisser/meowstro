import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/task_logic.dart';
import 'package:meowstro/ui/theme.dart';

/// The heavy slot count (node-local, 1..64). Validated here the way the node does; the node's 400 sentence is shown when
/// it refuses anyway. Saving starts queued tasks at once when the count goes up.
class HeavySlotsForm extends ConsumerStatefulWidget {
  const HeavySlotsForm({super.key});
  @override
  ConsumerState<HeavySlotsForm> createState() => _HeavySlotsFormState();
}

class _HeavySlotsFormState extends ConsumerState<HeavySlotsForm> {
  final _slots = TextEditingController();
  bool _seeded = false, _saving = false;
  String? _error, _saved;

  @override
  void dispose() {
    _slots.dispose();
    super.dispose();
  }

  /// Fills the field once, from the saved value; after that the user's edit stays.
  void _seed(TaskLimits l) {
    if (_seeded) return;
    _seeded = true;
    _slots.text = '${l.heavySlots}';
  }

  Future<void> _save() async {
    final err = taskLimitError(_slots.text);
    if (err != null) {
      setState(() {
        _error = err;
        _saved = null;
      });
      return;
    }
    setState(() {
      _saving = true;
      _error = null;
      _saved = null;
    });
    try {
      final out = await ref.read(apiProvider).setTaskLimits(TaskLimits(heavySlots: int.parse(_slots.text.trim())));
      if (!mounted) return;
      ref.invalidate(taskLimitsProvider);
      ref.invalidate(taskSlotsProvider);
      setState(() {
        _saving = false;
        _saved = 'Saved';
        _slots.text = '${out.heavySlots}';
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
    final async = ref.watch(taskLimitsProvider);
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      const Text('Heavy slots', style: TextStyle(fontWeight: FontWeight.w600)),
      const SizedBox(height: 4),
      const Text('How many heavy tasks run at once on this node. The rest wait in the queue, in turn across cats.', style: TextStyle(color: C.dim, fontSize: 12)),
      const SizedBox(height: 10),
      async.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (l) {
          _seed(l);
          return Row(children: [
            SizedBox(
              width: 90,
              child: TextField(key: const ValueKey('heavy-slots-field'), controller: _slots, decoration: const InputDecoration(labelText: 'Slots (1–64)'), keyboardType: TextInputType.number),
            ),
            const SizedBox(width: 12),
            FilledButton(key: const ValueKey('heavy-slots-save'), onPressed: _saving ? null : _save, child: const Text('Save')),
            const SizedBox(width: 12),
            if (_saved != null) Text(_saved!, key: const ValueKey('heavy-slots-saved'), style: const TextStyle(color: C.ok, fontSize: 12)),
            if (_error != null) Expanded(child: Text(_error!, key: const ValueKey('heavy-slots-error'), style: const TextStyle(color: C.bad, fontSize: 12))),
          ]);
        },
      ),
    ]);
  }
}
