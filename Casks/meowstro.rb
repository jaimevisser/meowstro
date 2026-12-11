cask "meowstro" do
  version "2026.12.1"
  sha256 "6042edf3daf40fc51b20265ae70131d809aa68545cbc7d5a4f9325c99bec2284"

  # Release assets are fetched through the API so private repositories work with HOMEBREW_GITHUB_API_TOKEN.
  url "https://api.github.com/repos/jaimevisser/meowstro/releases/assets/864279741",
      header: [
        "Accept: application/octet-stream",
        "Authorization: Bearer #{ENV.fetch("HOMEBREW_GITHUB_API_TOKEN", "")}",
      ],
      verified: "api.github.com/repos/jaimevisser/meowstro/"
  name "Meowstro"
  desc "Agent orchestration: Purrvisors, agents and a canvas, with an embedded node"
  homepage "https://github.com/jaimevisser/meowstro"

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
