import 'dart:async';

import 'package:desktop_drop/desktop_drop.dart';
import 'package:file_selector/file_selector.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/attachments.dart';
import 'package:meowstro/state/composer_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/replica_logic.dart';
import 'package:meowstro/state/work_logic.dart';
import 'package:meowstro/ui/center/chat/composer_menu_row.dart';
import 'package:meowstro/ui/center/chat/composer_seams.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

class Composer extends ConsumerStatefulWidget {
  final Agent agent;
  final void Function(String) onLocalNote;
  const Composer({super.key, required this.agent, required this.onLocalNote});
  @override
  ConsumerState<Composer> createState() => _ComposerState();
}

class _ComposerState extends ConsumerState<Composer> {
  final _ctl = TextEditingController();
  final _focus = FocusNode();
  int _idx = 0;
  bool _sending = false;
  bool _stopping = false; // a stop was sent; the button waits for the status to change
  Timer? _stopTimer;
  String _intent = 'do'; // intent chip of the next capture (Purrvisors)

  @override
  void initState() {
    super.initState();
    _loadDraft();
    HardwareKeyboard.instance.addHandler(_onHardwareKey);
  }

  @override
  void didUpdateWidget(Composer old) {
    super.didUpdateWidget(old);
    if (old.agent.id != widget.agent.id) _loadDraft(); // the same field now belongs to another cat
    if (old.agent.status == 'working' && widget.agent.status != 'working') {
      _stopping = false; // it stopped: the button is free again
      _stopTimer?.cancel();
    }
  }

  bool get _working => widget.agent.status == 'working';
  /// Runs on another node: nothing can be sent, stopped or attached here.
  bool get _readOnly => widget.agent.replica;
  bool get _canCapture => widget.agent.isPurrvisor && !_readOnly;

  /// Stops the cat's current turn (the same as the header's Interrupt). The status follows from the backend's event, which can take a moment.
  Future<void> _stop() async {
    if (_stopping || !_working || _readOnly) return;
    setState(() => _stopping = true);
    final ok = await guarded(context, () => ref.read(apiProvider).cancel(widget.agent.id), ok: 'Stopped');
    if (!mounted) return;
    if (!ok) {
      setState(() => _stopping = false);
      return;
    }
    // no status change in a while (event lost, or the turn had already ended): allow another try
    _stopTimer?.cancel();
    _stopTimer = Timer(const Duration(seconds: 8), () {
      if (mounted) setState(() => _stopping = false);
    });
  }

  /// Puts the cat's unsent text back, cursor at the end. Does not request focus.
  void _loadDraft() {
    final t = ref.read(draftsProvider)[widget.agent.id] ?? '';
    _ctl.value = TextEditingValue(text: t, selection: TextSelection.collapsed(offset: t.length));
    _idx = 0;
  }

  void _saveDraft() => ref.read(draftsProvider.notifier).set(widget.agent.id, _ctl.text);

  /// Cmd+V with an image on the clipboard adds it; the text field still pastes text as usual (the key is never consumed).
  bool _onHardwareKey(KeyEvent e) {
    final hk = HardwareKeyboard.instance;
    if (e is KeyDownEvent && e.logicalKey == LogicalKeyboardKey.keyV && (hk.isMetaPressed || hk.isControlPressed) && _focus.hasFocus && widget.agent.supportsImages) {
      _pasteImage();
    }
    return false;
  }

  Future<void> _pasteImage() async {
    final bytes = await ref.read(clipboardImageProvider)();
    if (bytes == null || !mounted) return;
    _addImages([PendingImage(bytes, sniffImageMime(bytes) ?? 'image/png', 'pasted.png')]);
  }

  Future<void> _attach() async {
    final files = await ref.read(pickImagesProvider)();
    if (files.isNotEmpty) await _addFiles(files);
  }

  /// Dropped or picked files; reads them and keeps the ones within the limits (the rest are reported).
  Future<void> _addFiles(List<XFile> files) async {
    if (!widget.agent.supportsImages) return;
    final l = <PendingImage>[];
    for (final f in files) {
      final b = await f.readAsBytes();
      l.add(PendingImage(b, sniffImageMime(b) ?? '', f.name));
    }
    if (mounted) _addImages(l);
  }

  void _addImages(List<PendingImage> l) {
    final problems = ref.read(draftImagesProvider.notifier).add(widget.agent.id, l);
    if (problems.isNotEmpty && mounted) toast(context, problems.join(' '), error: true);
  }

  @override
  void dispose() {
    _stopTimer?.cancel();
    HardwareKeyboard.instance.removeHandler(_onHardwareKey);
    _ctl.dispose();
    _focus.dispose();
    super.dispose();
  }

