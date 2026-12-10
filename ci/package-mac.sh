#!/usr/bin/env bash
# Assemble the all-in-one macOS app: the Flutter app with the Go node embedded as a menu-bar helper.
#   ci/package-mac.sh <Meowstro.app> <node-binary-built-with -tags tray> <version> [signing identity]
# Result: the helper lives at Meowstro.app/Contents/Library/LoginItems/MeowstroNode.app and the app is signed
# (ad-hoc unless an identity is given).
set -euo pipefail
APP="$1"; NODE="$2"; VERSION="$3"; IDENTITY="${4:--}"
HELPER="$APP/Contents/Library/LoginItems/MeowstroNode.app"

rm -rf "$HELPER"
mkdir -p "$HELPER/Contents/MacOS" "$HELPER/Contents/Resources"
cp "$NODE" "$HELPER/Contents/MacOS/meowstro"
chmod +x "$HELPER/Contents/MacOS/meowstro"
cat > "$HELPER/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>nl.meowstro.node</string>
  <key>CFBundleName</key><string>MeowstroNode</string>
  <key>CFBundleDisplayName</key><string>Meowstro Node</string>
  <key>CFBundleExecutable</key><string>meowstro</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>${VERSION}</string>
  <key>CFBundleVersion</key><string>${VERSION}</string>
  <key>LSUIElement</key><true/>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
</dict></plist>
PLIST

# Sign inside-out: helper first, then the whole app. Hardened runtime is required for notarization.
OPTS=(--force --sign "$IDENTITY")
if [ "$IDENTITY" != "-" ]; then OPTS+=(--options runtime --timestamp); fi
codesign "${OPTS[@]}" "$HELPER"
codesign "${OPTS[@]}" --deep "$APP"
codesign --verify --deep --strict "$APP"
echo "packaged $APP (helper embedded, signed with '$IDENTITY')"
