import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/balance_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/theme.dart';

/// Settings > Accounts: the balancing thresholds (node-local). Validated here the same way the node does, and the node's
/// 400 sentence is shown when it refuses anyway.
class BalanceSection extends ConsumerStatefulWidget {
  const BalanceSection({super.key});
  @override
  ConsumerState<BalanceSection> createState() => _BalanceSectionState();
}

class _BalanceSectionState extends ConsumerState<BalanceSection> {
  final _exhausted = TextEditingController(), _near = TextEditingController(), _horizon = TextEditingController(), _headroom = TextEditingController(), _spawnFree = TextEditingController();
  bool _seeded = false, _saving = false, _autoSwitch = true;
  String? _error, _saved;

  @override
  void dispose() {
    for (final c in [_exhausted, _near, _horizon, _headroom, _spawnFree]) {
      c.dispose();
    }
    super.dispose();
  }

  /// Fills the fields once, from the saved values; after that the user's edits stay.
  void _seed(BalanceSettings s) {
    if (_seeded) return;
    _seeded = true;
    _exhausted.text = numText(s.exhaustedPct);
    _near.text = numText(s.nearPct);
    _horizon.text = numText(s.horizonHours);
    _headroom.text = numText(s.minHeadroomPct);
    _spawnFree.text = numText(s.spawnMinFreePct);
    _autoSwitch = s.autoSwitch;
  }

  /// The form as numbers, or null when a field is not a number.
  BalanceSettings? _parsed() {
    final e = double.tryParse(_exhausted.text.trim()), n = double.tryParse(_near.text.trim()), h = double.tryParse(_horizon.text.trim()), m = double.tryParse(_headroom.text.trim()), f = double.tryParse(_spawnFree.text.trim());
    if (e == null || n == null || h == null || m == null || f == null) return null;
    return BalanceSettings(exhaustedPct: e, nearPct: n, horizonHours: h, minHeadroomPct: m, spawnMinFreePct: f, autoSwitch: _autoSwitch);
  }

  Future<void> _save() async {
    final s = _parsed();
    final err = s == null ? 'Enter numbers in every field.' : balanceError(s);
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
      final out = await ref.read(apiProvider).setBalanceSettings(s!);
      if (!mounted) return;
      ref.invalidate(balanceSettingsProvider);
      ref.invalidate(balanceExplainProvider);
      setState(() {
        _saving = false;
        _saved = 'Saved';
        _exhausted.text = numText(out.exhaustedPct);
        _near.text = numText(out.nearPct);
        _horizon.text = numText(out.horizonHours);
        _headroom.text = numText(out.minHeadroomPct);
        _spawnFree.text = numText(out.spawnMinFreePct);
        _autoSwitch = out.autoSwitch;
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
    final async = ref.watch(balanceSettingsProvider);
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      const Text('Balancing', style: TextStyle(fontWeight: FontWeight.w600)),
      const SizedBox(height: 4),
      const Text(
        'When an account is running out, idle cats are suggested a move to one with room. A new cat without a chosen account gets the account with the credits that expire soonest and has at least "New cat min free" left. Thresholds are per node. Percentages are of a usage window.',
        style: TextStyle(color: C.dim, fontSize: 12),
      ),
      const SizedBox(height: 12),
      async.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (s) {
          _seed(s);
          return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Wrap(spacing: 12, runSpacing: 10, children: [
              _field('balance-exhausted', 'Exhausted at %', _exhausted),
              _field('balance-near', 'Near at %', _near),
              _field('balance-horizon', 'Horizon (hours)', _horizon),
              _field('balance-headroom', 'Min headroom %', _headroom),
              _field('balance-spawn-free', 'New cat min free %', _spawnFree),
            ]),
            SwitchListTile(
              key: const ValueKey('balance-auto-switch'),
              contentPadding: EdgeInsets.zero,
              title: const Text('Switch accounts on a usage limit'),
              subtitle: Text(
                _autoSwitch
                    ? 'A cat whose account hits its limit moves to the account with the most room and carries on. With no room anywhere it waits for the reset.'
                    : 'Off: a cat whose account hits its limit stops as failed.',
                style: const TextStyle(color: C.dim, fontSize: 12),
              ),
              value: _autoSwitch,
              onChanged: _saving
                  ? null
                  : (v) => setState(() {
                        _autoSwitch = v;
                        _saved = null;
                      }),
            ),
            const SizedBox(height: 4),
            Row(children: [
              FilledButton(key: const ValueKey('balance-save'), onPressed: _saving ? null : _save, child: const Text('Save')),
              const SizedBox(width: 12),
              if (_saved != null) Text(_saved!, key: const ValueKey('balance-saved'), style: const TextStyle(color: C.ok, fontSize: 12)),
              if (_error != null) Expanded(child: Text(_error!, key: const ValueKey('balance-error'), style: const TextStyle(color: C.bad, fontSize: 12))),
            ]),
          ]);
        },
      ),
    ]);
  }

  Widget _field(String key, String label, TextEditingController c) => SizedBox(
        width: 150,
        child: TextField(
          key: ValueKey(key),
          controller: c,
          keyboardType: TextInputType.number,
          decoration: InputDecoration(labelText: label, isDense: true),
          onChanged: (_) {
            if (_error != null || _saved != null) {
              setState(() {
                _error = null;
                _saved = null;
              });
            }
          },
        ),
      );
}

/// A threshold as the field shows it: "95" for a whole value, "92.5" otherwise.
String numText(double v) => v == v.truncateToDouble() ? '${v.toInt()}' : '$v';
