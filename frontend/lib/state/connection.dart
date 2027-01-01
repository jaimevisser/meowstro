import 'dart:async';
import 'dart:convert';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/api/local_token.dart';
import 'package:meowstro/models/models.dart';

const defaultServerUrl = 'http://127.0.0.1:7777';

class ConnectionConfig {
  final String url, token;
  const ConnectionConfig(this.url, this.token);
}

/// Loads saved url/token (or the macOS local token), verifies with GET /info.
/// State is the verified client; an error state shows the connect screen.
class ConnectionNotifier extends AsyncNotifier<ApiClient> {
  ConnectionConfig? lastConfig;

  @override
  Future<ApiClient> build() async {
    final prefs = await SharedPreferences.getInstance();
    var url = prefs.getString('server_url') ?? defaultServerUrl;
    var token = prefs.getString('server_token') ?? '';
    await ensureLocalNode(url);
    if (token.isEmpty) token = await readLocalToken() ?? '';
    lastConfig = ConnectionConfig(url, token);
    final c = ApiClient(url, token);
    await c.info();
    return c;
  }

  Future<void> connect(String url, String token) async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString('server_url', url.trim());
    await prefs.setString('server_token', token.trim());
    ref.invalidateSelf();
    await future.catchError((_) => ApiClient(url, token));
  }
}

final connectionProvider = AsyncNotifierProvider<ConnectionNotifier, ApiClient>(ConnectionNotifier.new);

/// Only valid below the connect gate.
final apiProvider = Provider<ApiClient>((ref) => ref.watch(connectionProvider).requireValue);

/// Live event bus over WS /ws/events with reconnect and `after` resume.
class EventBus {
  final ApiClient api;
  final _ctl = StreamController<ApiEvent>.broadcast();
  final _status = StreamController<bool>.broadcast();
  bool connected = false;
  int _lastId = 0;
  bool _disposed = false;
  WebSocketChannel? _ch;

  EventBus(this.api) {
    _loop();
  }
  Stream<ApiEvent> get stream => _ctl.stream;
  Stream<bool> get statusStream => _status.stream;

  void _setConnected(bool v) {
    if (connected != v) {
      connected = v;
      _status.add(v);
    }
  }

  Future<void> _loop() async {
    var backoff = 1;
    while (!_disposed) {
      try {
        _ch = WebSocketChannel.connect(api.eventsUri(after: _lastId > 0 ? '$_lastId' : null));
        await _ch!.ready;
        _setConnected(true);
        backoff = 1;
        await for (final m in _ch!.stream) {
          try {
            final j = jsonDecode(m is String ? m : utf8.decode(m as List<int>));
            if (j is Map) {
              final e = ApiEvent.fromJson(Map<String, dynamic>.from(j));
              if (e.id > 0) _lastId = e.id;
              if (!_ctl.isClosed) _ctl.add(e);
            }
          } catch (_) {}
        }
      } catch (_) {}
      _setConnected(false);
      if (_disposed) break;
      await Future<void>.delayed(Duration(seconds: backoff));
      backoff = (backoff * 2).clamp(1, 15);
    }
  }

  void dispose() {
    _disposed = true;
    _ch?.sink.close();
    _ctl.close();
    _status.close();
  }
}

final eventBusProvider = Provider<EventBus>((ref) {
  final bus = EventBus(ref.watch(apiProvider));
  ref.onDispose(bus.dispose);
  return bus;
});

final wsConnectedProvider = StreamProvider<bool>((ref) async* {
  final bus = ref.watch(eventBusProvider);
  yield bus.connected;
  yield* bus.statusStream;
});
