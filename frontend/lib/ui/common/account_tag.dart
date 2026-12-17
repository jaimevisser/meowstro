
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/provider_icon.dart';

/// Provider icon followed by the account name the user gave it. Resolves the account by id so renames show up everywhere.
class AccountTag extends ConsumerWidget {
  final String accountId;
  final String fallback;
  final TextStyle? style;
  final double iconSize;
  const AccountTag(this.accountId, {super.key, this.fallback = '', this.style, this.iconSize = 14});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final a = (ref.watch(accountsProvider).value ?? const <Account>[]).where((a) => a.id == accountId).firstOrNull;
    return Row(mainAxisSize: MainAxisSize.min, children: [
      if (a != null) Padding(padding: const EdgeInsets.only(right: 5), child: ProviderIcon(a.provider, size: iconSize)),
      Flexible(child: Text(a?.label ?? fallback, style: style, overflow: TextOverflow.ellipsis)),
    ]);
  }
}
