import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/attachments.dart';
import 'package:meowstro/ui/theme.dart';

/// Thumbnails of the images waiting in a draft (the chat composer and the Hairball reply field), each with a remove button.
/// [draftKey] is the key in [draftImagesProvider]: an agent id, or `feed:<id>` for a Hairball reply.
class ImageTray extends ConsumerWidget {
  final String draftKey;
  const ImageTray(this.draftKey, {super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final images = ref.watch(draftImagesProvider)[draftKey] ?? const <PendingImage>[];
    if (images.isEmpty) return const SizedBox.shrink();
    return Padding(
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
                onTap: () => ref.read(draftImagesProvider.notifier).remove(draftKey, images[i]),
                child: Container(
                  padding: const EdgeInsets.all(2),
                  decoration: BoxDecoration(color: C.panel2, shape: BoxShape.circle, border: Border.all(color: C.line)),
                  child: const Icon(Icons.close, size: 12, color: C.text),
                ),
              ),
            ),
          ]),
      ]),
    );
  }
}
