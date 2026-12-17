
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/theme.dart';

class AttachmentImage extends ConsumerWidget {
  final String id;
  final double? width;
  final double? height;
  const AttachmentImage(this.id, {super.key, this.width, this.height});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (id.isEmpty) return const SizedBox.shrink();
    final r = ref.watch(attachmentProvider(id));
    final dpr = MediaQuery.maybeDevicePixelRatioOf(context) ?? 1.0;
    // one dimension only: giving both would stretch the decoded image before BoxFit.cover crops it
    final cw = width == null ? null : (width! * dpr).round();
    final ch = width == null && height != null ? (height! * dpr).round() : null;
    return r.when(
      loading: () => SizedBox(width: width ?? 120, height: height ?? 80, child: const Center(child: CircularProgressIndicator(strokeWidth: 2))),
      error: (e, _) => Container(width: width ?? 120, height: 60, alignment: Alignment.center, color: C.code, child: Text('image unavailable', style: const TextStyle(color: C.dim, fontSize: 11))),
      data: (bytes) => ClipRRect(
        borderRadius: BorderRadius.circular(8),
        child: GestureDetector(
          onTap: () => showDialog<void>(context: context, builder: (_) => Dialog(child: InteractiveViewer(child: Image.memory(bytes)))),
          // decode at display size, not the full screenshot: a 2000 px image shown at 200 px stays small in memory
          child: Image.memory(
            bytes,
            width: width,
            height: height,
            fit: BoxFit.cover,
            cacheWidth: cw,
            cacheHeight: ch,
            errorBuilder: (_, _, _) => const Text('bad image'),
          ),
        ),
      ),
    );
  }
}
