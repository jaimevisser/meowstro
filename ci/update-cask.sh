#!/usr/bin/env bash
# Write Casks/meowstro.rb for a published release.  ci/update-cask.sh <version> <zip>
# Needs GH_TOKEN and GITHUB_REPOSITORY. The cask downloads through the GitHub API asset URL so it also works
# while the repository is private (set HOMEBREW_GITHUB_API_TOKEN); for a public repo the header is harmless.
set -euo pipefail
VERSION="$1"; ZIP="$2"
REPO="${GITHUB_REPOSITORY:-jaimevisser/meowstro}"
NAME="$(basename "$ZIP")"
SHA="$(shasum -a 256 "$ZIP" | awk '{print $1}')"
ID="$(gh api "repos/$REPO/releases/tags/$VERSION" --jq ".assets[] | select(.name==\"$NAME\") | .id")"
[ -n "$ID" ] || { echo "asset $NAME not found on release $VERSION" >&2; exit 1; }
mkdir -p "$(dirname "$0")/../Casks"
cat > "$(dirname "$0")/../Casks/meowstro.rb" <<RUBY
cask "meowstro" do
  version "$VERSION"
  sha256 "$SHA"

  # Release assets are fetched through the API so private repositories work with HOMEBREW_GITHUB_API_TOKEN.
  url "https://api.github.com/repos/$REPO/releases/assets/$ID",
      header: [
        "Accept: application/octet-stream",
        "Authorization: Bearer #{ENV.fetch("HOMEBREW_GITHUB_API_TOKEN", "")}",
      ],
      verified: "api.github.com/repos/$REPO/"
  name "Meowstro"
  desc "Agent orchestration: Purrvisors, agents and a canvas, with an embedded node"
  homepage "https://github.com/$REPO"

  depends_on macos: ">= :monterey"

  app "Meowstro.app"

  # The build is ad-hoc signed, not notarized; clear quarantine so Gatekeeper lets it open.
  postflight do
    system_command "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "#{appdir}/Meowstro.app"]
  end

  uninstall quit: ["nl.meowstro.node", "nl.meowstro.meowstro"]

  zap trash: [
    "~/Library/Application Support/Meowstro",
    "~/Library/LaunchAgents/nl.meowstro.node.plist",
  ]
end
RUBY
