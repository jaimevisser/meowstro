# UI storyboard

Interactive version: [prototype/index.html](prototype/index.html) (open in a browser). Frames below describe the intended states.

## Layout (desktop)

```
┌────────────────┬──────────────────────────────────────┬───────────────────────┐
│ LEFT (280)     │ CENTER (flex)                        │ RIGHT (400, optional) │
│ 🔍 Search ⌘K   │  chat  — when agent/Purrvisor chosen │  diff / changed files │
│ 🧶 Hairballs 3 │  canvas — when project chosen        │  for the agent or the │
│ PROJECTS       │                                      │  selected feed item   │
│ PURRVISORS     │                                      │                       │
│ KITTENS        │                                      │                       │
│ ▂▂▂ usage ▂▂▂  │                                      │                       │
└────────────────┴──────────────────────────────────────┴───────────────────────┘
 There is no in-app title bar (the native window bar is enough). Node badges sit in the left pane, just above the Litter box:
 ● macbook   ● lab-box · docker: isolated   ○ nas offline
```

Panes are resizable. The right pane shows the diff/changed files when the selection has open changes and is hidden otherwise. A compact **usage widget** is pinned to the bottom of the left pane.

### Litter box (usage widget) — bottom of the left pane

Clicking an account row (its name and bars) opens **Settings on the Accounts (providers) tab**; the row shows a pointer cursor and the tooltip "Open providers settings". The meter-unavailable reason stays on hover. One compact row per logged-in account in a shared grid: the account (provider mark and name) in a column as wide as the widest name, then the period labels (5h, week, month, small and dim) in one column, then the bars, so bars line up across accounts with a few pixels between label and bar. Each bar is stacked tightly under the one above. No percentage labels: the reset time and the percentage are in each bar's tooltip. A bar is **accent-coloured** while usage runs ahead of its period (the used share is above the elapsed share of the period, the tick). Otherwise it is green, or red at 90% and above. There is no amber. Data comes from `account_usage` (sampled by the node that runs the account; synced to peers). A feed item is raised when an account crosses 90% or is rate-limited, offering to switch agents to another account.

## Left pane, top to bottom

