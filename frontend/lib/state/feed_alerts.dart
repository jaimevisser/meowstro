import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/dock_attention.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/system_notifier.dart';
import 'package:meowstro/state/ui_prefs.dart';

/// Hairballs are the feed kinds that need the user; purrs are progress updates.
bool isHairballKind(String kind) =>
    kind == 'question' || kind == 'approval' || kind == 'diff';

/// Payload of a feed notification: the view to open and the feed item, e.g. `purrs|01M9...`.
String feedPayload(AppView view, String feedId) => '${view.name}|$feedId';

/// Opens the purr or hairball a notification points at: the view, with the entry selected (highlighted).
void openFeedPayload(Ref ref, String payload) {
  final sep = payload.indexOf('|');
  if (sep <= 0) return;
  final view = AppView.values
      .where((v) => v.name == payload.substring(0, sep))
      .firstOrNull;
  if (view == null) return;
  ref
      .read(selectionProvider.notifier)
      .go(view, feedId: payload.substring(sep + 1));
}

/// Shows a system notification for each new purr or hairball whose switch in Settings > UI is on.
/// "New" means created after this watcher started (so replayed history stays quiet) and not seen before (so a
/// replay after a reconnect does not repeat it).
class FeedAlerts {
  FeedAlerts(this._ref, this._sys, this._since, this._dock);
  final Ref _ref;
  final SystemNotifier _sys;
  final int _since;
  final DockAttention _dock;
  final _seen = <String>{};

  void onEvent(ApiEvent e) {
    if (e.type != 'feed.created') return;
    final f = FeedItem.fromJson(e.payload);
    if (f.id.isEmpty || e.at < _since || !_seen.add(f.id)) return;
    final purr = f.kind == 'purr';
    if (!purr && !isHairballKind(f.kind)) return;
    if (!purr && _ref.read(bounceDockProvider)) {
      unawaited(bounceForHairball(_dock));
    }
    final on = _ref.read(purr ? notifyPurrsProvider : notifyHairballsProvider);
    if (!on) return;
    final firstLine = f.body
        .split('\n')
        .map((l) => l.trim())
        .firstWhere((l) => l.isNotEmpty, orElse: () => '');
    final title = f.title.isNotEmpty
        ? f.title
        : (firstLine.isNotEmpty
              ? firstLine
              : (purr ? 'New purr' : 'New hairball'));
    final body = [
      f.agentName,
      if (firstLine.isNotEmpty && firstLine != title) firstLine,
    ].where((s) => s.isNotEmpty).join(': ');
    _sys.show(
      title: title,
      body: body,
      payload: feedPayload(purr ? AppView.purrs : AppView.hairballs, f.id),
    );
  }
}

/// Starts the feed alerts (once, kept alive). Clicking a notification opens its entry.
final feedAlertsProvider = Provider<FeedAlerts>((ref) {
  final sys = ref.watch(systemNotifierProvider);
  final alerts = FeedAlerts(
    ref,
    sys,
    DateTime.now().millisecondsSinceEpoch,
    ref.watch(dockAttentionProvider),
  );
  unawaited(sys.init(onTap: (p) => openFeedPayload(ref, p)));
  final sub = ref.watch(eventStreamProvider).listen(alerts.onEvent);
  ref.onDispose(sub.cancel);
  return alerts;
});