  List<Command> _cmds() {
    final all = ref.watch(commandsProvider(widget.agent.id)).value;
    return (all == null || all.isEmpty) ? fallbackCommands : all;
  }

  List<Command> get _slash => filterCommands(_cmds(), _ctl.text, kind: widget.agent.isPurrvisor ? 'purrvisor' : 'agent');
  List<Mention> get _mentions => mentionSuggestions(_ctl.text,
      agents: ref.read(agentsProvider).value ?? const [], projects: ref.read(projectsProvider).value ?? const [], nodes: ref.read(nodesProvider).value ?? const [], accounts: ref.read(accountsProvider).value ?? const []);

  void _setText(String t) {
    _ctl.value = TextEditingValue(text: t, selection: TextSelection.collapsed(offset: t.length));
    _saveDraft();
    setState(() => _idx = 0);
  }

  Future<void> _send() async {
    final text = _ctl.text.trim();
    final images = ref.read(draftImagesProvider)[widget.agent.id] ?? const <PendingImage>[];
    if ((text.isEmpty && images.isEmpty) || _sending || _readOnly) return;
    final a = widget.agent;
    // slash commands are for text only; with images the line is sent as a message
    final cmd = images.isEmpty && text.startsWith('/') ? text.split(RegExp(r'\s+')).first.substring(1) : '';
    // UI-handled commands
    if (cmd == 'help') {
      final lines = _cmds().map((c) => '/${c.bare}${c.args.isEmpty ? '' : ' ${c.args}'} — ${c.description}').join('\n');
      widget.onLocalNote(lines);
      _setText('');
      return;
    }
    if (cmd == 'diff') {
      ref.read(selectionProvider.notifier).go(AppView.agent, id: a.id, forceDiff: true);
      _setText('');
      return;
    }
    if (cmd == 'copy' || cmd == 'pin') {
      final msgs = ref.read(messagesProvider(a.id)).value?.messages ?? const <Message>[];
      final last = msgs.lastWhere((m) => m.role == 'assistant' && m.plainText.isNotEmpty, orElse: () => const Message(id: '', role: 'assistant'));
      if (last.id.isEmpty) {
        widget.onLocalNote('Nothing to $cmd yet.');
      } else if (cmd == 'copy') {
        await Clipboard.setData(ClipboardData(text: last.plainText));
        widget.onLocalNote('Copied last reply.');
      } else if (a.projectId.isNotEmpty) {
        final ok = await guarded(context, () => ref.read(canvasProvider(a.projectId).notifier).add('note', 80, 80, {'title': 'Pinned from ${a.name}', 'text': last.plainText}));
        if (ok) widget.onLocalNote('Pinned to the project canvas.');
      }
      _setText('');
      return;
    }
    setState(() => _sending = true);
    final api = ref.read(apiProvider);
    final ok = await guarded(context, () async {
      try {
        final ids = <String>[for (final im in images) await api.uploadAttachment(im.bytes, im.mime)];
        await ref.read(messagesProvider(a.id).notifier).send(text, attachments: ids);
      } on ApiException catch (e) {
        if (e.code == 'images_unsupported') throw ApiException("This cat's provider can't take images", status: e.status, code: e.code);
        rethrow;
      }
    });
    if (ok && images.isNotEmpty) ref.read(draftImagesProvider.notifier).drop(a.id, images);
    if (mounted) {
      setState(() => _sending = false);
      if (ok && widget.agent.id == a.id) _setText('');
      if (widget.agent.id == a.id) _focus.requestFocus();
    }
    // sent after switching to another chat (or leaving): the draft of the cat it went to is gone too
    if (ok && (!mounted || widget.agent.id != a.id)) ref.read(draftsProvider.notifier).set(a.id, '');
  }

  /// Captures the line as a work item of this Purrvisor without sending it to the chat: the Purrvisor is not interrupted.
  Future<void> _capture(CaptureMode mode) async {
    final text = _ctl.text.trim();
    if (text.isEmpty || _sending || !_canCapture) return;
    final a = widget.agent;
    final m = effectiveMode(mode, _intent);
    if (m == CaptureMode.now) return _send(); // an ordinary chat message (images and slash commands as usual)
    if ((ref.read(draftImagesProvider)[a.id] ?? const <PendingImage>[]).isNotEmpty) {
      // the queue holds text only: refuse and keep the whole draft
      toast(context, 'Images can only be sent in the chat. Remove them to queue this, or use Send now.', error: true);
      return;
    }
    setState(() => _sending = true);
    final ok = await guarded(context, () => ref.read(apiProvider).enqueueWork(a.id, text, intent: _intent, mode: m.wire), ok: m == CaptureMode.later ? 'Saved for later' : m == CaptureMode.now ? 'Sent now' : m == CaptureMode.next ? 'Queued as next' : 'Queued');
    if (!mounted) return;
    setState(() => _sending = false);
    if (ok && widget.agent.id == a.id) {
      _setText('');
      setState(() => _intent = 'do');
    }
    _focus.requestFocus();
  }