0. **⚙ Settings** icon at the very top-left, above search. Opens Settings in the centre pane with six tabs (the prototype mirrors the app):
   - **Accounts**: list of provider accounts with per-node login status and credential kind (portable token vs interactive login); *Add account* wizard: choose a provider card (Claude, GitHub Copilot), optional label, then guided sign-in (browser opens, or a one-time code is shown with a Copy button); no protocol choice and no terminal (optional "Show details"). The provider step also offers **Local model (Ollama)**, which has no login (see `docs/local-models.md`, "Adding it"). It asks `GET /local-model/setup`: if Ollama is missing it says "Ollama is not installed. Install it with:" with the install line (`brew install ollama`, copyable) and a **Check again** button. If Ollama is found it shows the model picker: installed models first, then the suggestions (qwen3:4b, about 2.5 GB, "fits in 4 GB") not yet installed, and a free-text model name. An installed model is added at once (`POST /accounts`, provider `ollama`, protocol `local-llm`, `settings.model`). A model that is not installed shows **Download (about N GB)**; clicking it is the consent, the download starts (`POST /local-model/pull`) and a progress bar follows the WS `local_model.pull` events (completed of total), with **Cancel download** (`DELETE /local-model/pull`). When the download is done the account is added; an error is shown inline and nothing is added. Each local-model account row shows its state chip (stopped, starting, ready, stopping, error) from `GET /local-model`, refreshed on `local_model.state`, with **Start** / **Stop** and the note "Capped at about 4 GB of memory" (and the idle stop time).
   - Each account card expands to **Defaults**: model, effort and context size per provider, separately for kittens and Purrvisors.
   - **Cat Trees** (nodes): list of nodes (this device, homelab, offline ones) with docker mode, agents, accounts; rename with the pencil (this device's name persists across restarts; for peers it is only a local label); clicking a node chip in the left pane opens this tab; a **Pairing key of this node** card at the top (masked; show, copy, *Rotate* with a confirmation: nodes paired with the old key lose access); *Add cat tree* flow (URL + the other node's pairing key, from `meowstro pair` or from that node's own card; then review capabilities); settings for this node (docker mode, max agents, listener auth).
   - **Storage**: where the node keeps its database, project repos and worktrees (e.g. `~/meowstro`); *Move and restart* relocates everything, read-only when the data dir is fixed by flag/env (Docker).
   - **Connection**: server URL and token, live-update status.
   - **UI**: two switches, both off by default and remembered on this device (SharedPreferences, like the last view):
     - *Hide cat-to-cat messages in the chat*: the cat's chat tab leaves out messages sent by another cat (a message with a `from` that is not this cat). Your messages and the cat's own stay. The Messages tab still shows everything.
     - *Filter cats by selection*: the Purrvisors and Kittens lists show only the cats related to the selection (rules below). Each filtered header (Purrvisors, Kittens) gets a small grey filter icon (`filter_alt_outlined`, `C.dim`) whose tooltip says what the filter is; a list that is not filtered gets no icon. With nothing relevant selected (Hairballs, Purrs, Boops, a new form…) nothing is filtered.

1. **Search** — FTS across projects, agents, transcripts, feed. ⌘K focuses.
2. **Boops** (below Purrs) opens an automation view: cards with cat, trigger summary, next/last boop (schedule only), pause switch, *Boop now*, edit, delete; *New boop* dialog picks the cat, message and source. The source is **Schedule** (once / daily / weekly / every N min|h) or **On node start**, which fires once each time the node starts (about 5 s after it comes up) and has no schedule fields and no next time. Its card reads "Every time the node starts". An unknown source shows its raw name. The Boops row in the sidebar is neutral (grey icon, no accent): accent is reserved for things that need the user (Hairballs, unread Purrs).
3. **Hairballs** and **Purrs** — two entries, no list of items in the sidebar. *Hairballs* (badge = open count) opens a feed in the main pane of everything that needs the user: questions escalated by Purrvisors (kittens ask their Purrvisor first), reviews/diffs (button opens the diff in the right pane). Free-text questions get an answer box. *Purrs* (badge = unread) opens a feed of progress updates that Purrvisors post with `post_purr`. Unread purrs show a small accent dot that fades once read. A purr counts as seen once its row has been at least half on screen for about 1.5 s while the app window is focused and the Purrs view is showing (not on app start, and not while scrolled out or the window is in the background); it is then marked read on the server, in one batch per check, and the badge drops at once. New purrs that arrive while the view is open are marked the same way; ones that arrive while it is closed stay unread. Failed marks are retried the next time the row is seen. "Mark all read" clears the badge.
3. **Projects** (header has ＋ to add a project) — folder icon, name, upstream kind (github / mesh), agent count; a ⚙ appears on hover at the right and opens **Project settings** in the centre pane.
4. **Purrvisors** (header ＋ creates one; ⚙ on hover opens its settings) — cat icon at left, name, projects covered, status dot (with the context ring, see Kittens).
5. **Kittens** (working agents) (header ＋ opens the spawn form) — cat icon, name, `project · ↳ parent` (the cat that spawned it; nothing for a kitten without one), status dot (pulsing green = working, orange = waiting on you, grey = idle). A cat with a background task still running (`task_start`) pulses **teal** whatever its status, except that a working cat keeps its green and a failed one stays red; the dot returns to its status colour when the last task exits. **Context ring:** a cat with a known context (`context_tokens`, the tokens of its last model call) has a 2px ring around its dot, filling as the context grows toward 200k tokens (dim up to 100k, accent above). No ring while the context is unknown (0). Hovering the dot shows the status words, the context ("Working · 112k context"), and "· tasks running" when tasks run; the pulsing teal and green states keep their pulse inside the ring.

**Collapsing sections.** The Projects, Purrvisors and Kittens headers toggle their list: click the title or the chevron (▸ collapsed, ▾ open) and only the header stays. The ＋ in each header keeps working. The collapsed sections are remembered across restarts.

**Filter cats by selection** (Settings > UI, see above). Which cats stay listed:
- A **project** selected (its project views: canvas, files, git, settings): the cats whose projects include it (`project_ids`, or `project_id` when that list is empty). Projects are not filtered.
- A **Purrvisor** selected (its chat or its settings): the kittens below it, including kittens spawned by kittens (`parent_id`, followed down the tree). Only the Kittens list is narrowed; the Purrvisors list stays whole, and only the Kittens header shows the filter icon.
- A **kitten** selected: its parent (a Purrvisor, or the kitten that spawned it), its siblings (kittens with the same parent) and itself. A kitten without a parent lists only itself.
- The filter icon's tooltip gives the rule in words, e.g. "Only cats in project meow", "Only the kittens of Whiskers", "Only Biscuit, Whiskers and siblings".

Avatars are deterministic from `avatar_seed`: fur colour, marking (patch, stripes, mask, bicolour, tuxedo, star, none), eye colour, ear/nose tint. Same seed → same cat on every device. **Purrvisors wear a bow tie** like the logo's, in a colour derived from their seed (kittens go without); the bow has its own hash, so it never changes the cat underneath.

## Storyboard

### Project settings
Cog on a project row (opens the project's Settings tab): general (name, default branch), upstream and per-node replica sync state, **project context** (instructions for every agent on the project), agent defaults (account, node, branch prefix, auto-checkpoint, approval before PR/push, docker allowed), worktree setup and test commands, archive/remove.

### Purrvisor settings / new Purrvisor
Identity (name, re-roll cat), **role & context** markdown that works like an AGENTS.md giving the Purrvisor its purpose (with templates: project lead, reviewer, release manager…), project access, account, host node (defaults to the always-on node), limits (max children, depth), permissions (spawn, message, merge/PR without asking, add projects) and notification level. Reachable from the ⚙ on its row or the chat header.

### Slash commands in the composer
Typing `/` shows a filtered menu (commands differ for agents and Purrvisors); `@` mentions files/agents/nodes; `!` runs a shell command as a visible task. Full list in [slash-commands.md](slash-commands.md).

### Switching a cat's account
The header's account chip (Purrvisors and kittens) is a menu. It lists the accounts the cat can run on: not the local model (its own flow in Settings), and only accounts on the cat's node (or accounts that do not say which nodes they are on). Each row shows the account label, the provider name, and a check on the current one. Picking another account asks first: **Switch <cat> to <label>?** with the explanation "The conversation continues in a new provider session with a recap of the recent messages. The model setting may reset." and [Switch] [Cancel]. A successful switch (`PATCH /agents/{id}` `account_id`) shows "Switched to <label>" and the chip shows the new account. A refusal (400) shows the server's message as a toast and changes nothing. If the cat is working (409), the user is offered **Stop and switch**: it cancels, waits up to 8 s for the cat to stop (like the Stop button), then retries once. If the cat is still working after 8 s, it says so and does not retry. The model and effort chips are unchanged; the backend may reset the model setting and adds a note to the transcript.

### Stopping a working cat
While a cat is `working`, the composer shows a filled red **Stop** button (⏹, tooltip "Stop (Esc)") next to Send. It calls the cancel endpoint, the same as the chat header's Interrupt icon (kept). **Esc** in the composer also stops, unless a slash or mention menu is open (then Esc only closes the menu). Send stays enabled, so a message typed while the cat works still queues. A stop shows a quiet "Stopped" toast; the button then waits (disabled) until the cat's status changes, with a retry after 8 seconds if nothing changes, since the status follows from the backend and can take a moment. A failed stop shows the error and frees the button.

### Images in chat (you → cat)
The composer takes images three ways: **paste** (Cmd+V with an image on the clipboard adds it; plain text paste is unchanged), **drag and drop** onto the composer, and the **attach** button (file dialog, png/jpeg/gif/webp). Chosen images show as 64 px thumbnails in a tray above the input, each with an **×** to remove it. They stay in the cat's draft like the text (per cat, in memory). Send is enabled when there is text or at least one image; with images only the text may be empty. On send the images upload one by one (`POST /attachments`), then the message goes with their ids; the tray clears on success. Limits are checked on the client too: at most 5 images, 5 MB each, png/jpeg/gif/webp; a refused image gets a toast ("At most 5 images per message.", "Images are limited to 5 MB each.", "Only png, jpeg, gif and webp images can be attached."), and the rest of a batch is still added. A cat whose provider cannot take images (`supports_images: false`, or the backend answering `images_unsupported`) gets no attach button, and paste and drop are ignored; the send toast then reads "This cat's provider can't take images" and the tray stays so the user can remove the images. In the transcript the user's images are thumbnails (about 200 px) in their bubble; tap to enlarge. Older backends without `supports_images` count as supporting images.

### 0. Settings (⚙)
Accounts and Nodes tabs as described above; this is also where first-run "Add provider account" and "Pair another node" lead.

### 1. First run
Empty left pane except buttons: "Add provider account", "Add project", "Pair another node". Center shows 🐈 empty state with a 3-step checklist (account → project → first Purrvisor).

### 2. Add account
Wizard: pick a provider, label ("personal"), then the browser opens (or a device code is displayed). Status turns **ready**.

### 3. Add project
Sheet with tabs: **GitHub** (searchable repo list via `gh`), **From node** (list projects on a peer), **Empty**. Choosing creates the replica and an empty canvas.

### 4. Project view (center pane): Canvas · Files · Git · Settings
Tabs with icons above every project; the cog on a project row opens the Settings tab. The tab is remembered with the last view.
- **Files**: a header with the **branch / tag picker** (filter box; default branch first, then branches, then tags; the choice is kept per project and shown in the header, a commit id shows as `abc1234 (detached)`) and a **search box** with a Names | Contents toggle (250 ms debounce, stale answers dropped, empty query never sent). While a query is active the results replace the tree: names show folder + highlighted file name, contents show `path:line` and the matching line with the query highlighted; a content hit opens the file scrolled to and highlighting its line; "More results, refine your search" when cut. A file missing on the chosen ref says "Not on this ref.". Below the header: tree on the left (folders load when expanded), the selected file on the right (monospace and selectable, `.md` rendered as markdown, "Binary file, N bytes" for binaries, a notice when a file is cut at 512 KiB). Read-only, from the replica on the node that serves the app.
- **Git**: click a commit for a details panel on the right: subject and body, author and date, parents (a merge says changes are against the first parent; a root commit says "none"), the file list with status icon and +/− counts ("binary" for binaries), and the unified diff of the clicked file (or **Whole diff**) with +/− line colouring, cut-at-1-MiB notice and a copy button. **Browse files at this commit** switches to Files with that commit as the ref. Commit tree in metro-line style, newest at the top with the lines going up; branches and tags as labels (default branch emphasised, tags squared), author, date and short id per row, "Load more" raises the limit.
- Errors (no replica on this node, missing ref) show in place with Retry.

#### Canvas
Infinite dotted canvas: notes, Mermaid diagrams, file views, live agent terminals, edges. Pan by drag, zoom with ⌘+scroll (or pinch) anywhere on the canvas, including over a note (a note's text scrolls only with the plain wheel), "Fit" button. The toolbar is icon-only (Add note/diagram/file/terminal/image, Link, Delete, with tooltips). Dragging an agent from the left list onto the canvas places its terminal card. **Notes are created at once** (title "New note", no dialog, selected, with the title in edit mode and selected so typing replaces it) and have no pencil button; the other card types still ask for their fields in a dialog first. **Cards edit in place**: click a card's title or a note's text to edit it directly (Enter saves a title, click away saves a note, Esc cancels); terminal cards are live shells — click to focus and type, with full interactive programs. The mouse wheel over a terminal scrolls its scrollback (5000 lines) instead of panning the canvas; commands a cat types via `terminal_send` appear in the same shell as if typed.

Detailed prototype: [prototype/canvas.html](prototype/canvas.html) — draggable/resizable cards (note, diagram, file, agent terminal, image), connecting edges (select a card, shift-click another), snap-to-grid, minimap, fit, pan/zoom, add/delete.

### 5. Chat with an agent
Header: cat, name, account and node chips, then for a kitten its **project** and **↳ parent** (click to open the parent cat) and the branch (hover: worktree path). Transcript with tool calls collapsed to one-liners; permission requests render inline with Allow/Deny and also appear in the feed. Composer at the bottom. Right pane: changed files + unified diff + **Approve & commit / Comment / Discard**.

**Cat-to-cat messages** (Settings > UI, *Hide cat-to-cat messages in the chat*): when on, the chat tab leaves out the messages another cat sent to this one (their `from` is set and is not this cat), so the chat shows the user's messages and the cat's own. They remain on the Messages tab, which always shows everything. Off by default.

**Memory and paging (what is kept in the app).** A chat opens on the newest 200 messages. Scrolling up near the oldest loaded message loads the 200 before it (`before_seq`, the server's `X-Has-More-Before` says whether there is more); a small "Loading earlier messages" note shows at the top while it comes in, and the messages on screen stay where they were. The loaded window grows while you read up the transcript and is freed when the cat's screen closes (kept for 60 s after, so switching back is instant). Live messages and the streaming reply still arrive at the end. Tool results are shown in full when expanded. Image thumbnails are decoded at display size; the enlarge dialog decodes the full image and frees it on close; attachment bytes are released when no image shows them. The decoded-image cache is capped at 32 MB and 100 entries.

### 5b. Background tasks
When an agent starts a long command (`task_start`) its cat's **Tasks tab** lists it (● running → ✓/✗ exited; the tab shows a teal count of running tasks, and the header's status dot pulses teal). A terminal card for it appears on the project canvas. The agent keeps working or ends its turn; when the task exits (or matches a trigger) the chat shows a "Task `tests` exited 1 · 4m12s" system line and the agent resumes on its own. In the Tasks tab, click a task to open its output (with input while it runs) and **Kill** a running one.

### 6. Chat with a Purrvisor
Same chat, but `spawn_agent` calls render as orange cards that link to the spawned agent. Questions use option buttons and may include images (rendered app screenshots) inline.

### 7. Hairball flow
A kitten is unsure → asks its Purrvisor → the Purrvisor is unsure too → a Hairball appears (badge on the Hairballs entry) → open Hairballs → answer or press Approve → the card disappears and the Purrvisor resumes and relays the answer. Agents never ask permission to run commands. Meanwhile progress shows up under Purrs.

**Changes mean what is left to merge.** A cat's changes are only what is not yet in the project's default branch (squash merges count as merged). When there is nothing, the right pane shows "Nothing to review, all merged" instead of the file list and the Approve & commit / Merge buttons, and a review Hairball for that cat shows the same line instead of its option buttons and View diff (only Dismiss remains). **Merge** answering "nothing to merge" shows a quiet "Nothing to merge" note, not an error or a "Merged" toast; an older backend's plain `{merged: true}` still reads as merged.

**Cat screen tabs: Chat, Messages, Tasks, Settings** (design: `docs/messaging.md`). Below the header every cat (Purrvisor and kitten) has the same tab bar as a project page (`ShellTab`), remembered per cat while the app runs: **Chat** (the transcript and composer, as before); **Messages**, a read-only list of all cat-to-cat messages to and from this cat, oldest at the top, grouped by day (Today / Yesterday / date), opening at the newest. A row: counterpart avatar and name (click opens that cat), direction (↙ from / ↗ to), kind chip (prompt, answer, question, report, review, note), time, the text as markdown, and **Open in chat** when the message was delivered into the transcript (switches to the Chat tab). Filters: cat (those that appear) and kind, applied by the server; **Load older messages** at the top while more exist; new messages arrive live (`cat_message.created`, only those involving this cat). Empty state: "No messages between X and other cats yet." **Supervisor copies:** a Purrvisor also sees, in its Messages tab, copies of messages between two other cats where one is its kitten (sibling chatter, messages from other cats). They render quieter, as "A → B (copy)" with both cats clickable, an italic *copy* chip, the kind chip, time and text, no in/out arrow and no Open in chat (its transcript does not contain them). The cat filter offers both ends of copies; live copies arrive through `cat_message.created`. The user's own messages are not listed (they live in Chat); answering happens in Chat. In Chat, a message written by another cat (`from` set; any role, also a kitten's report arriving as a system notice) shows the sender's avatar (bow tie for Purrvisors) and name above an accent-bordered, tinted bubble, so it cannot be mistaken for the user's own message; messages without `from` look as before. **Tasks**: the cat's background tasks (`task_start`), newest first, each with its state (teal dot while running, ✓ or ✗ with the exit code once done). Clicking a row expands its output; a running task has **Kill** and an input line. The tab shows a teal badge with the number of running tasks, and it is the only place task lists live (the header no longer has task chips). Empty state: "No background tasks…". **Settings**: the cat settings form (below), in the tab; the cat's ⚙ (sidebar and header) opens this tab.


**Cat relations.** A kitten is labelled with its project and its parent (the cat that spawned it, normally a Purrvisor), not with branch/workdir. The label is `parent_name` from the API when present (also for an archived parent), else the parent looked up by `parent_id` in the loaded cats, else nothing. In the sidebar the kittens are grouped under their parent (siblings adjacent, kittens without a parent last) with a faint guide line on their left edge (avatars line up with the Purrvisor rows); hovering a row shows branch and worktree path. Kitten and Purrvisor settings start with a read-only box: Project, Parent (clickable, kittens only: a Purrvisor has no parent), Branch, Worktree.

**Unsent messages are kept per cat.** What you typed in a chat's composer stays when you switch to another chat or a project view and is back, cursor at the end, when you return; sending clears it. In memory only (gone on app restart).

**Project access is editable.** The cat settings (Purrvisors and kittens) list every project as a chip; the selection replaces the cat's access (`PATCH /agents/{id}` `project_ids`) and applies from the cat's next turn. Purrvisors may have any set, including none; a kitten's own project (its worktree) stays checked and disabled, because changing it means a new kitten. API errors show and change nothing. The sidebar follows the `agent.updated` event.

**Cat settings and retiring.** Every cat has a ⚙ in its sidebar row (on hover/selected) that opens the cat page on its **Settings** tab; the header has no separate cog. Purrvisors get the full form; kittens a smaller one (name, re-roll cat, context, toys; model/effort/context size stay in the chat header). The Settings tab sits under the cat's header without a second page title. The bottom of both has a bordered "Retire" box with a red **Retire <name>** button: after a confirmation (which says how many kittens a Purrvisor's retirement leaves running) the cat stops, its tasks are killed, and it leaves the lists; its worktree and history stay on disk. A chat always opens scrolled to the newest message.

**Reopening.** The app remembers the last view (project canvas, agent chat, Hairballs, Purrs, Boops, Settings, a project's or Purrvisor's settings) and opens it again on the next start, once the three welcome steps are done (account, project, Purrvisor). Until then the welcome steps show. If the remembered project or agent no longer exists, or the user already clicked something, the app doesn't jump. One-off forms (new Purrvisor, add project, spawn) are not remembered.

**Markdown in chat and feeds.** Assistant messages in the chat and the bodies of Purrs, Hairballs and reviews render markdown: headings, bold/italic/strikethrough, inline code, lists, quotes, rules, tables and links (http/https/mailto only; they open externally). Fenced code is monospace, scrolls horizontally and has a copy button. Text stays selectable, and half-written markdown while a message streams renders as plain text until it completes. Your own messages stay plain text.

**Toys chip.** The chat header has a `N/M toys` chip next to the model chips. It opens the agent's toy list with switches (grouped like Settings → Toybox). For a kitten a Purrvisor spawned, the list is its `enabled_toys` allow-list (everything else off, locked essentials always on) and saving keeps it an allow-list; other cats edit `disabled_toys`, or follow the Toybox defaults.

### 8. Spawn dialog
Pick kind (agent / Purrvisor), project(s), account, node (badges show docker mode & load), task prompt. Preview of the generated cat; re-roll button.

### 9. Nodes
Title-bar badges open a popover: status, capabilities (docker mode, accounts), running agents, "offload here" default toggle.

## Responsive / later platforms

- **Android**: single pane with bottom navigation (Feed · Projects · Agents · Search); chat and diff as pushed screens; canvas read-mostly with pinch zoom.
- Other desktop OSes reuse the three-pane layout.


## Toybox, terminals, litter box (addendum)

- **Accounts are shown the same everywhere** (Litter box, chat header chip, account cards, account pickers on the new-cat forms): the provider's brand mark (Claude, Copilot, … from Simple Icons, CC0, in `frontend/assets/providers/`) followed by the name the user gave the account. Renaming an account updates all of them.

- **Settings → Toybox**: one table, a row per toy (grouped: Built-in, Terminals, Git, Canvas, Talking, Supervising…) with the label in front and a checkbox column each for Purrvisor and Kitten (Purrvisor-only toys show — for kittens). The essentials (`whoami`, `set_status`, `report_done`, `ask_user`) are locked on. These are the defaults for new cats; a cat without its own list follows them. A Purrvisor that spawns a kitten chooses its toys itself (`enabled_toys`, an explicit allow-list), but only from toys the Kitten column leaves on.
- Each Toybox group is **collapsible** (collapsed by default); its header shows how many toys are on (`4/6 on`), per column in the table, so the state is visible while collapsed. The per-cat Toys section behaves the same.
- **New kitten/Purrvisor screen**: a collapsible *Toys* section starts from the Toybox defaults and can be customised per cat (Reset returns to the defaults).
- **Settings → Accounts → model defaults** list Purrvisors first, then Kittens, mirroring the sidebar.
- **Terminal card on the canvas** is a real shell (xterm): typed input is echoed, colours, prompts and full-screen programs work. A new card shows a blinking cursor until the shell attaches. The terminal is shared: an agent uses `terminal_send` / `terminal_read` on its own card (created on first use, shell in its worktree), so you see what it types and can type yourself. One-off commands go through the provider's built-in shell (toy `builtin_shell`); in chat those calls render as terminal blocks (`$ command` + output), so you can see what the agent ran.
- **Litter box** (formerly Usage): compact, one row per account in a shared grid (account column sized to its widest name, period labels 5h / week / month in one column, bars after them, no percentage text). Bars fill up as usage grows; the tick marks how far through the period you are; a bar turns accent when usage runs ahead of that tick, and is red at 90%+ otherwise. When a meter can't be read the account shows "meter unavailable" with the reason on hover (also in `node.log`).
- **Built-in toys**: the Toybox also lists each provider's own tools (Shell, Read files, Edit files, Search code, Fetch web pages, Web search, Sub-agents, Skills, Todo list, Built-in questions, Session database). A tool that exists in both Claude Code and Copilot CLI is one checkbox, labelled with the providers that have it. Turning one off passes the right tool names to each CLI (`--disallowedTools` for Claude, `--excluded-tools` for Copilot).
