
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/settings/local_model_state_row.dart';

/// `GET /local-model`, refreshed on WS `local_model.state` (see [LocalModelStateRow]).
final localModelStatusProvider = FutureProvider.autoDispose<LocalModelStatus>((ref) => ref.watch(apiProvider).localModel());

/// "2.5 GB", "4 GB".
String gbLabel(double gb) => gb == gb.roundToDouble() ? '${gb.round()} GB' : '${gb.toStringAsFixed(1)} GB';
