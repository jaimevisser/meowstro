# Meowstro frontend (Flutter)

macOS first; code is platform-neutral (web is used as a compile check, Android later).

```sh
flutter pub get
flutter run -d macos          # needs Xcode
flutter build web             # compile check without Xcode
flutter analyze && flutter test
```

On macOS the app reads the token from `~/Library/Application Support/Meowstro/local-token` and defaults to `http://127.0.0.1:7777`; otherwise the connect screen asks for URL and token (saved in shared_preferences). The macOS App Sandbox is disabled (entitlements) so the token file is readable; network client is enabled.

Layout: `lib/api` typed client (dio + WS), `lib/models` hand-written models, `lib/state` Riverpod providers (connection/event bus, data, selection, messages, canvas, composer logic), `lib/ui` (left, center, right, settings, common incl. the seeded cat painter).
