import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/settings/local_model.dart';
import 'package:meowstro/ui/theme.dart';

/// The state chip, Start/Stop and the memory note of a local-model account, shown in Settings > Accounts.
class LocalModelStateRow extends ConsumerStatefulWidget {
  final Account account;
  const LocalModelStateRow(this.account, {super.key});
  @override
  ConsumerState<LocalModelStateRow> createState() => _LocalModelStateRowState();
}

class _LocalModelStateRowState extends ConsumerState<LocalModelStateRow> {
  StreamSubscription<ApiEvent>? _sub;

  @override
  void initState() {
    super.initState();
    _sub = ref.read(eventStreamProvider).listen((e) {
      if (e.type == 'local_model.state') ref.invalidate(localModelStatusProvider);
    });
  }

  @override
  void dispose() {
    _sub?.cancel();
    super.dispose();
  }

  Future<void> _run(Future<void> Function() f) async {
    await guarded(context, f);
    ref.invalidate(localModelStatusProvider);
  }

  @override
  Widget build(BuildContext context) {
    final st = ref.watch(localModelStatusProvider);
    final api = ref.read(apiProvider);
    return st.when(
      loading: () => const Padding(padding: EdgeInsets.all(8), child: LinearProgressIndicator(minHeight: 1)),
      error: (e, _) => Padding(padding: const EdgeInsets.all(8), child: Text('$e', style: const TextStyle(color: C.bad, fontSize: 12))),
      data: (s) {
        if (s.accountId.isNotEmpty && s.accountId != widget.account.id) return const SizedBox.shrink();
        final running = s.state == 'ready' || s.state == 'starting';
        final color = switch (s.state) {
          'ready' => C.ok,
          'error' => C.bad,
          'starting' || 'stopping' => C.warn,
          _ => C.dim,
        };
        return Padding(
          key: const ValueKey('local-model-row'),
          padding: const EdgeInsets.fromLTRB(16, 0, 16, 12),
          child: Row(children: [
            Pill(s.state, key: const ValueKey('local-state'), dot: color),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                'Local model: ${s.model.isEmpty ? 'no model' : s.model}. Capped at about 4 GB of memory${s.idleStopInSecs > 0 ? ', stops after ${(s.idleStopInSecs / 60).ceil()} min idle' : ''}.',
                style: const TextStyle(color: C.dim, fontSize: 12),
              ),
            ),
            if (!running)
              OutlinedButton(key: const ValueKey('local-start'), onPressed: () => _run(api.localModelStart), child: const Text('Start'))
            else
              OutlinedButton(key: const ValueKey('local-stop'), onPressed: () => _run(api.localModelStop), child: const Text('Stop')),
          ]),
        );
      },
    );
  }
}
