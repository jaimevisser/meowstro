import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';

/// Saves a cat's `settings` patch, then refetches the cats even if the save failed (the cat list must match the server).
Future<void> patchCatSettings(WidgetRef ref, String agentId, Json settings) async {
  try {
    await ref.read(apiProvider).patchAgent(agentId, {'settings': settings});
  } finally {
    ref.invalidate(agentsProvider);
  }
}
