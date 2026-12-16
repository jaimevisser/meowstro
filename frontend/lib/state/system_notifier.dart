import 'package:flutter/foundation.dart';
import 'package:flutter_local_notifications/flutter_local_notifications.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

/// Shows system notifications. The app talks to this interface only, so tests can fake it.
abstract class SystemNotifier {
  /// Prepares the platform. [onTap] gets the payload of a notification the user clicked (including the one that
  /// launched the app).
  Future<void> init({required void Function(String payload) onTap});

  /// Asks the OS for permission to show notifications.
  Future<void> requestPermission();

  Future<void> show({
    required String title,
    required String body,
    required String payload,
  });
}

/// Notifications through flutter_local_notifications. Only macOS is wired up for now; elsewhere every call is a no-op.
class FlutterSystemNotifier implements SystemNotifier {
  final _plugin = FlutterLocalNotificationsPlugin();
  int _nextId = 1;

  bool get _supported => defaultTargetPlatform == TargetPlatform.macOS;

  @override
  Future<void> init({required void Function(String payload) onTap}) async {
    if (!_supported) return;
    try {
      await _plugin.initialize(
        settings: const InitializationSettings(
          macOS: DarwinInitializationSettings(
            requestAlertPermission: false,
            requestBadgePermission: false,
            requestSoundPermission: false,
          ),
        ),
        onDidReceiveNotificationResponse: (r) {
          final p = r.payload;
          if (p != null && p.isNotEmpty) onTap(p);
        },
      );
      final launch = await _plugin.getNotificationAppLaunchDetails();
      final p = launch?.notificationResponse?.payload;
      if (launch?.didNotificationLaunchApp == true && p != null && p.isNotEmpty) {
        onTap(p);
      }
    } catch (e) {
      debugPrint('notifications unavailable: $e');
    }
  }

  @override
  Future<void> requestPermission() async {
    if (!_supported) return;
    try {
      await _plugin
          .resolvePlatformSpecificImplementation<
            MacOSFlutterLocalNotificationsPlugin
          >()
          ?.requestPermissions(alert: true);
    } catch (e) {
      debugPrint('notification permission: $e');
    }
  }

  @override
  Future<void> show({
    required String title,
    required String body,
    required String payload,
  }) async {
    if (!_supported) return;
    try {
      await _plugin.show(
        id: _nextId++,
        title: title,
        body: body,
        notificationDetails: const NotificationDetails(
          macOS: DarwinNotificationDetails(),
        ),
        payload: payload,
      );
    } catch (e) {
      debugPrint('notification: $e');
    }
  }
}

final systemNotifierProvider = Provider<SystemNotifier>(
  (ref) => FlutterSystemNotifier(),
);
