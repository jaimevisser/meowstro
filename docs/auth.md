# Authentication

> **Implementation status:** the node accepts a local bearer token (file in the data dir) and/or OIDC JWTs (`--oidc-issuer/--oidc-client-id/--oidc-group`). The local listener is loopback TCP rather than a Unix socket. Node keys and signed node↔node calls are not implemented; peers are added with a URL and a bearer token (`POST /nodes`).

## Principles

- A node is either **local-trust** (only reachable by the local user) or **authenticated** (reachable over the network). A node may be both: a Mac node serves a Unix socket without login *and* optionally a network listener that requires auth.
- Humans authenticate with **OIDC** (e.g. Authentik). Nodes authenticate to each other with **node credentials**, not user tokens, so a user's token expiry or logout never kills a running mesh.

## Human → node (OIDC)

- Node config: `issuer`, `client_id`, optional `allowed_groups` / `allowed_subs`. The node is a resource server: it validates JWT access tokens via OIDC discovery + JWKS (signature, `iss`, `aud`, `exp`, group claim).
- The Flutter app is a public client using **authorization code + PKCE** through the system browser (loopback redirect on desktop, custom scheme on Android). Refresh tokens are kept in the OS keychain.
- The lab node refuses all unauthenticated requests except `/healthz`. The Docker image ships with OIDC required unless `MEOWSTRO_INSECURE_LOCAL=1`.
- Authentik setup: one OAuth2/OIDC provider "Meowstro", public client, redirect URIs for the app; a group `meowstro-users` gating access via an Authentik policy binding.

## Local-trust (Mac standalone)

- The tray node listens on a **Unix domain socket** in `~/Library/Application Support/Meowstro/node.sock` (mode 0600). Filesystem permissions are the auth: the app connects with no login.
- Optional network listener is off by default; enabling it requires OIDC config (so you can reach your Mac node from elsewhere, if you choose to).
- The same rule applies to Linux nodes run as a user service.

## Node ↔ node

1. On the Mac, the user adds the lab node by URL. The app runs the OIDC flow against the lab node (user proves identity).
2. The Mac *node* generates an Ed25519 keypair and registers its public key with the lab node using that authenticated session (`POST /mesh/register`). The lab node stores `{node_id, pubkey, user_sub}` and returns its own public key.
3. From then on node↔node calls are signed (HTTP message signature or short-lived JWT signed by the node key). Revoking = deleting the registration (UI: Nodes → Remove). No shared secret on the wire.
4. For OIDC-less homelab setups, the original one-time-code pairing remains as a fallback that ends in the same keypair registration.

Node keys are what encrypt shared secrets between nodes (see [providers.md](providers.md#credential-sync)).

## Agents → node

Agents/Purrvisors reach the node's MCP server with a per-agent random token scoped to that agent's project set, valid only while the agent runs.
