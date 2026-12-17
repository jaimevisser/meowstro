import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/app.dart';

/// Decoded images the engine keeps around (thumbnails and anything shown recently).
/// The default is far larger; a chat full of screenshots would otherwise keep them all.
const imageCacheMaxBytes = 32 << 20;
const imageCacheMaxCount = 100;

/// Caps the decoded-image cache. Initialises the binding first: PaintingBinding.instance throws before that,
/// which makes main() fail before runApp (a black window, and the node never starts).
void configureImageCache() {
  WidgetsFlutterBinding.ensureInitialized();
  final cache = PaintingBinding.instance.imageCache;
  cache.maximumSizeBytes = imageCacheMaxBytes;
  cache.maximumSize = imageCacheMaxCount;
}

void main() {
  configureImageCache();
  runApp(const ProviderScope(child: MeowstroApp()));
}
