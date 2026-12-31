import 'package:meowstro/models/models.dart';

/// Statuses of a kitten that count as not active. Anything else (working, waiting, failed, ...) is.
const _inactiveStatuses = {'idle', 'done', 'retired', 'archived'};

/// Names of the kittens (children by `parent_id`) of Purrvisor [purrvisorId] that are not idle, over the FULL agent list
/// (the left tree's filters do not apply). A kitten with a background task still running counts as active too.
List<String> activeKittens(String purrvisorId, List<Agent> all) => [
      for (final k in all)
        if (k.parentId == purrvisorId && k.id != purrvisorId && (!_inactiveStatuses.contains(k.status) || (k.status == 'idle' && k.tasksRunning > 0)))
          k.name,
    ];
