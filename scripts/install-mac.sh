#!/usr/bin/env bash
# Build the all-in-one macOS app (Flutter UI + Go node with menu-bar tray) from this checkout and install it
# into /Applications, the same way the release workflow packages it.
#   scripts/install-mac.sh [--no-open] [--version X]
# Needs: go, flutter, full Xcode (flutter's macOS build), CocoaPods. `brew install go cocoapods flutter`;
# Xcode comes from the App Store (`brew install mas && mas install 497799835`).
set -euo pipefail

OPEN=1; VERSION=""
while [ $# -gt 0 ]; do
  case "$1" in
    --no-open) OPEN=0 ;;
    --version) VERSION="${2:?--version needs a value}"; shift ;;
    -h|--help) sed -n '2,6p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DEST="/Applications/Meowstro.app"
APP="$ROOT/frontend/build/macos/Build/Products/Release/Meowstro.app"
[ -n "$VERSION" ] || VERSION="0.0.0-local.$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo dev)"

die() { echo "error: $*" >&2; exit 1; }
for tool in go flutter pod; do
  command -v "$tool" >/dev/null || die "'$tool' not found (brew install $([ "$tool" = pod ] && echo cocoapods || echo "$tool"))"
done
xcodebuild -version >/dev/null 2>&1 \
  || die "full Xcode is required for the Flutter macOS build (found only the command line tools). Install Xcode, then: sudo xcode-select --switch /Applications/Xcode.app/Contents/Developer && sudo xcodebuild -runFirstLaunch"

case "$(uname -m)" in arm64) GOARCH=arm64 ;; *) GOARCH=amd64 ;; esac

echo "==> Building node ($GOARCH, menu-bar tray)"
( cd "$ROOT/backend" && CGO_ENABLED=1 GOARCH=$GOARCH \
    CGO_CFLAGS="-mmacosx-version-min=12.0" CGO_LDFLAGS="-mmacosx-version-min=12.0" \
    go build -tags tray -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$ROOT/frontend/build/meowstro-node" ./cmd/meowstro ) \
  || die "node build failed"

echo "==> Building Flutter app"
( cd "$ROOT/frontend" && flutter config --enable-macos-desktop >/dev/null && flutter pub get \
    && flutter build macos --release --build-name "0.0.0" --build-number 1 )

echo "==> Embedding node and signing (ad-hoc)"
"$ROOT/ci/package-mac.sh" "$APP" "$ROOT/frontend/build/meowstro-node" "$VERSION"

echo "==> Installing to $DEST"
osascript -e 'tell application "Meowstro" to quit' >/dev/null 2>&1 || true
pkill -f '/Meowstro.app/Contents/Library/LoginItems/MeowstroNode.app' 2>/dev/null || true
sleep 1
rm -rf "$DEST"
ditto "$APP" "$DEST"
# Ad-hoc signed and not notarized: clear the quarantine flag so Gatekeeper doesn't complain.
xattr -dr com.apple.quarantine "$DEST" 2>/dev/null || true

echo "installed $DEST ($VERSION)"
# -g: open in the background so a reinstall never pulls you to the app (or to its Space)
[ "$OPEN" = 1 ] && open -g "$DEST"
exit 0
