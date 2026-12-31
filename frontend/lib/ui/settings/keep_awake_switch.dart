import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/theme.dart';

/// Settings > Cat Trees: *Keep this Mac awake while cats work* (node-local, on by default). The node holds a macOS
/// idle-sleep assertion while a turn or task runs and lets go 30 s after everything is idle; the subtitle says when it
/// holds it right now. Saves at once; the node's 400 sentence (if any) is shown under the switch.
class KeepAwakeSwitch extends ConsumerStatefulWidget {
  const KeepAwakeSwitch({super.key});
  @override
  ConsumerState<KeepAwakeSwitch> createState() => _KeepAwakeSwitchState();
}

class _KeepAwakeSwitchState extends ConsumerState<KeepAwakeSwitch> {
  bool _saving = false;
  String? _error;

  Future<void> _set(bool on) async {
    setState(() {
      _saving = true;
      _error = null;
    });
    try {
      await ref.read(apiProvider).setKeepAwake(on);
      if (!mounted) return;
      ref.invalidate(keepAwakeProvider);
      setState(() => _saving = false);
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
    final s = ref.watch(keepAwakeProvider).value;
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      SwitchListTile(
        key: const ValueKey('keep-awake-switch'),
        contentPadding: EdgeInsets.zero,
        title: const Text('Keep this Mac awake while cats work'),
        subtitle: Text(
          s == null
              ? 'Loading…'
              : s.keepAwake
                  ? (s.keepingAwake ? 'Holding the Mac awake now. It can still turn the display off.' : 'Not holding right now. The node holds it while a cat or task runs and lets go 30 s after everything is idle.')
                  : 'Off: the Mac may go to sleep while cats work.',
          style: const TextStyle(color: C.dim, fontSize: 12),
        ),
        value: s?.keepAwake ?? true,
        onChanged: s == null || _saving ? null : _set,
      ),
      if (_error != null) Text(_error!, key: const ValueKey('keep-awake-error'), style: const TextStyle(color: C.bad, fontSize: 12)),
    ]);
  }
}
