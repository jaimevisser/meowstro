import 'dart:typed_data';

import 'package:flutter_riverpod/flutter_riverpod.dart';

/// Limits for images in a message (docs/features.md > Images in chat). The backend enforces the same.
const maxImagesPerMessage = 5;
const maxImageBytes = 5 * 1024 * 1024;

/// An image chosen in the composer and not sent yet; uploaded when the message is sent.
class PendingImage {
  final Uint8List bytes;
  final String mime, name;
  const PendingImage(this.bytes, this.mime, this.name);
}

/// The image type from the first bytes: png, jpeg, gif or webp; null for anything else.
String? sniffImageMime(Uint8List b) {
  bool at(int off, List<int> sig) => b.length >= off + sig.length && [for (var i = 0; i < sig.length; i++) b[off + i] == sig[i]].every((x) => x);
  if (at(0, [0x89, 0x50, 0x4E, 0x47])) return 'image/png';
  if (at(0, [0xFF, 0xD8, 0xFF])) return 'image/jpeg';
  if (at(0, [0x47, 0x49, 0x46, 0x38])) return 'image/gif';
  if (at(0, [0x52, 0x49, 0x46, 0x46]) && at(8, [0x57, 0x45, 0x42, 0x50])) return 'image/webp';
  return null;
}

/// Why [bytes] cannot join a message that already holds [have] images; null when it can.
String? imageProblem(Uint8List bytes, int have) {
  if (have >= maxImagesPerMessage) return 'At most $maxImagesPerMessage images per message.';
  if (bytes.length > maxImageBytes) return 'Images are limited to 5 MB each.';
  if (sniffImageMime(bytes) == null) return 'Only png, jpeg, gif and webp images can be attached.';
  return null;
}

/// Images waiting in each cat's composer, keyed by agent id. In memory, like the text draft.
class DraftImagesNotifier extends Notifier<Map<String, List<PendingImage>>> {
  @override
  Map<String, List<PendingImage>> build() => const {};

  /// Adds what fits; returns the distinct reasons for the rest (empty when all were added).
  List<String> add(String agentId, List<PendingImage> images) {
    final cur = [...(state[agentId] ?? const <PendingImage>[])];
    final problems = <String>{};
    for (final im in images) {
      final p = imageProblem(im.bytes, cur.length);
      if (p != null) {
        problems.add(p);
      } else {
        cur.add(im);
      }
    }
    state = {...state, agentId: cur};
    return problems.toList();
  }

  void remove(String agentId, PendingImage im) => _set(agentId, [for (final x in state[agentId] ?? const <PendingImage>[]) if (!identical(x, im)) x]);

  /// Removes the images that were sent (others added meanwhile stay).
  void drop(String agentId, List<PendingImage> sent) => _set(agentId, [for (final x in state[agentId] ?? const <PendingImage>[]) if (!sent.any((s) => identical(s, x))) x]);

  void _set(String agentId, List<PendingImage> l) {
    final m = {...state};
    if (l.isEmpty) {
      m.remove(agentId);
    } else {
      m[agentId] = l;
    }
    state = m;
  }
}

final draftImagesProvider = NotifierProvider<DraftImagesNotifier, Map<String, List<PendingImage>>>(DraftImagesNotifier.new);