  KeyEventResult _onKey(FocusNode n, KeyEvent e) {
    if (e is! KeyDownEvent) return KeyEventResult.ignored;
    final slash = _slash, ments = _mentions;
    final n0 = slash.isNotEmpty ? slash.length : ments.length;
    final k = e.logicalKey;
    if (n0 > 0) {
      if (k == LogicalKeyboardKey.arrowDown) {
        setState(() => _idx = (_idx + 1) % n0);
        return KeyEventResult.handled;
      }
      if (k == LogicalKeyboardKey.arrowUp) {
        setState(() => _idx = (_idx - 1 + n0) % n0);
        return KeyEventResult.handled;
      }
      if (k == LogicalKeyboardKey.tab || (k == LogicalKeyboardKey.enter && !HardwareKeyboard.instance.isShiftPressed && _needsComplete(slash))) {
        _complete(slash, ments);
        return KeyEventResult.handled;
      }
      if (k == LogicalKeyboardKey.escape) {
        _setText('${_ctl.text} ');
        return KeyEventResult.handled;
      }
    }
    // Esc stops a working cat (with a slash/mention menu open, Esc only closes it, as above)
    if (k == LogicalKeyboardKey.escape && _working) {
      _stop();
      return KeyEventResult.handled;
    }
    if (k == LogicalKeyboardKey.enter && _canCapture && (HardwareKeyboard.instance.isMetaPressed || HardwareKeyboard.instance.isControlPressed)) {
      _capture(CaptureMode.queue); // Cmd+Enter queues
      return KeyEventResult.handled;
    }
    if (k == LogicalKeyboardKey.enter && !HardwareKeyboard.instance.isShiftPressed) {
      _send();
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  bool _needsComplete(List<Command> slash) => slash.isNotEmpty && _ctl.text != '/${slash[_idx.clamp(0, slash.length - 1)].bare}';

  void _complete(List<Command> slash, List<Mention> ments) {
    if (slash.isNotEmpty) {
      _setText('/${slash[_idx.clamp(0, slash.length - 1)].bare} ');
    } else if (ments.isNotEmpty) {
      _setText(applyMention(_ctl.text, ments[_idx.clamp(0, ments.length - 1)]));
    }
  }

  @override
  Widget build(BuildContext context) {
    final slash = _slash, ments = slash.isEmpty ? _mentions : const <Mention>[];
    final shell = _ctl.text.startsWith('!');
    final images = ref.watch(draftImagesProvider)[widget.agent.id] ?? const <PendingImage>[];
    final canImages = widget.agent.supportsImages && !_readOnly;
    final canSend = (_ctl.text.trim().isNotEmpty || images.isNotEmpty) && !_readOnly;
    return DropTarget(
      enable: canImages,
      onDragDone: (d) => _addFiles(d.files),
      child: Container(
      padding: const EdgeInsets.fromLTRB(12, 6, 12, 12),
      child: Column(mainAxisSize: MainAxisSize.min, children: [
        if (slash.isNotEmpty || ments.isNotEmpty)
          Container(
            key: const ValueKey('composer-popup'),
            constraints: const BoxConstraints(maxHeight: 220),
            margin: const EdgeInsets.only(bottom: 6),
            decoration: BoxDecoration(color: C.panel2, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
            child: ListView(shrinkWrap: true, children: [
              for (var i = 0; i < slash.length; i++)
                ComposerMenuRow(
                  selected: i == _idx.clamp(0, slash.length - 1),
                  title: '/${slash[i].bare}${slash[i].args.isEmpty ? '' : ' ${slash[i].args}'}',
                  sub: slash[i].description,
                  tag: slash[i].handler,
                  onTap: () {
                    _idx = i;
                    _complete(slash, ments);
                    _focus.requestFocus();
                  },
                ),
              for (var i = 0; i < ments.length; i++)
                ComposerMenuRow(
                  selected: i == _idx.clamp(0, ments.length - 1),
                  title: ments[i].label,
                  sub: ments[i].kind,
                  onTap: () {
                    _idx = i;
                    _complete(slash, ments);
                    _focus.requestFocus();
                  },
                ),
            ]),
          ),
        if (images.isNotEmpty)
          Padding(
            key: const ValueKey('image-tray'),
            padding: const EdgeInsets.only(bottom: 6),
            child: Wrap(spacing: 10, runSpacing: 6, children: [
              for (var i = 0; i < images.length; i++)
                Stack(clipBehavior: Clip.none, children: [
                  ClipRRect(borderRadius: BorderRadius.circular(8), child: Image.memory(images[i].bytes, key: ValueKey('image-thumb-$i'), width: 64, height: 64, fit: BoxFit.cover, errorBuilder: (_, _, _) => const SizedBox(width: 64, height: 64, child: Icon(Icons.broken_image_outlined, color: C.dim)))),
                  Positioned(
                    top: -6,
                    right: -6,
                    child: InkWell(
                      key: ValueKey('remove-image-$i'),
                      customBorder: const CircleBorder(),
                      onTap: () => ref.read(draftImagesProvider.notifier).remove(widget.agent.id, images[i]),
                      child: Container(
                        padding: const EdgeInsets.all(2),
                        decoration: BoxDecoration(color: C.panel2, shape: BoxShape.circle, border: Border.all(color: C.line)),
                        child: const Icon(Icons.close, size: 12, color: C.text),
                      ),
                    ),
                  ),
                ]),
            ]),
          ),
        Container(
          key: const ValueKey('composer-input'), // keyed so the popup appearing above never rebuilds (and unfocuses) the field
          decoration: BoxDecoration(color: C.panel2, border: Border.all(color: shell ? C.ok : C.line), borderRadius: BorderRadius.circular(12)),
          padding: const EdgeInsets.fromLTRB(12, 2, 4, 2),
          child: Row(crossAxisAlignment: CrossAxisAlignment.center, children: [
            if (canImages)
              composerBarButton(IconButton(key: const ValueKey('attach-image'), icon: const Icon(Icons.attach_file, size: 18), color: C.dim, tooltip: 'Attach images', padding: EdgeInsets.zero, onPressed: _attach)),
            Expanded(
              child: Focus(
                onKeyEvent: _onKey,
                child: TextField(
                  controller: _ctl,
                  focusNode: _focus,
                  enabled: !_readOnly,
                  minLines: 1,
                  maxLines: 8,
                  onChanged: (_) {
                    _saveDraft();
                    setState(() => _idx = 0);
                  },
                  style: shell ? mono.copyWith(fontSize: 13) : null,
                  decoration: InputDecoration(
                    border: InputBorder.none,
                    enabledBorder: InputBorder.none,
                    focusedBorder: InputBorder.none,
                    filled: false,
                    hintText: _readOnly ? replicaNote(widget.agent) : shell ? 'Run in worktree as a background task' : 'Message ${widget.agent.name}…  (/ commands, @ mention, ! shell)',
                    hintStyle: const TextStyle(color: C.dim),
                  ),
                ),
              ),
            ),
            if (_working && !_readOnly)
              composerBarButton(IconButton.filled(
                key: const ValueKey('stop-cat'),
                tooltip: 'Stop (Esc)',
                icon: const Icon(Icons.stop, size: 18),
                style: IconButton.styleFrom(backgroundColor: C.bad, foregroundColor: Colors.black, disabledBackgroundColor: C.panel2, disabledForegroundColor: C.dim),
                padding: EdgeInsets.zero,
                onPressed: _stopping ? null : _stop,
              )),
            if (_canCapture && _intent != 'do')
              Padding(padding: const EdgeInsets.only(right: 4), child: InputChip(key: const ValueKey('capture-intent'), label: Text(intentLabel(_intent)), visualDensity: VisualDensity.compact, onDeleted: () => setState(() => _intent = 'do'))),
            if (_canCapture)
              PopupMenuButton<String>(
                key: const ValueKey('capture-menu'),
                tooltip: 'Capture without interrupting (Cmd+Enter queues)',
                icon: const Icon(Icons.playlist_add, size: 18, color: C.dim),
                enabled: canSend || _intent != 'do',
                onSelected: (v) {
                  if (v.startsWith('intent:')) {
                    setState(() => _intent = v.substring(7));
                  } else {
                    _capture(CaptureMode.values.firstWhere((m) => m.wire == v));
                  }
                },
                itemBuilder: (_) => [
                  for (final m in CaptureMode.values) PopupMenuItem(value: m.wire, enabled: _ctl.text.trim().isNotEmpty, child: Text(m.label)),
                  const PopupMenuDivider(),
                  for (final i in workIntents) CheckedPopupMenuItem(value: 'intent:$i', checked: _intent == i, child: Text(intentLabel(i))),
                ],
              ),
            composerBarButton(IconButton(
              icon: _sending ? const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)) : const Icon(Icons.arrow_upward, size: 18),
              color: C.accent,
              padding: EdgeInsets.zero,
              onPressed: canSend && !_sending ? _send : null,
              tooltip: 'Send',
            )),
          ]),
        ),
      ]),
      ),
    );
  }
}
