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

  # Release assets are fetched through the API so private repositories work: the token comes from
  # HOMEBREW_GITHUB_API_TOKEN, else from the gh CLI. Harmless once the repository is public.
  token = ENV["HOMEBREW_GITHUB_API_TOKEN"].to_s
  if token.empty?
    gh = ["/opt/homebrew/bin/gh", "/usr/local/bin/gh"].find { |path| File.executable?(path) }
    token = begin
      gh ? IO.popen([gh, "auth", "token"], err: File::NULL, &:read).to_s.strip : ""
    rescue StandardError
      ""
    end
  end

  url "https://api.github.com/repos/$REPO/releases/assets/$ID",
      header: [
        "Accept: application/octet-stream",
        "Authorization: Bearer #{token}",
      ]
  name "Meowstro"
  desc "Agent orchestration: Purrvisors, agents and a canvas, with an embedded node"
  homepage "https://github.com/$REPO"

  depends_on macos: :monterey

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
