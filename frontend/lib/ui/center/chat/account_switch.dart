import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// How long a switch waits for a working cat to stop after "Stop and switch" (the same patience as the Stop button).
const switchStopPatience = Duration(seconds: 8);
const _pollEvery = Duration(milliseconds: 500);

/// Accounts a cat can run on from this node: not the local model (its own flow), and on this node when the account says which nodes it is on.
List<Account> usableAccounts(List<Account> all, Agent a) => [
      for (final x in all)
        if (x.protocol != 'local-llm' && (x.id == a.accountId || x.nodes.isEmpty || a.nodeId.isEmpty || x.nodes.any((n) => n.nodeId == a.nodeId))) x,
    ];

/// The account chip of a cat. Click for the accounts; picking another one asks first, then switches (PATCH /agents/{id} account_id).
class AccountSwitcher extends ConsumerWidget {
  final Agent a;
  const AccountSwitcher(this.a, {super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final accounts = usableAccounts(ref.watch(accountsProvider).value ?? const <Account>[], a);
    final infos = ref.watch(providerInfosProvider).value ?? const <ProviderInfo>[];
    String providerName(String id) => infos.where((p) => p.id == id).firstOrNull?.name ?? id;
    return PopupMenuButton<String>(
      key: const ValueKey('account-switch'),
      tooltip: 'Account: switch the cat to another one',
      onSelected: (id) {
        final acc = accounts.where((x) => x.id == id).firstOrNull;
        if (acc != null && acc.id != a.accountId) switchAccount(context, ref, a, acc);
      },
      itemBuilder: (_) => [
        for (final x in accounts)
          PopupMenuItem<String>(
            key: ValueKey('account-option-${x.id}'),
            value: x.id,
            child: Row(mainAxisSize: MainAxisSize.min, children: [
              SizedBox(width: 18, child: x.id == a.accountId ? const Icon(Icons.check, size: 16, color: C.accent) : null),
              ProviderIcon(x.provider, size: 14),
              const SizedBox(width: 8),
              Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
                Text(x.label, style: const TextStyle(fontSize: 13)),
                Text(providerName(x.provider), style: const TextStyle(color: C.dim, fontSize: 11)),
              ]),
            ]),
          ),
      ],
      child: AccountPill(a.accountId, fallback: a.accountLabel),
    );
  }
}

/// Asks, then switches the cat to [acc]. A cat that is working answers 409: offer to stop it first.
/// [keepModel] sends `keep_model: true` (a balancing move: the node refuses with 400 instead of resetting the model);
/// [note] is an extra line for the confirm dialog (e.g. a cross-provider move). True when the cat was switched.
Future<bool> switchAccount(BuildContext context, WidgetRef ref, Agent a, Account acc, {bool keepModel = false, String note = ''}) async {
  final yes = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: Text('Switch ${a.name} to ${acc.label}?'),
      content: Text([
        'The conversation continues in a new provider session with a recap of the recent messages. The model setting may reset.',
        if (note.isNotEmpty) note,
      ].join('\n\n')),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
        FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Switch')),
      ],
    ),
  );
  if (yes != true || !context.mounted) return false;
  final api = ref.read(apiProvider);
  final body = {'account_id': acc.id, if (keepModel) 'keep_model': true};
  try {
    await api.patchAgent(a.id, body);
  } on ApiException catch (e) {
    if (!context.mounted) return false;
    if (e.status == 409) {
      return _stopAndSwitch(context, ref, a, acc, keepModel: keepModel);
    }
    toast(context, e.message, error: true);
    return false;
  } catch (e) {
    if (context.mounted) toast(context, '$e', error: true);
    return false;
  }
  ref.invalidate(agentsProvider);
  if (context.mounted) toast(context, 'Switched to ${acc.label}');
  return true;
}

Future<bool> _stopAndSwitch(BuildContext context, WidgetRef ref, Agent a, Account acc, {bool keepModel = false}) async {
  final go = await showDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: Text('Stop ${a.name} first?'),
      content: Text('${a.name} is working. Stop it, then switch to ${acc.label}.'),
      actions: [
        TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
        FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Stop and switch')),
      ],
    ),
  );
  if (go != true || !context.mounted) return false;
  final api = ref.read(apiProvider);
  try {
    await api.cancel(a.id);
  } catch (e) {
    if (context.mounted) toast(context, '$e', error: true);
    return false;
  }
  final free = await _waitNotWorking(api, a.id);
  if (!context.mounted) return false;
  if (!free) {
    toast(context, '${a.name} is still working. Try switching again in a moment.', error: true);
    ref.invalidate(agentsProvider);
    return false;
  }
  try {
    await api.patchAgent(a.id, {'account_id': acc.id, if (keepModel) 'keep_model': true});
  } catch (e) {
    if (context.mounted) toast(context, '$e', error: true);
    ref.invalidate(agentsProvider);
    return false;
  }
  ref.invalidate(agentsProvider);
  if (context.mounted) toast(context, 'Switched to ${acc.label}');
  return true;
}

/// Polls the cat's status until it is no longer working, for at most [switchStopPatience]. False if it never stopped.
Future<bool> _waitNotWorking(ApiClient api, String id) async {
  final polls = switchStopPatience.inMilliseconds ~/ _pollEvery.inMilliseconds;
  for (var i = 0; i < polls; i++) {
    await Future<void>.delayed(_pollEvery);
    try {
      final x = (await api.agents()).where((x) => x.id == id).firstOrNull;
      if (x == null || x.status != 'working') return true;
    } catch (_) {
      // a failed poll is retried until the patience runs out
    }
  }
  return false;
}
