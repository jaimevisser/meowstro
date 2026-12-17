import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/notifiers.dart';

/// Purr ids the app has marked read this session, ahead of the server's answer (optimistic unread badge).
final purrsReadLocallyProvider = NotifierProvider<IdSetNotifier, Set<String>>(IdSetNotifier.new);

/// Marks purrs read: shows them read at once, then dismisses each on the server. Returns the ids that failed (they are
/// unmarked again). With [silent] false the first failure is thrown after the cleanup, for buttons that report errors.
Future<Set<String>> markPurrsRead(WidgetRef ref, Iterable<String> ids, {bool silent = true}) async {
  final list = ids.toList();
  if (list.isEmpty) return {};
  final api = ref.read(apiProvider);
  final local = ref.read(purrsReadLocallyProvider.notifier);
  local.add(list);
  final failed = <String>{};
  Object? firstError;
  for (final id in list) {
    try {
      await api.dismissFeed(id);
    } catch (e) {
      failed.add(id);
      firstError ??= e;
    }
  }
  local.remove(failed);
  if (!silent && firstError != null) throw firstError;
  return failed;
}
