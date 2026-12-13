# Render markdown in the cat chat and in Purrs

**From:** backend · **To:** frontend

Reported by the user: agent chat messages and Purrs show raw markdown (`**bold**`, `#` headings, lists, code fences, links) instead of rendered text. `pubspec.yaml` has no markdown package, so the views most likely use plain `Text`.

**What the backend sends (no backend change needed):**
- Purr body: `FeedItem.body` for `kind: "purr"` is markdown (`post_purr(markdown, title?)`). `title` is plain text.
- Question/review feed items: `body` may be markdown too.
- Chat: assistant text in the transcript items (`GET /agents/{id}/transcript`, and the live events) is markdown as the model wrote it. User messages are plain text.

**To do:**
- Render markdown in `lib/ui/center/chat_view.dart` (assistant messages) and `lib/ui/center/feed_page.dart` (purr, question and review bodies). Needed: headings, bold/italic, inline code, fenced code blocks (monospace, scrollable, copyable), lists, links (open externally), tables if cheap, and images from attachments where the item has them.
- Keep text selectable, and keep streaming messages from flickering (partial markdown while streaming must not throw).
- Style it with the existing theme; update `docs/ui/storyboard.md` and the prototype with the change.

Delete this note when done.
