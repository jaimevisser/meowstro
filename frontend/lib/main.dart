import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'app.dart';

/// Decoded images the engine keeps around (thumbnails and anything shown recently).
/// The default is far larger; a chat full of screenshots would otherwise keep them all.
const imageCacheMaxBytes = 32 << 20;
const imageCacheMaxCount = 100;

void main() {
  final cache = PaintingBinding.instance.imageCache;
  cache.maximumSizeBytes = imageCacheMaxBytes;
  cache.maximumSize = imageCacheMaxCount;
  runApp(const ProviderScope(child: MeowstroApp()));
}
