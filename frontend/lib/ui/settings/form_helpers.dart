import 'dart:math';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';
import 'package:meowstro/ui/settings/toys.dart';

String newCatSeed() => 'cat-${Random().nextInt(1 << 30).toRadixString(36)}';

Widget dropdownField<T>(T? value, List<(T, String)> items, void Function(T?) onChanged, {String? none, String? Function(T)? providerOf, Widget Function(T)? leadingOf}) => DropdownButtonFormField<T>(
      key: ValueKey(value),
      initialValue: items.any((e) => e.$1 == value) ? value : null,
      isExpanded: true,
      items: [if (none != null) DropdownMenuItem<T>(value: null, child: Text(none, style: const TextStyle(color: C.dim))), for (final e in items) DropdownMenuItem<T>(value: e.$1, child: providerOf?.call(e.$1) == null && leadingOf == null ? Text(e.$2) : Row(children: [providerOf?.call(e.$1) != null ? ProviderIcon(providerOf!(e.$1)!) : leadingOf!(e.$1), const SizedBox(width: 8), Flexible(child: Text(e.$2, overflow: TextOverflow.ellipsis))]))],
      onChanged: onChanged,
    );

Widget accountDropdown(List<Account> accts, String? value, void Function(String?) onChanged, {String? none}) =>
    dropdownField<String>(value, [for (final a in accts) (a.id, a.label)], onChanged, none: none, providerOf: (id) => accts.where((a) => a.id == id).firstOrNull?.provider);

/// Account of a new cat: the user's pick ('' = Automatic), else the project's default account; null = Automatic (the
/// node picks, POST /agents without account_id).
String? spawnAccount(List<Account> accts, String? picked, Iterable<Project> ps) {
  if (picked == '') return null;
  bool ok(String? id) => id != null && accts.any((a) => a.id == id);
  if (ok(picked)) return picked;
  for (final p in ps) {
    final id = p.settings['default_account_id']?.toString();
    if (ok(id)) return id;
  }
  return null;
}

ProviderInfo? infoFor(WidgetRef ref, String? accountId) {
  final accts = ref.watch(accountsProvider).value ?? const <Account>[];
  final infos = ref.watch(providerInfosProvider).value ?? const <ProviderInfo>[];
  final prov = accts.where((a) => a.id == accountId).firstOrNull?.provider;
  return infos.where((p) => p.id == prov).firstOrNull;
}

List<(String, String)> _opts(List<ModelOption> l) => [for (final m in l) if (m.id.isNotEmpty) (m.id, m.name)];

/// What a new kitten/Purrvisor starts with: the user's pick, else the provider default for [kind] (null = provider default).
String? withDefault(ProviderInfo? info, String kind, String field, String? picked) {
  if (picked != null) return picked;
  final d = info?.defaultFor(kind, field) ?? '';
  return d.isEmpty ? null : d;
}

/// Account to preselect: the user's pick, else the default account of the project(s), else the first account.
String? defaultAccount(List<Account> accts, String? picked, Iterable<Project> ps) {
  bool ok(String? id) => id != null && accts.any((a) => a.id == id);
  if (ok(picked)) return picked;
  for (final p in ps) {
    final id = p.settings['default_account_id']?.toString();
    if (ok(id)) return id;
  }
  return accts.firstOrNull?.id;
}

String? defaultNode(String? picked, Iterable<Project> ps) {
  if (picked != null) return picked;
  for (final p in ps) {
    final id = p.settings['default_node_id']?.toString();
    if (id != null && id.isNotEmpty) return id;
  }
  return null;
}

/// Model / effort / context-size dropdowns prefilled from the provider defaults.
Widget modelFields(ProviderInfo? info, String kind, {required String? model, required String? effort, required String? ctx, required void Function(String?) onModel, required void Function(String?) onEffort, required void Function(String?) onCtx}) {
  return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
    Labeled('Model', dropdownField<String>(withDefault(info, kind, 'model', model), _opts(info?.models ?? const []), onModel, none: 'Default')),
    if (info != null && info.efforts.isNotEmpty) Labeled('Effort', dropdownField<String>(withDefault(info, kind, 'effort', effort), _opts(info.efforts), onEffort, none: 'Default')),
    if (info != null && info.contexts.isNotEmpty) Labeled('Context size', dropdownField<String>(withDefault(info, kind, 'context_size', ctx), _opts(info.contexts), onCtx, none: 'Standard')),
  ]);
}

/// Toys section of the new-cat screens: starts from the Toybox defaults for [kind]; [override] is the user's own choice (null = follow the defaults).
Widget toysSection(WidgetRef ref, String kind, Set<String>? override, void Function(Set<String>?) set) {
  final cat = ref.watch(toysProvider).value;
  if (cat == null) return const SizedBox.shrink();
  final toys = cat.forKind(kind);
  final disabled = override ?? cat.disabled[kind] ?? <String>{};
  final on = toys.where((t) => t.locked || !disabled.contains(t.name)).length;
  return Card(
    margin: const EdgeInsets.symmetric(vertical: 8),
    child: ExpansionTile(
      shape: const Border(),
      title: const Text('Toys'),
      subtitle: Text('$on of ${toys.length} on · ${override == null ? 'Toybox defaults' : 'customised'}', style: const TextStyle(color: C.dim, fontSize: 12)),
      trailing: override == null ? null : TextButton(onPressed: () => set(null), child: const Text('Reset')),
      childrenPadding: const EdgeInsets.fromLTRB(16, 0, 16, 12),
      children: [ToyList(toys: toys, disabled: disabled, onChanged: (d) => set(d))],
    ),
  );
}
