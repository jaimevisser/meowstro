/// Longest excerpt kept in `source_ref.quote`. The brief itself always carries the whole selection; the excerpt only
/// says where in the source it came from, so a huge selection does not bloat every queue payload.
const maxQuoteChars = 1000;

/// The `source_ref` object for a capture call; null when there is no source. [selection] is the exact selected text
/// (kept as is, only cut when longer than [maxQuoteChars], with `quote_truncated: true`). Fields are only added when
/// set, so a ref without a selection is exactly the old `{kind, id}`.
Map<String, dynamic>? sourceRef(String kind, String id, {String agentId = '', String selection = '', int seq = 0}) {
  if (kind.isEmpty || id.isEmpty) return null;
  final runes = selection.runes.toList();
  final cut = runes.length > maxQuoteChars;
  final quote = cut ? String.fromCharCodes(runes.take(maxQuoteChars)) : selection;
  return {
    'kind': kind,
    'id': id,
    if (agentId.isNotEmpty) 'agent_id': agentId,
    if (seq > 0) 'seq': seq,
    if (quote.trim().isNotEmpty) 'quote': quote,
    if (quote.trim().isNotEmpty && cut) 'quote_truncated': true,
  };
}

/// One line of the quoted excerpt for a banner or tooltip: whitespace collapsed, cut at [max] characters.
String quoteExcerpt(String quote, {int max = 160}) {
  final flat = quote.replaceAll(RegExp(r'\s+'), ' ').trim();
  final r = flat.runes.toList();
  return r.length <= max ? flat : '${String.fromCharCodes(r.take(max))}…';
}

/// Why a source cannot be opened, in one calm sentence (never an error: the source may simply be gone).
/// Not proof of deletion: the bounded read ended (page cap) or a page could not be loaded.
const sourceNotFoundHistoryText = "Couldn't find that message in the recent history. It may be older than what was searched. Open the chat and scroll up to look for it.";
const sourceLoadFailedText = "Couldn't load the conversation to find that message. Try again in a moment.";

/// The chat could not show a message that is loaded: say why instead of staying silent.
const sourceNotLoadedText = "That message is not in the loaded part of the conversation.";
const sourceHiddenText = "That message is hidden in this view. It was sent by another cat; the Messages tab shows it.";
const sourceNotShownText = "Couldn't scroll to that message. Scroll the chat to find it; it is highlighted when it appears.";

String sourceMissingText(String kind, {bool unknownKind = false}) {
  if (unknownKind) return 'This item has no source that can be opened.';
  return switch (kind) {
    'message' => 'That message is no longer in the conversation.',
    'purr' => 'That Purr is no longer listed.',
    'hairball' => 'That Hairball was answered or dismissed, so it is no longer listed.',
    _ => 'This item has no source that can be opened.',
  };
}
