import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/common/cat_painter.dart';

/// A cat avatar for a feed item or boop, which only know the agent's id and seed: looks up whether that agent is a
/// Purrvisor (bow tie) in the agent list.
class AgentCat extends ConsumerWidget {
  final String agentId, seed;
  final double size;
  const AgentCat({super.key, required this.agentId, required this.seed, this.size = 30});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final purr = ref.watch(agentsProvider).value?.any((a) => a.id == agentId && a.isPurrvisor) ?? false;
    return CatAvatar(seed, size: size, bowtie: purr);
  }
}
