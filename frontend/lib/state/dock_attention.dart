import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

/// Asks the OS for the user's attention (a bouncing Dock icon). The app talks to this interface only, so tests can fake it.
abstract class DockAttention {
  /// Whether the app is frontmost and focused.
  Future<bool> isActive();

  /// Bounces the Dock icon until the app is activated.
  Future<void> requestAttention();
}

/// macOS only, through the `meowstro/dock` channel (macos/Runner/MainFlutterWindow.swift). Elsewhere nothing happens.
class MacDockAttention implements DockAttention {
  static const _channel = MethodChannel('meowstro/dock');

  bool get _supported => defaultTargetPlatform == TargetPlatform.macOS;

  @override
  Future<bool> isActive() async {
    if (!_supported) return true;
    try {
      return await _channel.invokeMethod<bool>('isActive') ?? true;
    } catch (e) {
      debugPrint('dock: $e');
      return true;
    }
  }

  @override
  Future<void> requestAttention() async {
    if (!_supported) return;
    try {
      await _channel.invokeMethod<void>('requestAttention');
    } catch (e) {
      debugPrint('dock: $e');
    }
  }
}

final dockAttentionProvider = Provider<DockAttention>((ref) => MacDockAttention());

/// Bounces the Dock icon for a new hairball, but only while the app is in the background.
Future<void> bounceForHairball(DockAttention dock) async {
  if (await dock.isActive()) return;
  await dock.requestAttention();
}
