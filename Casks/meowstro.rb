cask "meowstro" do
  version "2026.12.25"
  sha256 "f97e2891c28210b950b02a970a33bd561bf60d31fdc64b1023cb5f0fb623783c"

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

  url "https://api.github.com/repos/jaimevisser/meowstro/releases/assets/866123574",
      header: [
        "Accept: application/octet-stream",
        "Authorization: Bearer #{token}",
      ]
  name "Meowstro"
  desc "Agent orchestration: Purrvisors, agents and a canvas, with an embedded node"
  homepage "https://github.com/jaimevisser/meowstro"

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
