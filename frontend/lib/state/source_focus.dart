import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/messages.dart';
import 'package:meowstro/state/selection.dart';
import 'package:meowstro/state/source_logic.dart';
import 'package:meowstro/state/ui_state.dart';

/// The source a work item pointed at: the chat message, Purr or Hairball that is highlighted until dismissed.
/// [nonce] changes on every jump so opening the same source twice scrolls again.
class SourceFocus {
  final String kind, id, quote;
  /// the cat whose chat holds the message (messages only; empty for Purrs and Hairballs)
  final String agentId;
  final int nonce;
  const SourceFocus(this.kind, this.id, {this.quote = '', this.agentId = '', this.nonce = 0});
  bool matches(String k, String i) => kind == k && id == i;
}

class SourceFocusNotifier extends Notifier<SourceFocus?> {
  int _n = 0;
  @override
  SourceFocus? build() => null;
  void show(String kind, String id, {String quote = '', String agentId = ''}) => state = SourceFocus(kind, id, quote: quote, agentId: agentId, nonce: ++_n);
  void clear() => state = null;
}

final sourceFocusProvider = NotifierProvider<SourceFocusNotifier, SourceFocus?>(SourceFocusNotifier.new);

/// How many transcript pages "open the source" may read to find an old message.
const maxSourcePages = 15;

/// What opening a source did: [ok] it navigated; otherwise [message] says why not, as a plain sentence.
class SourceResult {
  final bool ok;
  final String message;
  const SourceResult.opened() : ok = true, message = '';
  const SourceResult.missing(this.message) : ok = false;
}

/// Navigates to the source of a work item: the message in its chat, the Purr or the Hairball, and highlights it.
/// Strictly read-only: it reads lists and transcript pages (GET) and changes the selection and the highlight, and
/// never sends, patches, enqueues or dispatches anything. A source that is gone or unreadable is a [SourceResult.missing].
/// [fallbackAgentId] (the item's own Purrvisor) is where an old message ref, which has no `agent_id`, is looked for.
Future<SourceResult> openSource(ProviderContainer c, SourceRef src, {String fallbackAgentId = ''}) async {
  if (!src.canOpen) return SourceResult.missing(sourceMissingText(src.kind, unknownKind: true));
  try {
    switch (src.kind) {
      case 'message':
        return await _openMessage(c, src, fallbackAgentId);
      case 'purr':
        final items = await c.read(purrsProvider.future);
        if (!items.any((f) => f.id == src.id)) return SourceResult.missing(sourceMissingText('purr'));
        c.read(sourceFocusProvider.notifier).show('purr', src.id, quote: src.quote);
        c.read(selectionProvider.notifier).go(AppView.purrs, feedId: src.id);
        return const SourceResult.opened();
      default:
        final items = await c.read(feedProvider.future);
        if (!items.any((f) => f.id == src.id)) return SourceResult.missing(sourceMissingText('hairball'));
        c.read(sourceFocusProvider.notifier).show('hairball', src.id, quote: src.quote);
        c.read(selectionProvider.notifier).go(AppView.hairballs, feedId: src.id);
        return const SourceResult.opened();
    }
  } catch (_) {
    return const SourceResult.missing("Couldn't reach the source right now. Try again in a moment.");
  }
}

Future<SourceResult> _openMessage(ProviderContainer c, SourceRef src, String fallbackAgentId) async {
  final agents = await c.read(agentsProvider.future);
  // The ref names the cat whose chat holds the message: only that chat is ever read, never the queue owner's (the item
  // may have been queued into, or transferred to, another Purrvisor). Only an old ref without agent_id falls back.
  final candidates = [if (src.agentId.isNotEmpty) src.agentId else if (fallbackAgentId.isNotEmpty) fallbackAgentId];
  for (final id in candidates) {
    if (!agents.any((a) => a.id == id)) continue; // the cat is gone
    final p = messagesProvider(id);
    var st = await c.read(p.future);
    var pages = 0;
    // Reads one page at a time, newest to oldest. Absence is only PROVEN at the start of the transcript or once the
    // pages have gone past the message's seq. Hitting [maxSourcePages] (15 x 200) or a page that makes no progress
    // (loadEarlier swallows errors) proves nothing: that is reported as "couldn't find it", never as deleted.
    bool pastSeq() => src.seq > 0 && st.messages.isNotEmpty && st.messages.first.seq <= src.seq;
    while (!st.messages.any((m) => m.id == src.id)) {
      if (!st.hasMoreBefore || pastSeq()) return SourceResult.missing(sourceMissingText('message'));
      if (pages++ >= maxSourcePages) return const SourceResult.missing(sourceNotFoundHistoryText);
      final count = st.messages.length, first = st.messages.isEmpty ? 0 : st.messages.first.seq;
      await c.read(p.notifier).loadEarlier();
      st = c.read(p).value ?? st;
      if (st.messages.length == count && (st.messages.isEmpty ? 0 : st.messages.first.seq) == first) {
        return const SourceResult.missing(sourceLoadFailedText); // no progress: do not loop, do not claim deletion
      }
    }
    c.read(agentTabProvider.notifier).set(id, AgentTab.chat);
    c.read(sourceFocusProvider.notifier).show('message', src.id, quote: src.quote, agentId: id);
    c.read(selectionProvider.notifier).go(AppView.agent, id: id);
    return const SourceResult.opened();
  }
  return SourceResult.missing(sourceMissingText('message'));
}
