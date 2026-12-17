import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Default model / effort / context size for new kittens and Purrvisors of a provider (shared by all its accounts).
class ProviderDefaults extends ConsumerWidget {
  final String provider;
  const ProviderDefaults(this.provider, {super.key});

  Widget _pick(BuildContext context, WidgetRef ref, ProviderInfo info, String kind, String field, String label, List<ModelOption> options) {
    final cur = info.defaultFor(kind, field);
    return Expanded(
      child: Padding(
        padding: const EdgeInsets.only(right: 8),
        child: DropdownButtonFormField<String>(
          initialValue: options.any((o) => o.id == cur) ? cur : '',
          isExpanded: true,
          decoration: InputDecoration(labelText: label, isDense: true),
          items: [for (final o in options) DropdownMenuItem(value: o.id, child: Text(o.id.isEmpty ? 'Provider default' : o.name))],
          onChanged: (v) async {
            final d = {
              'model': info.defaultFor(kind, 'model'),
              'effort': info.defaultFor(kind, 'effort'),
              'context_size': info.defaultFor(kind, 'context_size'),
              field: v ?? '',
            };
            await guarded(context, () => ref.read(apiProvider).setProviderDefaults(provider, kind, d), ok: 'Default saved');
            ref.invalidate(providerInfosProvider);
          },
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final info = ref.watch(providerInfosProvider).value?.where((p) => p.id == provider).firstOrNull;
    if (info == null) return const Padding(padding: EdgeInsets.all(12), child: LinearProgressIndicator(minHeight: 2));
    final hasAny = info.models.length > 1 || info.efforts.length > 1 || info.contexts.length > 1;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 4, 8, 14),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        const Divider(height: 1),
        const SizedBox(height: 10),
        const Text('Defaults', style: TextStyle(fontWeight: FontWeight.w600)),
        const Text('Used when a kitten or Purrvisor has no setting of its own. Applies to every account of this provider.', style: TextStyle(color: C.dim, fontSize: 11.5)),
        if (!hasAny) const Padding(padding: EdgeInsets.only(top: 8), child: Text('This provider has no model options.', style: TextStyle(color: C.dim))),
        if (hasAny)
          for (final kind in const [('purrvisor', 'Purrvisors'), ('agent', 'Kittens')]) ...[
            const SizedBox(height: 10),
            Text(kind.$2, style: const TextStyle(fontSize: 12, color: C.dim)),
            const SizedBox(height: 4),
            Row(children: [
              if (info.models.length > 1) _pick(context, ref, info, kind.$1, 'model', 'Model', info.models),
              if (info.efforts.length > 1) _pick(context, ref, info, kind.$1, 'effort', 'Effort', info.efforts),
              if (info.contexts.length > 1) _pick(context, ref, info, kind.$1, 'context_size', 'Context size', info.contexts),
            ]),
          ],
      ]),
    );
  }
}
