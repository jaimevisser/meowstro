# Authentication

> **Implementation status:** the node accepts three credentials as `Authorization: Bearer`: the **local token** (`<state>/local-token`, for the local app), the **pairing key** (`<state>/pairing-key`, for other nodes) and, optionally, OIDC JWTs (`--oidc-issuer/--oidc-client-id/--oidc-group`). Pairing is by URL + pairing key (`POST /nodes {url, key}`). The local listener is loopback TCP rather than a Unix socket. Exchanging node public keys and signed node↔node calls (the "Upgrade" below) are not implemented yet; until then a paired node calls its peer with the pairing key as a bearer.

## Principles

- A node is either **local-trust** (only reachable by the local user) or **authenticated** (reachable over the network). A node may be both: a Mac node serves a Unix socket without login *and* optionally a network listener that requires auth.
- Nodes authenticate to each other with a **pairing key**, not with a human login, so headless nodes (a homelab box, a Docker container) need no browser, no identity provider and no UI to join the mesh, and a user's token expiry or logout never kills a running mesh.
- Humans authenticate to a node with the **local token** (the local app) or, optionally, **OIDC** (e.g. Authentik) for network access.

## Human → node (OIDC, optional)

- Node config: `issuer`, `client_id`, optional `allowed_groups` / `allowed_subs`. The node is a resource server: it validates JWT access tokens via OIDC discovery + JWKS (signature, `iss`, `aud`, `exp`, group claim).
- The Flutter app is a public client using **authorization code + PKCE** through the system browser (loopback redirect on desktop, custom scheme on Android). Refresh tokens are kept in the OS keychain.
- The lab node refuses all unauthenticated requests except `/healthz`. The Docker image ships with OIDC required unless `MEOWSTRO_INSECURE_LOCAL=1`.
- Authentik setup: one OAuth2/OIDC provider "Meowstro", public client, redirect URIs for the app; a group `meowstro-users` gating access via an Authentik policy binding.

## Local-trust (Mac standalone)

- The tray node listens on a **Unix domain socket** in `~/Library/Application Support/Meowstro/node.sock` (mode 0600). Filesystem permissions are the auth: the app connects with no login.
- Optional network listener is off by default; enabling it requires OIDC config (so you can reach your Mac node from elsewhere, if you choose to).
- The same rule applies to Linux nodes run as a user service.

## Node ↔ node (pairing key)

Three different secrets live in a node's state/data dir; they are never interchangeable:

| File | Purpose | Leaves the node? |
|---|---|---|
| `local-token` | the local app (and `meowstro token`) | to the local app only |
| `pairing-key` | other nodes pair with this node (and `meowstro pair`) | yes, deliberately: you give it to the node you pair from |
| `node.key` | AES key that encrypts secrets in the database | never |

1. **Open port, key required.** A headless node listens on the network and every route except `/healthz` needs a credential. The pairing key is created on first start (mode 0600), shown by `meowstro pair` and by the app in Settings → Cat Trees on a node that has a UI. A node with no UI (Docker) gets it with `docker compose exec meowstro meowstro pair`; the first start logs that hint. Anything else that can reach the node with its local token can read it from `GET /pairing`. Disable it with `--no-pairing-key` (`MEOWSTRO_NO_PAIRING_KEY=1`) for OIDC-only deployments.
2. **Pairing.** On the other node (Settings → Cat Trees → Add) enter the URL and the pairing key (`POST /nodes {url, key}`). The node verifies the key against `GET /info` of the peer, stores the peer with the key, and from then on calls it with the key. A wrong key is refused with a message saying so.
3. **Rotation / revocation.** `POST /pairing/rotate` (Settings → Rotate) replaces the key; nodes paired with the old key get `401` until given the new one. A node paired with the pairing key can use the API but can neither read nor rotate the key, so a peer cannot extend its own access. Removing a peer on your side (Nodes → Remove) just forgets it.
4. **Protection of the key.** Comparison is constant-time; a client address that presents 10 wrong credentials in a minute gets `429` until the minute is over; `serve` refuses a non-loopback `--listen` when no credential at all is configured. The key travels as a bearer token, so put TLS in front of a node that is reachable beyond a trusted network (reverse proxy, Tailscale, SSH tunnel).

