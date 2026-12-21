import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/balance_logic.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/account_switch.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/left/balance_row.dart';
import 'package:meowstro/ui/theme.dart';

/// The balancing suggestions: one row per move, each with a Move button that asks through the account-switch dialog.
/// Nothing moves without that confirmation. [pageContext] is the screen the dialog was opened from (the toast goes there).
class BalanceDialog extends ConsumerWidget {
  final BuildContext pageContext;
  const BalanceDialog({super.key, required this.pageContext});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final explain = ref.watch(balanceExplainProvider);
    final agents = ref.watch(agentsProvider).value ?? const <Agent>[];
    final accounts = ref.watch(accountsProvider).value ?? const <Account>[];
    final infos = ref.watch(providerInfosProvider).value ?? const <ProviderInfo>[];
    String accountLabel(String id) => accounts.where((a) => a.id == id).firstOrNull?.label ?? id;
    return AlertDialog(
      key: const ValueKey('balance-dialog'),
      title: const Text('Balancing suggestions'),
      content: SizedBox(
        width: 460,
        child: explain.when(
          loading: () => const Padding(padding: EdgeInsets.all(16), child: Center(child: CircularProgressIndicator(strokeWidth: 2))),
          error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
          data: (data) {
            if (data.suggestions.isEmpty) return _EmptyState(skipped: data.skipped);
            return SingleChildScrollView(
              child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
                const Text('Idle cats on an account that is running out. Each move starts a new session, keeps the model when the target serves it, and asks first.', style: TextStyle(color: C.dim, fontSize: 12)),
                const SizedBox(height: 10),
                for (final s in data.suggestions)
                  BalanceRow(
                    s,
                    agent: agents.where((a) => a.id == s.agentId).firstOrNull,
                    fromLabel: accountLabel(s.fromAccountId),
                    toLabel: accountLabel(s.toAccountId),
                    onMove: (agent) => _move(context, ref, s, agent, accounts, infos),
                  ),
              ]),
            );
          },
        ),
      ),
      actions: [TextButton(onPressed: () => Navigator.pop(context), child: const Text('Close'))],
    );
  }

  /// Opens the existing confirm dialog for [s] (keep_model on). Closes this list once the cat has moved.
  Future<void> _move(BuildContext context, WidgetRef ref, BalanceSuggestion s, Agent agent, List<Account> accounts, List<ProviderInfo> infos) async {
    final to = accounts.where((a) => a.id == s.toAccountId).firstOrNull;
    if (to == null) {
      toast(pageContext, 'That account is no longer available on this node.', error: true);
      return;
    }
    final fromProvider = accounts.where((a) => a.id == s.fromAccountId).firstOrNull?.provider ?? '';
    String providerName(String id) => infos.where((p) => p.id == id).firstOrNull?.name ?? id;
    final note = moveNote(s: s, cur: agent.model, fromProvider: fromProvider, providerName: providerName);
    final moved = await switchAccount(pageContext, ref, agent, to, keepModel: true, note: note);
    if (moved && context.mounted) Navigator.pop(context);
  }
}

class _EmptyState extends StatelessWidget {
  final List<BalanceSkipped> skipped;
  const _EmptyState({required this.skipped});
  @override
  Widget build(BuildContext context) => Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
        const Text('Nothing to move right now.', key: ValueKey('balance-empty')),
        const SizedBox(height: 4),
        const Text('Suggestions appear when an account is running out and an idle cat could use another one.', style: TextStyle(color: C.dim, fontSize: 12)),
        if (skipped.isNotEmpty) ...[
          const SizedBox(height: 12),
          const Text('Left out', style: TextStyle(color: C.dim, fontSize: 11, letterSpacing: .8)),
          for (final k in skipped)
            Padding(
              padding: const EdgeInsets.only(top: 3),
              child: Text('${k.label.isEmpty ? k.accountId : k.label}: ${k.reason}', style: const TextStyle(fontSize: 12)),
            ),
        ],
      ]);
}
