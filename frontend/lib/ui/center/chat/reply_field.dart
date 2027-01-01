import 'package:desktop_drop/desktop_drop.dart';
import 'package:file_selector/file_selector.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/attachments.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/chat/composer_seams.dart';
import 'package:meowstro/ui/center/chat/image_tray.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// The answer field of a Hairball question. Takes images like the chat composer (paste, drop, attach button) when the
/// asking cat's provider can read them; the pending images live in [draftImagesProvider] under `feed:<id>`.
class ReplyField extends ConsumerStatefulWidget {
  final FeedItem f;
  const ReplyField(this.f, {super.key});
  @override
  ConsumerState<ReplyField> createState() => _ReplyFieldState();
}

class _ReplyFieldState extends ConsumerState<ReplyField> {
  final _c = TextEditingController();
  final _focus = FocusNode();
  bool _sending = false;

  String get _key => 'feed:${widget.f.id}';

  bool get _canImages {
    final agents = ref.read(agentsProvider).value ?? const <Agent>[];
    for (final a in agents) {
      if (a.id == widget.f.agentId) return a.supportsImages && !a.replica;
    }
    return false;
  }

  @override
  void initState() {
    super.initState();
    HardwareKeyboard.instance.addHandler(_onHardwareKey);
  }

  @override
  void dispose() {
    HardwareKeyboard.instance.removeHandler(_onHardwareKey);
    _c.dispose();
    _focus.dispose();
    super.dispose();
  }

  bool _onHardwareKey(KeyEvent e) {
    final hk = HardwareKeyboard.instance;
    if (e is KeyDownEvent && e.logicalKey == LogicalKeyboardKey.keyV && (hk.isMetaPressed || hk.isControlPressed) && _focus.hasFocus && _canImages) _pasteImage();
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

  Future<void> _addFiles(List<XFile> files) async {
    if (!_canImages) return;
    final l = <PendingImage>[];
    for (final f in files) {
      final b = await f.readAsBytes();
      l.add(PendingImage(b, sniffImageMime(b) ?? '', f.name));
    }
    if (mounted) _addImages(l);
  }

  void _addImages(List<PendingImage> l) {
    final problems = ref.read(draftImagesProvider.notifier).add(_key, l);
    if (problems.isNotEmpty && mounted) toast(context, problems.join(' '), error: true);
  }

  @override
  Widget build(BuildContext context) {
    final images = ref.watch(draftImagesProvider)[_key] ?? const <PendingImage>[];
    final canImages = _canImages;
    return DropTarget(
      enable: canImages,
      onDragDone: (d) => _addFiles(d.files),
      child: Padding(
        padding: const EdgeInsets.only(bottom: 8),
        child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          ImageTray(_key),
          Row(children: [
            if (canImages) composerBarButton(IconButton(key: const ValueKey('reply-attach-image'), icon: const Icon(Icons.attach_file, size: 16), color: C.dim, tooltip: 'Attach images', padding: EdgeInsets.zero, onPressed: _attach)),
            Expanded(
              child: TextField(
                controller: _c,
                focusNode: _focus,
                decoration: InputDecoration(hintText: 'Type an answer…', isDense: true, suffixIcon: IconButton(icon: const Icon(Icons.send, size: 16), onPressed: _sending ? null : () => _send(images))),
                onSubmitted: (_) => _send(images),
              ),
            ),
          ]),
        ]),
      ),
    );
  }

  Future<void> _send(List<PendingImage> images) async {
    final t = _c.text.trim();
    if ((t.isEmpty && images.isEmpty) || _sending) return;
    setState(() => _sending = true);
    final api = ref.read(apiProvider);
    final ok = await guarded(context, () async {
      try {
        final ids = <String>[for (final im in images) await api.uploadAttachment(im.bytes, im.mime)];
        await api.answerFeed(widget.f.id, t, attachments: ids);
      } on ApiException catch (e) {
        if (e.code == 'images_unsupported') throw ApiException("This cat's provider can't take images", status: e.status, code: e.code);
        rethrow;
      }
    });
    if (ok && images.isNotEmpty) ref.read(draftImagesProvider.notifier).drop(_key, images);
    if (mounted) setState(() => _sending = false);
  }
}