### Node keys (stage 4b, built)

Each node has an Ed25519 + X25519 identity (`<data>/node-identity`, mode 0600). Pairing swaps the public keys (trust on first use; the pairing key is the introduction; the UI shows the fingerprint). Node↔node calls are then signed (`Authorization: Meowstro-Sig ...`, see [api.md](api.md)). **Signature v2** (mesh slice R1) binds each call to its sender, its **target** node and a random **nonce**: the target refuses a call addressed to another node (`401 wrong_target`) and a nonce it has already seen from that peer within 11 minutes (`401 replayed`; twice the 5-minute skew window plus a minute, so a nonce outlives every arrival at which its timestamp is still accepted; in memory, bounded per peer, failing closed with `429` when full), so a captured call can neither be redirected to another node nor replayed. Nodes advertise `capabilities.mesh` ≥ 2 (3 since mesh slice F2: they also take forwarded writes); towards a peer without it a node still signs and accepts v1 (no target, no nonce), unless the node setting `mesh.accept_v1` (default on, `PUT /settings/mesh`) is off. A peer that advertises 2 may only send v1 to `GET /info`. Until LAN TLS (mesh slice R2), a node whose stored capabilities for a peer say v1 (set from the unauthenticated `/info` answer at pairing) accepts v1 from it, and v1 has no replay protection; `mesh.accept_v1` off closes that. After a restart the nonce set is empty, so a call captured in the 5 minutes before could be replayed once; every write that reaches `/mesh/*` is idempotent. Turn `mesh.accept_v1` off on every node once all run R1; the pairing key is only needed for the first exchange and is refused on `/mesh/*` afterwards (except `/mesh/register`), so rotating it does not break existing pairs. Removing a peer deletes its pin and the secret envelopes for it; its signed calls then get `401`. Removal is final: the node id is recorded (`node_unpaired`), no background path pins its key or re-creates its row (a poll that listed it before the removal only updates rows that still exist; a pin checks the record in the same statement), and the removed node registering itself again with the pairing key it still holds gets `403`. Pairing it again by hand on this node (`POST /nodes`) is the one way back; pairing from the removed node's side is refused. A node row may come back as a sync stub (no URL, no token, no key) when owned rows point at the node; it is not usable for calls or placement. A changed key is refused (`key_changed`); rotation = remove and re-pair. A removed node keeps secrets it already opened: rotate them and remove the node on every node. Existing pairs from before 4b register themselves at the next poll when both sides run 4b. OIDC remains optional and only concerns humans.

**Forwarded writes (mesh slice F2).** A write to a cat another node runs is forwarded by the node the user talks to (the entry node) to the owner over `POST /mesh/forward` ([api.md](api.md#forwarded-writes), [design](design/mesh-one-workspace.md#re-authorisation-at-the-owner)). This is the one route where a peer speaks for a user, so it fails closed. It takes **signature v2 only** (no pairing key, no local token, no v1). The owner trusts the entry node's statement of who the caller is because the entry node is a pinned peer (the trust model: a paired node is trusted), but nothing else in the envelope: `caller.entry_node` must be the signer; the caller kind maps to the owner's own auth context, the local token and OIDC users becoming a *forwarded user* (the local token's rights, except where a route wants the local token itself) and a **pairing-key caller staying a pairing caller**, so it can never reach a user-only route by forwarding; every other kind (a peer, a cat's token, the node itself) is refused. Only writes of `agent`-class routes run, so `local` routes (pairing key, credentials, pairings, primary node, mesh settings), node settings, shutdown and peer routes are never reached through a forward; the path must be a clean `/api/v1/…` path, only three headers pass, the body is bounded. The owner then resolves ownership itself (`409 not_owner` when the cat is not its own) and runs its normal handler with its normal checks. Each `(entry node, id)` runs once and is kept 30 days with the caller kind and route (`forward_request`), and logged: a compromised peer's forwarded writes are on record at the owner. A removed node's forwards get `401` at the signature check.

Node keys are what encrypt shared secrets between nodes (see [providers.md](providers.md#credential-sync)).

## Agents → node

Agents/Purrvisors reach the node's MCP server with a per-agent random token scoped to that agent's project set, valid only while the agent runs.
