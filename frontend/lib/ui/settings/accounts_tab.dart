import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/settings/account_card.dart';
import 'package:meowstro/ui/settings/balance_section.dart';
import 'package:meowstro/ui/settings/login_wizard.dart';
import 'package:meowstro/ui/settings/repo_credentials_section.dart';
import 'package:meowstro/ui/theme.dart';

class AccountsTab extends ConsumerWidget {
  const AccountsTab({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final accts = ref.watch(accountsProvider);
    return ListView(padding: const EdgeInsets.all(16), children: [
      Row(children: [
        const Expanded(child: Text('AI providers', style: TextStyle(fontWeight: FontWeight.w600))),
        FilledButton.icon(onPressed: () => showDialog<void>(context: context, builder: (_) => const LoginWizardDialog()), icon: const Icon(Icons.add, size: 16), label: const Text('Add account')),
      ]),
      const SizedBox(height: 12),
      accts.when(
        loading: () => const Center(child: CircularProgressIndicator(strokeWidth: 2)),
        error: (e, _) => Text('$e', style: const TextStyle(color: C.bad)),
        data: (list) => list.isEmpty
            ? const Text('No accounts yet. Add one to start agents.', style: TextStyle(color: C.dim))
            : Column(children: [
                for (final a in list) AccountCard(a),
              ]),
      ),
      const SizedBox(height: 28),
      const BalanceSection(),
      const SizedBox(height: 28),
      const RepoCredentialsSection(),
    ]);
  }
}
