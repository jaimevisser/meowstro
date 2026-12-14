import 'package:flutter/painting.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meowstro/main.dart';

void main() {
  // A plain test() does not initialise any binding, like the real app before main() runs: reading
  // PaintingBinding.instance first threw and left the app with a black window.
  test('configureImageCache works on a cold start (no binding yet)', () {
    configureImageCache();
    final cache = PaintingBinding.instance.imageCache;
    expect(cache.maximumSizeBytes, imageCacheMaxBytes);
    expect(cache.maximumSize, imageCacheMaxCount);
  });
}
