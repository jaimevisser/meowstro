
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/pill.dart';
import 'package:meowstro/ui/common/provider_icon.dart';
import 'package:meowstro/ui/theme.dart';

/// A Pill for an account: provider icon + user-given name.
class AccountPill extends ConsumerWidget {
  final String accountId;
  final String fallback;
  const AccountPill(this.accountId, {super.key, this.fallback = ''});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final a = (ref.watch(accountsProvider).value ?? const <Account>[]).where((a) => a.id == accountId).firstOrNull;
    return Pill(a?.label ?? fallback, leading: a == null ? const Icon(Icons.key, size: 12, color: C.dim) : ProviderIcon(a.provider, size: 12));
  }
}
