# Design: one workspace across the mesh (forwarding and routing)

Status: **accepted design**, 2027-01-01; slices R0 (transport seam), R1 (signature v2) and F1 (ownership classes) built, the rest not built. The user decided its six open questions on 2027-01-01 (see [Decisions (user)](#decisions-user-2027-01-01)). Covers two backlog items together: `01MB8P419HBEMQSYQ8SMSYVDZC` "one workspace across the mesh" and `01MB8PE4GHBBPHAK314R9FXB6C` "mesh reachability and routing". It also answers the exposure part of `01MB8P4A4GC265ZNCS6A40STVM` "remote access from offsite" and changes one point of it (see [Exposure](#7-exposure-and-listeners)). It extends [sync.md](../sync.md) (4b node keys, signed calls, sealed envelopes) and replaces slice 6 ("write forwarding") of [sync-node-local-state.md](sync-node-local-state.md#build-plan). It is also what the cat-move slices M4/M5 in [work-nodes.md](../work-nodes.md#move-a-cat-between-nodes) rely on for cross-node calls.

**Goal (user).** The machines (MBP, deneb 24/7, the Altair homelab, Android later, possibly something offsite) feel like one workspace. The user should not have to think about which node runs what. Every node is equal: whatever node the UI is connected to can manage everything, and nodes find routes to each other by themselves, with a little help from the user where needed. A VPN (Tailscale) was considered and rejected: the user prefers exposed, protected nodes plus Meowstro's own reverse connection and relay.

## Summary

- **The UI talks to one node, its entry node.** On the Mac that is the local node. A UI without a local node (Android later) talks to any exposed node. Reads come from the entry node's replicas, which sync already fills. A write to a resource another node owns is **forwarded** by the entry node to the owner, which authorises it again and runs it. This replaces "the app connects to several nodes and merges views", and later also the current "talk to the primary node directly, fall back to the local node read-only" path.
- **One mesh transport for every peer call.** `mesh.Client.Do(ctx, peer, req)` (new package `internal/mesh`) keeps a route table per peer. Every existing peer call (sync pulls, blobs, repo and memory bundles, `/mesh/secrets`, placement jobs, nudges, registration) goes through it, so all of them get routing without changes of their own.
- **Three route kinds**, in order of preference: **direct** (the peer's advertised addresses, probed and ranked), **reverse** (a node that cannot be dialled keeps one outbound link to a peer that can, and receives that peer's calls over it as HTTP/2), and **relayed** (one hop through a third node, as an opaque pipe). Streams are supported from the first slice: the link is HTTP/2, so each call, event stream or PTY is its own stream.
- **End-to-end security does not depend on the route.** Every `/mesh/*` call is signed (signature v2) over sender, **target**, method, path, body hash, timestamp and **nonce**. The target rejects a call addressed to another node and a nonce it has already seen. A relayed session runs **TLS 1.3 inside the pipe, pinned to both node keys**, so the relay sees only ciphertext and cannot redirect a session to another node. Direct and reverse routes run over TLS as well: at traefik on the internet, and by default on the LAN with certificates made from the node keys and pinned by peers. The same signatures apply on every route.
- **Forwarding** is `POST /mesh/forward` (and `GET /mesh/forward/stream` for WebSockets). It carries the original request, the caller's identity at the entry node and an idempotency key. Every API route declares an **ownership class** in `routeIO`, which generalises today's `ownerKind`. A test fails on a route without one. When the owner has no route, the answer stays `409 replica`, now with `owner_offline: true` and a reason. **A user's write is never queued.**
- **Live data**: persistent facts keep arriving through sync (the owner nudges right after a forwarded write). Only the transient events (`message.delta`, `task.output`, see `events.Transient`) are relayed live, from the owners to an entry node that has UI clients. `/ws/pty` and `/ws/task` are proxied as streams. Node-specific settings get a node picker. Everything else is location-transparent.
- **Exposure**: a new, separate `--external-listen` listener, meant to sit behind traefik, serves only signed `/mesh/*` calls (and later device tokens for a UI without a local node). Everything else, and every unauthenticated request, gets an empty `404`.

## Current state this must fit

- The MBP app talks to deneb directly: it reads `primary_node_id` from `GET /info` (synced setting, `PUT /settings/primary-node`) and gets deneb's URL and pairing key from `GET /nodes/{id}/credential` (local token only). When deneb is unreachable it falls back to the local MBP node, where replicated cats are read-only. Doorman's "Log in on: <node>" wizard uses the same credential route to run a provider login on another node directly.
- A write to a replica answers `409 {code:"replica", owner_node, owner_name}` (`core.ReplicaError`, `Manager.RequireOwner`, `ownerKind` in `api/api.go` for `/agents/{id}`, `/boops/{id}`, `/feed/{id}/`, `/work/{id}`, `/tasks/{id}`; core paths check the owner too).
- Peer calls: `Manager.peerReq` (`core/memsync.go`, 60 s per call) and `peerCall` (`core/placement.go`) dial `node.url`, the single URL stored at pairing, and sign with `Manager.signCall`. `RegisterWithPeer` and `POST /nodes` call `http.DefaultClient` directly. (Since R0 all of them go through `internal/mesh`; the route is still `node.url`.) There is no event relay and no WebSocket between nodes.
- Signature v1 (`seal.CallMsg`): `meowstro-call-v1|method|path?query|sha256(body)|ts`, 5 minute skew window, no target and no nonce. So a signed call can be replayed within the window, and a call captured on its way to one node verifies on any other node that has pinned the sender. sync.md already lists the replay caveat. (Since R1 nodes sign v2, see §3; v1 remains for peers from before R1.) `/mesh/*` accepts only signed calls from registered peers (`peerAllowed`); the pairing key only reaches `/mesh/register` and non-mesh routes (`pairingAllowed`).
- Listening: one listener (`--listen`, default `127.0.0.1:7777`). A non-loopback listener needs a credential. It serves the whole API plus `/mcp/`, `/cat/secrets` and `/healthz`.

**Near-term path stays.** Nothing here breaks the direct-to-deneb app path: it keeps working until slice F5 switches the app to its local node, and the backend keeps serving it until F5 is installed on the user's app and one more release has passed. [Migration of the app](#9-migration-of-the-app-connection) describes the switch.

## Decisions

### 1. One transport: `mesh.Client.Do`

A new service package `internal/mesh` (the architecture's planned package; it follows the [service pattern](../architecture.md#core-services-and-lock-order): `Deps` with the node id, the identity, the pinned-key lookup, the node and address store, the clock and a `Dialer` seam).

```go
// Do sends req to peer over the best route, signs it (v2) and retries on another route when it is safe to.
func (c *Client) Do(ctx context.Context, peer string, req *http.Request) (*http.Response, error)
// Stream opens a full-duplex stream to peer (WebSocket proxying, event streams, relay pipes).
func (c *Client) Stream(ctx context.Context, peer string, req *http.Request) (io.ReadWriteCloser, *http.Response, error)
```

- `peerReq`, `peerCall`, `RegisterWithPeer`, the move calls and the pairing probe in `POST /nodes` all move onto it. A test in the style of `TestOutboundOnlyThroughSink` fails on an `http.DefaultClient` or `http.NewRequest` to a peer URL outside `internal/mesh` (allowlist: the upstream and provider HTTP clients).
- Callers name a **node id**, never a URL. The route table picks the address.
- **Retry rule.** A failure before the request was written (dial, TLS, link gone) tries the next route at once. After the request was written, `Do` retries only a `GET`/`HEAD` or a request with an `Idempotency-Key` header (forwarding always sets one). Everything else returns the error, which is what sync's idempotent applies and the move protocol's `move_id` already expect.
- Timeouts stay with the caller (`peerCallTimeout`). `Do` adds no deadline of its own.

**Alternatives considered.**
- *A VPN (Tailscale/WireGuard) for routes.* Routes for free, but the user rejected it: another system to run on every device, and Android/offsite depend on a third-party coordinator.
- *Routing only in a gateway node.* The first backlog item had a fixed gateway (Altair). The routing item makes every node equal. A fixed gateway is a single point of failure, and the MBP offsite would lose everything when Altair is down.
- *Give each caller its own reachability logic.* Sync, placement, moves and forwarding would each need to learn about reverse links and relays. One transport keeps them unchanged.

### 2. Routes: direct, reverse, relayed

**Addresses.** Each node advertises a list of addresses in `GET /info` and `GET /mesh/routes`:

| Source | Where it comes from | Example |
|---|---|---|
| `lan` | automatic: interface addresses plus the port of a non-loopback `--listen` (none when it listens on loopback only) | `https://192.168.1.20:7777` |
| `public` | node setting `mesh.public_url` (the traefik URL of the external listener) | `https://deneb.example.net` |
| `manual` | node setting `mesh.addresses` (extra URLs the user types) | `https://altair.example.net:8443` |

A peer stores what it learns in a new node-local table `node_address(node_id, url, source, pinned, last_ok_at, last_error, rtt_ms)` (source `advertised`, `intro` (from another node, see [user decision 1](#decisions-user-2027-01-01)) or `user`). In Cat Trees the user can **add** an address for a peer (source `user`) and **pin** one. A pinned address is always tried first. The pairing URL becomes the first `user` address, and `node.url` stays as a cache of the current direct address for old code paths until R0 has moved them all.

**TLS on the LAN, by default (R2).** A non-loopback internal listener serves **TLS 1.3 with a self-signed certificate made from the node's Ed25519 key** (SAN URI `meowstro:node:<id>`, ALPN `h2` and `http/1.1`). Peers verify it in `VerifyPeerCertificate` against the key they pinned for that node, not against a CA, so a LAN attacker can neither read nor impersonate. The certificate code (`mesh.NodeCert`, `mesh.VerifyPinned`) is built in R2 and reused in R4 for the TLS inside a relay pipe.
- **Pairing**: the first contact with a typed URL has nothing pinned yet. The TLS key is accepted on first use and must equal the identity key in the `/mesh/register` answer. From then on it is pinned like the identity.
- **Loopback stays plain HTTP** (the Mac app on `127.0.0.1`). `--lan-tls=off` exists for a setup where something else terminates TLS in front of the internal listener.
- **The current app path**: the direct-to-deneb app uses `http://` today. During the deprecation window (until one release after F5 is installed), the internal listener accepts both on the same port: it reads the first byte (a TLS ClientHello starts with `0x16`) and serves TLS or plain HTTP. Peers always use TLS once both sides run R2. Plain HTTP on a non-loopback listener is removed together with the direct path.

**Probing.** Every 30 s (on the node clock), and at once after a failure, a node sends `GET /mesh/ping` to each address of each peer. It records the round-trip time and ranks: pinned, then `lan`, then `public`/`manual`, then the lowest RTT. The route changes only when the current one fails or another is at least 30 % faster three times in a row (hysteresis), and every change publishes `node.route`.
- **Cap for larger meshes.** Full probing costs peers × addresses pings per interval, which is fine for 3 to 5 nodes. To keep it bounded: at most 64 probes per 30 s round, and a node with more than 8 peers probes only the current route of each peer every round. The other addresses are probed round-robin within the same budget, and at once when the current route fails. Idle peers (no call in the last 10 minutes) are probed every 5 minutes instead of every 30 s. A mesh big enough to hit these caps needs a smarter scheme (gossiped RTTs), which is out of scope.

**Reverse link.** A node learns from a peer's `GET /mesh/routes` whether that peer can reach it. If peer B cannot reach node A directly but A can reach B, **A opens a link to B**: `GET /mesh/link` (WebSocket, subprotocol `meowstro-link.v1`, upgrade request signed v2). Over the WebSocket (`websocket.NetConn`), A runs an HTTP/2 server with prior knowledge (stdlib `http.Server` with `Protocols.SetUnencryptedHTTP2`, Go 1.27) and B runs an HTTP/2 client. A serves its normal handler on it, so B's calls to A look exactly like direct calls, authentication included. Each call, event stream and PTY is an HTTP/2 stream with its own flow control. A sends no calls over the link: it can dial B directly.
- One link per ordered pair. It is kept alive with WebSocket pings every 25 s, and reconnects with backoff from 1 s up to 60 s, on the clock.
- A node behind NAT with several reachable peers keeps a link to each of them (with 3 to 5 nodes this is cheap), so one reachable peer going down does not cut it off.
- B's route table lists A as `reverse`.

**Relay.** When A has neither a direct nor a reverse route to C, it reads the route tables of its other peers. It picks a B that has a direct or reverse route to C, with cost `rtt(A,B) + rtt(B,C) + 20 ms`, and opens a pipe:
- A → B: `GET /mesh/relay?to=C` (WebSocket, subprotocol `meowstro-relay.v1`, signed v2 with `to = B`). If B is reached over a link, the pipe is a full-duplex HTTP/2 request on the link instead.
- B → C: `GET /mesh/relay/in?from=A` over B's own route to C (WebSocket when direct, a full-duplex HTTP/2 stream when C is on a reverse link to B). B checks that A and C are pinned peers and that it has relay capacity (setting `mesh.relay`, on by default, at most 8 pipes per pair, token bucket `mesh.relay_rate`, default 10 MiB/s per pair). Then it copies bytes in both directions. It never parses them.
- **Inside the pipe**, A and C run **TLS 1.3** with the same node-key certificates as the LAN listener (`mesh.NodeCert`, SAN URI `meowstro:node:<id>`, verified by `mesh.VerifyPinned` against the pinned key; ALPN `h2`). A then runs an HTTP/2 client over it, and C its normal handler. The calls inside are signed v2 as usual. A keeps the session open and reuses it for further calls to C, closing it after 5 minutes idle.
- **One hop only** in v1: `relay/in` refuses to open another relay. Multi-hop waits for a real topology that needs it ([user decision 4](#decisions-user-2027-01-01)).

**Route table and status.** This lives in memory (`mesh.Router`) and is derived from probes, links and peer route tables. `GET /nodes` gains `route: {kind: direct|reverse|relayed|unreachable, via?, url?, rtt_ms, since, error?}` per peer, and the event `node.route` carries the same shape. `node.status` stays: a peer is `online` when any route works.

**Alternatives considered for the reverse link.** A custom frame format over WebSocket (stream ids, windows): more code and a second flow-control implementation. yamux: a new dependency for what HTTP/2 in the standard library already gives. Long-polling: no streams. HTTP/2 over the WebSocket also keeps the handler path identical for direct and reverse calls. If the h2 setup over one `net.Conn` turns out awkward in R3, the fallback is a small stream framing of our own. The wire contract (`/mesh/link`, one TCP flow, signed upgrade) does not change either way.

**Alternative considered for relay confidentiality.** Sealing each request body to the target's X25519 key (the brief's starting point). That works for one-shot bodies, but not for streams (PTY, event streams, bundle streams), and it needs a separate replay and ordering scheme. TLS 1.3 with pinned node keys is in the standard library, gives forward secrecy, covers streams and responses, and its handshake already proves to A that it is talking to C. So a relay cannot redirect a session.

### 3. Signatures v2 and sealing

```
Authorization: Meowstro-Sig v=2, from=<node id>, to=<node id>, ts=<unix ms>, nonce=<16 random bytes, base64url>, sig=<base64url>
sig = Ed25519(sender key, "meowstro-call-v2|" from "|" to "|" METHOD "|" path?query "|" hex(sha256(body)) "|" ts "|" nonce)
```

- The target refuses `to != self` (`401 wrong_target`), an unknown or revoked `from`, a skew over 5 minutes, and a `(from, nonce)` seen within the last 10 minutes (an in-memory set, `401 replayed`).
- **The nonce set is bounded**: at most 100 000 entries per peer, in arrival order, and the oldest are dropped first (entries older than 10 minutes are dropped anyway). A peer that sends more than that in 10 minutes only loses replay protection for its own oldest calls, and every write is idempotent on a durable key (below). Memory stays under a few MiB per peer.
- **After a restart** the nonce set is empty, so a call captured in the 5 minutes before the restart could be replayed once. That is acceptable, because every write that reaches `/mesh/*` is already idempotent: forwarded writes dedupe on their idempotency key in a table that survives restarts, moves on `move_id`, jobs on the task id, and sync applies are upserts.
- **Streamed bodies** (the WebSocket upgrade of a link, relay or forward stream, a bundle upload) sign the hash of an empty body and set `Meowstro-Body: stream`. Their integrity comes from the outer TLS, or from the inner TLS on a relay.
- **Upgrade**: nodes advertise `capabilities.mesh = 2`. A v2 node signs v2 towards peers that advertise it and v1 otherwise. It accepts v1 from peers that do not advertise 2. Once every pinned peer advertises 2, it refuses v1 (the setting `mesh.accept_v1` is off by default after slice R1 has been deployed on every node).
- **Sealing.** *Decision: direct calls are not sealed separately.* On the LAN they go over the node-key TLS (above). Over the internet they go through the external listener, which requires TLS (traefik). Relayed calls get confidentiality from the inner pinned TLS. Secret envelopes (`/mesh/secrets`) stay sealed to the recipient as in 4b, whatever the route. So a relay, or traefik, never sees a secret in the clear.
- **No plaintext address leak**: `/mesh/routes` lists only pinned peers' ids and route kinds, never tokens.

### 4. Forwarding

**Where the decision is made.** `Server.handle` (today `ownerKind` → `RequireOwner` → `409`) becomes:

```
class := routeIO[pattern].Owner          // declared per route
owner := resolve(class, r)               // self, another node, or "shared"/"local"
if owner is self or the class is shared/local: handle locally (today's path)
else if the route is forwardable and mesh has a route to owner: forward, write the owner's answer
else: 409 replica {owner_node, owner_name, owner_offline: true, reason}
```

**Ownership classes** (a new `Owner` field on `routeIO`, with `TestEveryRouteDeclaresOwnership` next to the contract test):

| Class | Resolves to | Routes (examples) |
|---|---|---|
| `agent(path id, kind)` | `agent.node_id` of the agent the id belongs to (`store.OwnerNode` kinds `agent`, `boop`, `feed`, `work`, `task`, plus new `assignment`) | `POST /agents/{id}/messages`, `cancel`, `PATCH /agents/{id}`, `POST /feed/{id}/answer`, `/work/{id}`, `/tasks/{id}/stop`, `/assignments/{id}/…`, `POST /agents/{id}/move` |
| `agentBody(field)` | the node of the agent named in the body | `POST /work` (`agent_id`), backlog claim (the claiming Purrvisor, sync-node-local §1) |
| `spawn` | the body's `node_id`, else `primary_node_id` (see [migration](#9-migration-of-the-app-connection)), else self | `POST /agents` |
| `node` | `?node=<id>` (default: the entry node) | `/settings/keep-awake`, `/settings/task-limits`, `/settings/worker`, `/settings/balance`, `/storage`, local model, `POST /admin/shutdown`, account logins (`POST /accounts/{id}/login`, `/logins`, `/logins/{id}`, `/logins/{id}/input`, see [remote login](#remote-login)) and `account_node` actions, `/sync/run`, terminals that are not a cat's. The toy `request_deploy` targets its caller's node, like today (see [re-authorisation](#re-authorisation-at-the-owner)). |
| `ownerRead(…)` | like `agent`, but for a `GET` of data that lives only on the owner | `GET /agents/{id}/changes`, `/diff` (today `400` on a replica), task output beyond the synced metadata, worktree file views |
| `shared` | none: written locally, sync carries it | projects, canvas, backlog content, vault metadata and values (sealed to each peer by 4b), settings in the sync whitelist, `POST /attachments` (the row is owned by the node that stored it; see [attachments](#attachments-and-large-bodies)) |
| `local` | never forwarded: about the node you are talking to, would hand out its credentials, or would change how you reach it | `GET /pairing`, `POST /pairing/rotate`, `GET /nodes/{id}/credential`, `POST /nodes`, `DELETE /nodes/{id}`, `GET /info`, `GET /ws/events`, `PUT /settings/primary-node`, `PUT /settings/mesh` |
| `mesh` | peer routes, never forwarded | `/mesh/*` |

A `node`-class route is forwarded for `GET` too when `?node=` names another node, because its data is node-local. Reads of every other `GET` are served from local rows. So reads work while the owner is down, as they do today.

**Settings are classified from the sync whitelist, not by hand.** Each settings route declares the setting keys it reads and writes (`routeIO.Settings`). `TestEveryRouteDeclaresOwnership` derives the expected class from `store.SyncedSettingKeys`: a route whose keys are all in the whitelist must be `shared`, a route whose keys are all outside it must be `node`, and a mix fails. The only exceptions are the `local` routes above, each listed with its reason:
- `PUT /settings/primary-node`: `primary_node_id` syncs (it is in the whitelist), but it decides which node the app and new cats start from, so it is always written on the node the user is talking to and reaches the others through sync, never through a forward.
- `PUT /settings/mesh`: `mesh.public_url` and `mesh.addresses` decide how peers reach this node. Editing them through a forward could cut the very route the edit travels on, so they are edited on the node itself (Cat Trees → this node).

So a new setting cannot end up in the wrong class without a test failing: adding its key to `SyncedSettingKeys` moves its route to `shared`, leaving it out keeps the route `node`.

**Wire format.**

```
POST /api/v1/mesh/forward            (signed v2 by the entry node, to = owner)
Idempotency-Key: <ULID>              (same as body.id)
{
  "id": "01MB…",                     // idempotency key: from the client's Idempotency-Key header, else made by the entry node
  "caller": {
    "kind": "local|oidc|device|pairing|agent",
    "subject": "…",                   // oidc sub, device id, agent id; "" for local
    "entry_node": "01M…"
  },
  "request": {
    "method": "POST",
    "path": "/api/v1/agents/01MB…/messages",
    "query": "",
    "headers": {"Content-Type": "application/json"},   // allowlist: Content-Type, Accept, Accept-Language
    "body": "<base64>"                                  // ≤ 8 MiB, like every signed body
  },
  "attachments": ["01MB…"],          // attachment ids the body refers to (see "Attachments and large bodies"); [] when none
  "owner_epoch": 3                   // the entry node's view of agent.epoch (0 when not agent-owned)
}

200 {"status": 201, "headers": {"Content-Type": "application/json"}, "body": "<base64>", "replayed": false}
200 {"status": 201, "headers": {}, "body": "", "replayed": true}   // a replay whose stored response was over 64 KiB or older than 24 h
409 {"error": {"code": "not_owner", "owner_node": "01M…", "owner_name": "deneb", "epoch": 4}}
403 {"error": {"code": "forbidden", …}}       // the caller kind may not use this route on the owner
```

- The owner's answer, including its own errors (`400`, `404`, `409 conflict`), travels inside the `200` envelope. The entry node writes `status`, `headers` and `body` to the UI unchanged. So the UI sees the same answer it would get from the owner.
- `not_owner`: ownership moved (a cat move, or a stale replica on the entry node). The entry node pulls from the named owner once and tries again at most once. If it still fails, it answers `409 replica` with the current owner.
- **Streams**: `GET /api/v1/mesh/forward/stream` is a WebSocket. The upgrade request carries the same envelope, base64 JSON in the header `Meowstro-Forward` (no body), and after the upgrade the owner serves the original WebSocket route (`/ws/pty/{id}`, `/ws/task/{id}`) on it. The entry node copies frames between the UI's WebSocket and this one.
- **Idempotency**: a new node-local table `forward_request(from_node, id, caller_kind, caller_subject, method, path, body_sha256, status, response BLOB, created_at, PRIMARY KEY (from_node, id))`. The key is the pair: ids are made by each entry node (or its UI), so two entry nodes can never collide or replay each other's answers. A repeated `(from_node, id)` with the same `body_sha256` returns the stored response (`replayed: true`). A different hash answers `409 conflict`. Responses over 64 KiB are stored as status only, and the response is dropped after 24 h. The row is dropped after 30 days, when it has served as the audit trail of forwarded writes. It is listed in `syncNotSynced`. The UI sends an `Idempotency-Key` per user action and reuses it on Retry, so a Retry after an ambiguous timeout never applies twice.
- **A replay without a body.** When the stored response was over 64 KiB or is older than 24 h, the replay returns the original status with empty headers and an empty body (`replayed: true`). The entry node passes that on with the header `Meowstro-Replayed: 1`. The UI treats a replayed `2xx` without a body as success: the action already happened. It then refetches the affected resource from the entry node's replica, which the owner's nudge after the original write has usually brought up to date. A replayed non-`2xx` is shown as the error it was.

#### Attachments and large bodies

The envelope carries at most 8 MiB, like every signed body. Attachments do not go through it.

- **Upload to the entry node, then refer by id.** The UI stores an image or a file with `POST /attachments` on its entry node, as today (20 MiB cap, downscaling by `StoreUpload`). The route is `shared`: the `attachment` row is owned by the node that stored it, its metadata (`sha256`, `mime`, `size`, dimensions) syncs, and its bytes stay on that node until someone fetches them. The forwarded request (a message, a spawn) refers to the ids in its JSON body (`"attachments": [...]`) and lists them in the envelope's `attachments` field.
- **The owner gets the row and the bytes before it runs the handler.** For each listed id the owner checks that the row is present. If it is not yet (sync has not carried it), it pulls once from `caller.entry_node`, bounded by the forward's timeout. Then it fetches the bytes with the existing `EnsureBlob` path: `GET /mesh/blob/{sha256}` from the entry node, or any peer that has the blob, over whatever route there is, verified against `sha256`. A missing row or blob after that answers `400 unknown attachment`, as a local send does. So the message and its images arrive together, and the provider turn on the owner has the bytes.
- **Why not a streamed forward body (`Meowstro-Body: stream`)?** It would work, but the upload then lives only on the owner, and the entry node's UI cannot show the picture it just sent until the blob comes back through sync. Uploading locally reuses the existing blob machinery (lazy fetch, sha256 check, background fetcher) and shows the image at once. `Meowstro-Body: stream` stays for WebSockets and bundle streams.
- **Any other body over 8 MiB** is refused by the entry node with `413` before it forwards anything.
- **`attach_file`** is a cat's toy on its own node (the MCP token talks to the cat's node), so it is never forwarded. The attachment is owned by the cat's node and reaches other nodes as above. A Purrvisor toy that a remote kitten forwards under `KindAgent` (M5) refers to its attachments by id in the same way.

**GETs of attachments and owner-only data.**
- `GET /attachments/{id}` is not forwarded. The metadata is synced, so every node has the row. The bytes are fetched on first view by `EnsureBlob` through `/mesh/blob`, which now goes through `mesh.Client`, so a blob on a node behind NAT or on a relay is reachable too. An owner with no route gives today's "image not available (owner offline)".
- `/mesh/blob` always returns the whole blob, because the receiver checks its sha256 before storing it. So the header allowlist does **not** gain `Range`. Nothing in the UI asks for a range today.
- `ownerRead` responses come back inside the 8 MiB envelope. Routes that can exceed it (task output, worktree file views) page with a cursor (`after=`, or `offset`/`limit` for files); F3 adds the cursor where it is missing. A response that is still over the cap answers `413 too_large` and is never truncated silently.

#### Remote login

Today Doorman's "Log in on: <node>" wizard (on main) fetches the target node's URL and pairing key with `GET /nodes/{id}/credential` and calls that node directly. With the `node` class, the wizard calls its entry node with `?node=<id>` on every step instead, and the entry node forwards:

- `POST /accounts/{id}/login?node=<id>` (the terminal login) and `POST /logins?node=<id>` (start a login session, which returns a `LoginAction`).
- `GET /logins/{sid}?node=<id>` (polling), `POST /logins/{sid}/input?node=<id>` (pasting a code) and `DELETE /logins/{sid}?node=<id>` (cancel).
- A login session is pinned to the node that runs it: its id is node-local (in memory on that node, never synced). So the UI keeps the node id with the session id, and **every step carries the same `?node=`**. A step without it goes to the entry node, which does not know the session and answers `404`.
- The terminal login is a WebSocket, so it goes through `/mesh/forward/stream` (F4).
- The credential fetch goes away. The wizard keeps working the old way until F5 switches it, and then the old way is removed with the rest of the direct path (see [migration](#9-migration-of-the-app-connection)).

#### Re-authorisation at the owner

The owner trusts the entry node's statement of who the caller is only because the entry node is a pinned peer (decision 7 in sync.md: a paired node is trusted). It maps the caller to its own auth context and then runs the normal handler, with its normal checks:

| Caller at the entry node | Becomes at the owner | Notes |
|---|---|---|
| local token | `KindForwardedUser{via}`: the same rights as the local token | except the `local` class, which is never forwarded anyway. So the user's pairing key and credentials never leave a node by forwarding. |
| OIDC user | the same, subject kept | the owner does not check the JWT again (it may not know the issuer). The entry node did. |
| device token (later, exposed node) | the same as OIDC, subject = device id | see [user decision 3](#decisions-user-2027-01-01) |
| pairing key (a peer using the normal API with the pairing key) | `KindPairing` | the same limits a pairing caller has on the owner today: it can never escalate to user rights by forwarding |
| a cat's MCP token (a Purrvisor toy on a remote kitten, M5) | `KindAgent{agent_id}` | the owner checks the toy's rule against the replicated agent rows (is the caller the kitten's parent, which scopes, is the toy enabled) |
| the entry node itself (core actions: pokes, outbox) | refused on `/mesh/forward` | node-originated calls use their own `/mesh/*` routes (F6) |

Every forwarded write is logged by the owner (`slog` at info with from node, caller kind, route and status) and kept in `forward_request`.

**Forwarding never skips a confirmation.**
- `request_deploy` stays user-confirmed at the owner. A forwarded call (a remote kitten's Purrvisor toy under `KindAgent`) only stores a `deploy_request` on the owner, exactly like a local call. The owner's restart coordinator then asks the user its own Hairball, which reaches every UI through sync, and an answer from another node is forwarded back to the owner like any Hairball answer. Nothing in the envelope can mark a deploy as approved.
- `POST /admin/shutdown` (and the toy `shutdown_app`) and account logins on another node get a confirm dialog in the UI that names the node ("Quit Meowstro on deneb?", "Log in to Claude on deneb?"), so a node picker left on the wrong node cannot stop or change the wrong machine by accident (F5).

**When the owner is unreachable**: `409 {code:"replica", owner_node, owner_name, owner_offline: true, reason: "no_route"|"timeout"|"key_changed"|"revoked", since}`. Nothing was applied, and nothing is queued. `timeout` after the request was written is the one ambiguous case. The message says "may have been applied; Retry is safe", because Retry reuses the key.

**Alternatives considered.**
- *Send the original request to the owner's normal route with a signature plus an "on behalf of" header.* This needs no envelope, but the owner's normal routes would then accept peer signatures. Today `peerAllowed` confines peer credentials to `/mesh/*`, and that rule is worth keeping: one route where a peer may speak for a user is easier to audit than every route.
- *A durable queue for writes while the owner is offline* (the proposal in sync.md's open question 2, now answered). The user decided "never queue silently". A user action either happens now or is refused with the reason. Only node-originated messages (a kitten's `report_done` to a Purrvisor on another node) get a durable, visible outbox (F6), because dropping them loses information and nobody is waiting on them in a dialog.
- *Forward reads too, for freshness.* Replicas are the point of sync, and reads must work while the owner is down. Only `ownerRead` routes, for data that never syncs, are forwarded.

### 5. Live data

- **Persistent facts come through sync.** Every applied page already publishes the local `*.changed`/`*.updated` events. After a forwarded write, the owner nudges the entry node at once (`POST /mesh/nudge`), and slice F4 builds the `wait=` long-poll on `/mesh/ops` that sync.md lists as not built. So the replica row follows the forward response within about one round trip. The UI also has the forward response itself right away.
- **Transient events are relayed.** The owner serves `GET /mesh/events?types=transient` (WebSocket over any route): its `events.Transient` events (`message.delta`, `task.output`) and any type the contract marks `relay: true`. The entry node subscribes to a peer while it has at least one UI client on `/ws/events` **and** that peer owns at least one non-retired agent. It republishes the events to its own subscribers without storing them (they are transient, so `?after=` resume is unaffected). There is no relay of persistent events, so the UI never gets a fact twice.
- **PTY and task terminals**: `/ws/pty/{id}` and `/ws/task/{id}` of a remote cat are `agent`/`ownerRead` class and go through `/mesh/forward/stream`. Masking stays on the owner (`PTYOut`, the per-viewer `vault.Stream`), so secret values are masked before the bytes leave the owner. On a relayed route the stream is inside the pinned TLS.
- **Node picker**: routes of class `node` take `?node=`. In the UI the node-specific settings (keep awake, task limits, storage, local model, janitor and deploy, account logins, worker mode, docker mode) show a node picker, defaulting to the node the UI talks to. Everything else has no node in the UI, beyond the owner badge the agent list already shows.

### 6. Reachability UX

Settings → Cat Trees, per peer:
- A route badge: `direct · LAN · 3 ms`, `direct · public · 41 ms`, `reverse · deneb keeps a link`, `relayed via altair · 58 ms`, or `unreachable since 12:04`, with the last error of each address (`connection refused at https://…`, `TLS: certificate expired`, `401 wrong_target`, `key_changed`).
- The address list with source and last result. **Add address** (typed URL, probed at once, shows the result), **Pin** and **Remove** (user addresses only).
- For this node: **Addresses** (the advertised `lan` ones shown read-only, plus `public` URL and manual extras editable: node settings `mesh.public_url`, `mesh.addresses` through `PUT /settings/mesh`, class `local`: edited only on the node itself), **Relay for other nodes** (`mesh.relay`), and whether the external listener is on (read-only, it is process config).
- A cat's owner badge shows the route when it is not direct ("deneb · relayed via altair"), so slowness has a visible cause.

Errors in the UI (toast or inline, always with the node name):
- Owner offline: "Whiskers runs on deneb, which is unreachable (no route since 12:04). Nothing was sent." [Retry] [Cat Trees].
- Ambiguous timeout: "deneb did not answer in time; the message may have arrived. Retry is safe." [Retry].
- Key changed or revoked: "deneb's key changed; calls to it are refused until you re-pair it." [Cat Trees].
- A PTY over a route that drops: the terminal shows "reconnecting to deneb…", and the UI reattaches through whatever route comes up (PTY output is not replayed, as today).

### 7. Exposure and listeners

- **Process config, not settings**: `--external-listen` / `MEOWSTRO_EXTERNAL_LISTEN` (e.g. `0.0.0.0:7443`, behind traefik, which terminates TLS with Let's Encrypt). It is deployment config that lives next to the compose file and the traefik labels, and it must be known before the API starts. A wrong database setting should not lock a headless node out. `deploy/` gets a compose example with traefik labels (slice X).
- **What it serves**: `/api/v1/mesh/*` with signature v2 only; `/api/v1/info` signed only (the pinned-peer view); with `--external-pairing` (off by default) also the pairing key on `/api/v1/info` and `/api/v1/mesh/register`, for pairing a node from outside the LAN. Later the device-token API ([user decision 3](#decisions-user-2027-01-01)).
- **What it does not serve**: everything else. No `/healthz` (traefik checks the internal listener), no `/mcp/`, no `/cat/secrets`, no `/git/`, no local token, no OIDC. An unauthenticated or non-allowed request gets `404` with an empty body, the same as an unknown path, so a scanner cannot tell it is Meowstro. Failed credentials count towards the existing rate limit (`429`).
- **No forward-auth in front of `/mesh/*`.** traefik forward-auth and Authentik must **not** sit in front of `/api/v1/mesh/*`: mesh callers are machines, which cannot complete an OIDC login, and their signature is the authentication. The traefik example in `deploy/` routes `/api/v1/mesh/*` (and signed `/api/v1/info`) without any auth middleware. Forward-auth and OIDC apply only to the later device-token UI path ([user decision 3](#decisions-user-2027-01-01)), on its own router rule.
- **The internal listener** (`--listen`) is unchanged: loopback for the Mac app, the LAN address on deneb.
- **Change to the remote-access item (flagged).** That item said "`/mesh/*` is not routed externally; only the client API and websockets". The routing item reverses it: peers need `/mesh/*` on an exposed node for direct calls, reverse links and relays. So `/mesh/*` (signed only) is the **only** thing routed externally by default, and the client API is not. The rest of that item still stands: TLS at traefik, rate limits, the pairing key and local token never sent over the internet (pairing from outside is opt-in), and per-device tokens for a UI without a local node.
- Any node may be exposed, not only Altair. With deneb exposed (the 24/7 node), the MBP offsite reaches it directly. Altair is a second way in and a relay for LAN-only nodes.

### 8. Threat model

Assets: shell on every machine (cats run code), provider logins, vault and git secrets, the transcripts. The trust model stays "a pinned peer is trusted" (sync.md decision 7). This design adds routes, so the questions are what a route, a relay or a stolen node can do.

| Threat | What it can do | Mitigation |
|---|---|---|
| **Internet scanner** on an exposed node | probe, brute force | external listener: `404` to everything unauthenticated, no fingerprintable route, rate limit on failed credentials, pairing key not accepted by default, TLS at traefik. Verifying a signature for an unknown `from` is a map lookup (no crypto), so it is cheap to reject. |
| **Malicious relay** (a compromised paired node on the path) | see who talks to whom, when and how much; drop or delay | cannot read (inner TLS pinned to both keys), cannot redirect (the TLS handshake proves the target's key; v2 `to`), cannot replay (TLS; v2 nonce), cannot change a call (TLS, signature). Dropping is a failure: `Do` fails over to another route, and the badge shows the relay. |
| **Route poisoning** (a peer claims routes it does not have) | attract traffic, black-hole it | it only ever gets ciphertext. Routes are scored by results: a relay whose pipes fail is skipped for 10 minutes. |
| **Network attacker on the LAN** | sniff, inject, impersonate a node | from R2, **HTTPS on the LAN is the default**: peer calls go over TLS with node-key certificates that peers verify against the pinned key, so a LAN attacker sees only ciphertext and cannot pose as a node (no CA to fool). v2 adds target and nonce on top. Remaining gaps: the first contact at pairing (trust on first use, checked against the register answer), plain HTTP from the old app path during the deprecation window (a sniffer could see UI traffic and the pairing key on it, as today), and a node run with `--lan-tls=off`. Before R2, as today: signed but not encrypted, with secrets sealed. |
| **Compromised peer** (its node identity and disk in an attacker's hands) | everything a pinned peer may do: forward as the user, write shared rows, receive sealed secrets, run cats it owns | unchanged trust model, but it **cannot impersonate another node** (signatures), cannot forge owned rows of other origins (sync ownership rule), cannot get pairing keys or credentials through forwarding (the `local` class), and its forwarded writes are on record at the owner (`forward_request`, logs). Response: revoke it (mesh-wide, [user decision 1](#decisions-user-2027-01-01), R5) and rotate secrets, as 4b already says. |
| **Replay** | repeat a captured signed call | v2 `to` and nonce (10 minute set, at most 100 000 per peer). Writes are idempotent on durable keys, which covers the restart gap. Inside a relay: TLS. |
| **Stolen device** (MBP or Android) | the node identity, local token, pinned keys and opened secrets are on its disk. An attacker with the disk unlocked can act as that node and as the user through forwarding. | FileVault and the login password are the first layer (say so in the docs). Revoke the node on any node: with mesh-wide revocation ([user decision 1](#decisions-user-2027-01-01), R5) a revocation is a synced, add-only row, so every node refuses its key from the next sync round, even the nodes the user cannot reach right now. Rotate the provider and vault secrets it held. Device tokens (Android) are revoked the same way, and the OIDC session in Authentik. Later: keep the Mac node's identity in the keychain. |
| **Exhaustion through links or relays** | many streams, large pipes | per pair: 1 link, at most 100 h2 streams, 8 relay pipes, the relay token bucket. Relaying can be turned off per node. |

What this design does **not** protect against: a malicious paired node using its full rights (that is trust model decision 7, unchanged), and metadata (traffic patterns) visible to a relay.

### 9. Migration of the app connection

1. **Until F2**: the app keeps talking to `primary_node_id` directly, with the read-only local fallback. Doorman's login wizard keeps using `GET /nodes/{id}/credential`. Every node still answers `409 replica` for remote-owned writes, because the app normally talks to the owner (deneb).
2. **F2, F3 and F4 deployed on all nodes**: the local MBP node forwards. The app's fallback stops being read-only: when deneb is not directly reachable, writes through the local node are forwarded along whatever route exists. The app itself has not changed yet.
3. **F5 (frontend)**: the app always talks to its local node (the entry node), including node-scoped settings and remote login through `?node=`. F5 needs F3 (the `node` class and `spawn` with `node_id`) and F4 (the terminal login and PTYs over `/mesh/forward/stream`). The app stops using the direct path, the credential fetch and the fallback logic. So the pairing key no longer goes to the app, which is a security gain.
4. **Deprecation, explicitly.** The backend keeps the direct path working, and keeps `GET /nodes/{id}/credential`, **until F5 is installed on the user's app** (running, not just merged), because an older app still depends on both. From then on the credential route is marked deprecated in api.md. It is **removed one release later**, together with the app's leftover direct-path code. Nothing is removed earlier, even when F5 has landed on main.
5. `primary_node_id` stays, with a new meaning: the **home node**, the default node for new cats (`spawn` class) and the node a UI without a local node connects to first. The setting keeps its name, key and API, so no migration is needed.

### 10. Fit with the sync slices and the cat move

| Slice | Effect |
|---|---|
| sync-node-local 2 (backlog and claim log) | A claim for a Purrvisor on another node is `agentBody` class and is forwarded to the claimer's owner (F3). Until then, `409 replica` as today. The claim log itself is unaffected. |
| 3 (issue sync) | "Run now" is forwarded to the poller node (`node` class, `?node=` = `issue_sync.node_id`). Choosing the poller node is a shared column. |
| 4 (usage and deploy history) | Read locally as designed. `request_deploy` from a Purrvisor on another node reaches the owner through forwarding under `KindAgent` and stays user-confirmed by the owner's restart coordinator (the Linux deploy integration is still separate). |
| 5 (fencing) | The owner's forward handler resolves ownership with the same `RequireOwner` (plus `epoch` after slice 5). A forward that arrives after a move gets `not_owner` with the new owner and epoch, and the entry node follows once. |
| 6 (write forwarding) | **Replaced** by this note's slices F1–F3 and F6. |
| 7 / cat move M0–M7 | The move calls (`/mesh/agents/{id}/move/*`) go through `Do`, so a move to or from a node behind NAT or on a relay works. B pulls the bundle from A over whatever route there is. Activation through sync already works transitively. Move precondition 1 (`replica`) goes away with F2: `POST /agents/{id}/move` is `agent` class, so *Move to…* works from any node. Precondition 4 "B online" becomes "B has a route". **M5** needs F6 (the poke outbox) and F2 with `KindAgent` (supervise tools across nodes). |
| sync stages 1–4b | Unchanged protocols. Pulls run over routes, so a node behind NAT is pulled by others through its reverse link, and two nodes that only share a relay sync directly instead of through op relay. "Pull, never push" stays: a reverse link changes who dials, not who pulls. |

## Slice plan

Each slice lands alone, with its tests. e2e tests run two or three in-process nodes (`startNodes`, `provider.Fake`, the fake clock) on a **test network**: a new `meshtest.Net`, injected through `core.Config.MeshDialer`. Every node's `mesh.Client` dials through it. It has a reachability matrix (`net.Block(a, b)`, `net.NAT(a)`: nobody can dial a, a can dial out) and can wrap any node's relay pipes with a recorder or a tamperer. The nodes' advertised addresses are their `httptest` URLs plus unreachable fake ones. Waits use `node.route` and the existing event helpers, never sleeps. Tests that set a process global stay serial, as AGENTS.md says.

**Order, by user value.** The table below is in build order.

1. **MVP, one workspace on today's LAN: R0 → R1 → F1 → F2.** The MBP's local node forwards to deneb over the LAN addresses pairing already stored, so the app's fallback stops being read-only for the everyday actions (messages, Hairballs, work items, assignments).
2. **Offsite: X + R2 → R3 → F4.** deneb and Altair get an external listener behind traefik (X), and nodes advertise and probe addresses, with TLS on the LAN (R2), so the MBP offsite dials deneb's public URL. R3 gives the MBP, which is never exposed, a reverse link so deneb can pull from it. F4 brings live output and terminals of remote cats.
3. **Then F3 → F6 → F5**: node-scoped settings, owner reads, claims, spawn and remote login (F3), the node outbox for kitten reports across nodes (F6, the cat-move M5 prerequisite), then the app switches to its local node (F5).
4. **Last: R4, then R5.** Once deneb is exposed, a relay is only needed for a node that is LAN-only and cannot dial an exposed peer, so R4 waits. Introductions and mesh-wide revocation (R5) come after, as pairing by hand still works for 3 to 5 nodes.

**Dependencies** (what each slice needs, independent of the order above): R1 needs R0. F1 needs R0. F2 needs R1 and F1. X needs R1 (it serves v2-signed calls only). R2 needs R1 (signed `/mesh/ping` and `/mesh/routes`). R3 needs R2 (it detects unreachability from `/mesh/routes`). F4 needs F2; its NAT test needs R3. F3 and F6 need F2. F5 needs F3 (the `node` class with `?node=`, `spawn` with `node_id`) **and** F4 (forwarded WebSockets for terminals and the terminal login); its route badges and address editing need R2, and its `reverse` badge R3. The `relayed` badge state is shown once R4 lands. R4 needs R2 (route tables, the node-key TLS code) and R3 (a pipe over a link). R5 needs R2 (`/mesh/routes` carries the introductions).

| # | Slice | Contents | e2e tests |
|---|---|---|---|
| R0 ✅ | Transport seam (**built** 2027-01-01; see the notes under the table) | `internal/mesh` with `Client.Do`/`Stream`, one direct route per peer (= `node.url`). `peerReq`, `peerCall`, `RegisterWithPeer`, `POST /nodes` probe moved onto it. `Config.MeshDialer`, `meshtest.Net`. A lint test against raw peer HTTP. No behaviour change. | All existing sync, secrets, placement and pairing e2e tests pass unchanged over `meshtest.Net`. A blocked pair in the net marks the peer offline. |
| R1 ✅ | Signature v2 (**built** 2027-01-01; see the notes under the table) | `to`, `from`, nonce, replay set, `Meowstro-Body: stream`, `capabilities.mesh = 2`, v1 accepted from old peers, `mesh.accept_v1` | A call signed for C and sent to B is refused `wrong_target`. The same nonce twice is refused. A node on v1 (capability absent) still syncs with a v2 node. The A-B-C secrets plaintext test still passes. |
| F1 ✅ | Ownership classes (**built** 2027-01-01; see the notes under the table) | `routeIO.Owner`, the class table above, `TestEveryRouteDeclaresOwnership`, `assignment` owner kind, `409 replica` gains `owner_offline`/`reason` (contract regenerated). Still refuses instead of forwarding. | Every route has a class. The existing replica 409 tests pass. New: `/assignments/{id}` writes on a replica → `409 replica`. |
| F2 | Forwarding of agent-owned writes | `POST /mesh/forward`, `forward_request` (migration), caller mapping, `not_owner` follow-up, `Idempotency-Key`, nudge after a forwarded write | From B on A's cat: send a message (Fake turn runs on A), answer a Hairball, add a work item, approve an assignment, all with the same result as calling A. The result appears on B through sync. The same key twice → one write (`replayed`). The same id from two entry nodes → two writes (the key is `(from_node, id)`). A replay of a response over 64 KiB → the original status with an empty body and `Meowstro-Replayed: 1`. A blocked → `409 replica owner_offline`, nothing applied. A pairing-key caller's forward cannot reach a user-only route. A moved cat → `not_owner` and one follow-up. (The same calls over a reverse link and a relay are tested in R3 and R4.) |
| X | External listener | `--external-listen`, `--external-pairing`, the allowlist, `404` for the rest, `deploy/` traefik example (no forward-auth or OIDC middleware on `/api/v1/mesh/*`), auth.md section | Through the external server: every non-mesh route and every unauthenticated request → empty `404` (the test walks the registered routes); `/mcp/`, `/healthz` absent; a signed mesh call works; the pairing key is refused unless `--external-pairing`. |
| R2 | Addresses, probing, direct ranking, LAN TLS | `addresses` in `/info` and `/mesh/routes`, `GET /mesh/ping`, `node_address` (migration), settings `mesh.public_url`/`mesh.addresses`, `PUT /settings/mesh`, pin/add/remove routes, route table, probe caps, `GET /nodes` `route`, event `node.route`. Node-key TLS on a non-loopback internal listener (`mesh.NodeCert`, `mesh.VerifyPinned`, first-byte sniffing for the old plain-HTTP app path, `--lan-tls=off`), pinned at pairing. | A peer with two addresses, the first blocked, syncs over the second. A pinned address wins over a faster one. Blocking every address → `unreachable`, then unblocking → `direct` (fake clock advances the probe). **Peer calls on the LAN listener are TLS**: a peer presenting a certificate from another key is refused; pairing pins the TLS key and fails when it differs from the register answer; a plain-HTTP app request on the same port still works. With 10 fake peers, one probe round stays within the cap. |
| R3 | Reverse link | `GET /mesh/link`, HTTP/2 over the WebSocket, detection from `/mesh/routes`, keepalive and backoff, the link as a route | `net.NAT(A)`: B pulls A's ops, a blob and a repo bundle from A through the link. A placement job from B runs on A. F2's forwarded calls from B to A's cat work through the link. Killing the link: B shows `unreachable`, A reconnects, sync resumes. |
| F4 | Live data | `GET /mesh/events?types=transient`, demand-driven subscription, contract flag `relay`, `GET /mesh/forward/stream` for `/ws/pty` and `/ws/task`, `wait=` long-poll on `/mesh/ops` | A UI WebSocket on B receives `message.delta` of a Fake turn on A, also with A behind NAT (R3's link), and nothing twice. A PTY on A echoes through B. A vault value typed in A's shell arrives masked on B. No UI client on B → no subscription. |

| F3 | Node-scoped and owner reads, claims, spawn, remote login | `node` class with `?node=` (GETs included), `routeIO.Settings` and the whitelist-derived settings check, `ownerRead` (diff, changes, task output) with page cursors and `413 too_large`, `agentBody` for claims and `POST /work`, `spawn` with `node_id`, the envelope's `attachments` (row pull and blob fetch before the handler), login sessions forwarded with `?node=` | From B: set A's keep-awake and task limits; read the diff of A's cat; claim a backlog item for A's Purrvisor (after sync-node-local slice 2); spawn a cat on A with an image uploaded to B (the Fake turn on A sees the bytes). **A login on A from B**: `POST /logins?node=A` returns A's `LoginAction`, `GET /logins/{sid}?node=A` polls, `POST /logins/{sid}/input?node=A` pastes the code (a Fake login flow), and the account is logged in on A only; the same session id without `?node=` → `404` on B. `local` routes are never forwarded (the test walks them, including `PUT /settings/primary-node` and `PUT /settings/mesh`). A settings route whose key is added to `SyncedSettingKeys` fails the class test until it is `shared`. |
| F6 | Node-originated outbox | A durable `mesh_outbox(id, to_node, route, body, attempts, next_at, created_at)` for pokes, kitten reports and toy notifications to a remote agent's owner. `POST /mesh/poke`. Visible in `/sync/status` (count, oldest). Never used for user writes. | A kitten on A reports done to its Purrvisor on B. With B blocked, the poke waits in A's outbox and is delivered once when B returns (idempotent by id). This is the cat-move M5 prerequisite. |
| F5 | App on its local node (after F3 and F4) | The frontend talks only to its entry node: route badges and address editing in Cat Trees, node picker on node-scoped settings, confirm dialogs naming the node (shutdown, account logins), Doorman's "Log in on: <node>" wizard moved to `?node=` on every step (no credential fetch), error texts above, `Idempotency-Key` per action, a replayed `2xx` without a body treated as success plus a refetch, the app stops using the direct path, storyboard and prototype, contract test lines. The backend keeps the direct path and the credential route (see [deprecation](#9-migration-of-the-app-connection)). | Flutter tests: route badge states, picker, owner-offline toast with Retry reusing the key, a replayed empty `2xx` refetches, the shutdown and login confirm dialogs name the node. **Login wizard**: every request of a login on another node carries the same `?node=` (start, polling, pasting a code, cancel, terminal) and none calls `nodeCredential`. Backend: an e2e login on A through B's entry node with a Fake flow. |
| R4 | Relay, one hop | `/mesh/relay`, `/mesh/relay/in`, inner TLS with R2's node-key certificates, route choice via peers' route tables, relay limits and `mesh.relay`, the `relayed` badge state | `net.Block(A, C)` both ways, both reach B: A and C sync directly through B (cursors show the route is not op relay), a forwarded call and a `message.delta` relay work. **The recorder on B sees no plaintext marker** from A's or C's bodies. A tampering pipe (one flipped byte) → TLS failure and failover. B pointing A's pipe at D → handshake fails (wrong key). `net.NAT(C)` plus relay: A → B → C over B's link to C. |
| R5 | Introductions and mesh-wide revocation (user decision 1) | a peer's `/mesh/routes` carries its pinned peers' identity docs, signed by it; introduced keys pinned as `intro`; a shared add-only `node_revocation(node_id, fingerprint, at, by)` table honoured by the signature check and by secret sealing | A paired with B only learns C from B and forwards to C. Revoking C on A → B and (after sync) every node refuses C's signature and stops sealing to it. A revoked key cannot be reintroduced. |

**R0 as built (2027-01-01).** Differences from the plan above:
- *Pairing entry point.* The pairing-key calls cannot name a node id: `POST /nodes` probes before the peer exists, and `RegisterWithPeer` runs before `AddNode` (a key conflict must keep the node out). Both go through `mesh.Client.DoPairing(ctx, baseURL, req)`: unsigned, the caller sets the pairing key, a direct route to that URL. Every signed call goes through `Do` by node id. R1/R2 can keep this entry point for the first contact.
- *Signing* stays in core for now (`Deps.Sign` = `Manager.signCall`, v1): `Deps` has no identity or pinned-key lookup yet, they move into the package with R1. No clock in `Deps` either (no probe timers until R2). A request that already carries an `Authorization` header is sent as is.
- *Retry rule*: built as the route loop with `canRetry` (unit-tested with two routes); with one route per peer nothing is retried in practice.
- *No move calls exist yet* (cat move M0-M7 are not built), so none were moved; they must use `Do` when they land (the lint test enforces it).
- *meshtest.Net* names nodes by listen address, so parallel e2e tests share one net (`testNet` in `e2e_helpers_test.go`) without a process global changing per test. `Block(a, b)` is both ways and also closes the open connections between the pair: without that, a kept-alive connection kept the "blocked" peer reachable. `NAT(a)` and relay pipes come with R3/R4. Before R0 the e2e tests tapped peer calls through `http.DefaultClient.Transport` (the secrets plaintext recorder, placement fault injection); that is now `core.Config.MeshWrapTransport` (`mesh.Deps.WrapTransport`) around the mesh transport. The core unit test `TestSyncRunWaitsForItsOwnRoundAfterAFailedOne` had to store its fake peer, since calls now route by node id.
- *Offline* is still the existing signal: `pollPeers` publishes `node.status` `offline` when a call fails; the stored status stays `last_seen`-based (45 s). Test: `TestMeshBlockedPairMarksPeerOffline`.
- *Lint test* (`TestPeerHTTPOnlyThroughMesh`): flags `http.DefaultClient`/`DefaultTransport`/`Get`/`Post`/..., an own `http.Client`/`http.Transport`, and `http.NewRequest*` to a `.URL` field or an absolute `/api/v1` URL, outside `internal/mesh`; allowlist (may only shrink): `core/gitcreds.go`, `core/claudeusage.go`, `core/copilotusage.go`, `core/login.go`, `internal/provider/`, `internal/localmodel/`, `internal/secretcli/`, `internal/eval/`.

**R1 as built (2027-01-01).** Differences from §3:
- *Replay set fails closed.* §3 drops a peer's oldest nonces when its set is full. As built, a full set (100 000 live entries for one peer) refuses further calls from that peer with `429 replay_capacity` until the oldest expire, so replay protection is never lost. Entries expire 11 minutes after they arrived (`replayWindow = 2*maxSkew + time.Minute`, not the 10 minutes §3 names: a call with ts 5 minutes ahead accepted at t0 still passes the inclusive skew check at t0+10m, so a 10-minute window let that replay in at the edge), on the node clock (`core.Config.Clock`); the ±5 minute skew check stays on wall time, as the signer stamps wall time. Code: `auth/replay.go`.
- *v1 from a peer that advertises 2 reaches `GET /info` only* (else `401 v1_refused`). §3 refuses all v1 from such a peer. But a node learns a peer's version from its `/info`, polled with a signed call: after B upgrades, A still holds B's old capabilities and signs v1, and B (which knows A advertises 2) would refuse the very poll that tells A to switch. `/info` is read-only, so a replayed v1 `/info` gains nothing. The other direction (a rollback: B signs v2 to an old A, which refuses it) heals through the existing 401 path: `pollPeers` clears `reg_sent`, and `RegisterWithPeer` now stores the capabilities from the pairing-key `/info` answer.
- *`mesh.accept_v1`* is node-local, **default on** in R1 (§3 turns it off once every node runs R1: a later default change, or the user per node). It is set through a new `GET`/`PUT /settings/mesh` `{accept_v1}` (contract regenerated); R2 adds the addresses to the same route.
- *Signing stays in core* (`Deps.Sign` = `Manager.signCall`, which now picks v1 or v2 from the peer's stored `capabilities.mesh`). Verification stays in the `auth` middleware (`auth.Peers`, built by `core.PeerVerifier`). Moving identity and pinned keys into `mesh.Deps` waits until `mesh` itself needs them (R2's node-key TLS).
- *`Meowstro-Body: stream`* is set by `mesh.Client.Stream` and accepted only on an upgrade request (no streamed bundle upload exists yet; one must be allowlisted when it lands). A refused signed call still counts towards the per-address failure limit (10 per minute, then `429`), as before R1; a peer stuck on v1 behind `accept_v1 = off` can trip it.
- *Tests*: `TestMeshSigV2TargetAndReplay` (signed for C sent to B → `wrong_target`; the same nonce twice → `replayed`; v1 from a v2 peer only on `/info`; three nodes sync with `accept_v1` off everywhere, so they sign v2), `TestMeshSigV1NodeStillSyncs` (a node with `core.Config.MeshLegacyV1`, which advertises no `mesh`, signs v1 only and refuses v2, syncs both ways with a v2 node; `accept_v1` off refuses it), `auth/signed_test.go` (replay set bounds and expiry, the v1 policy, the legacy seam). The A-B-C secrets plaintext test runs unchanged, with v2.

**F1 as built (2027-01-01).** Differences from the plan above:
- *Where it lives.* `Owner{Class, Kind, Param, Field}` and the resolver are in `internal/api/ownership.go`; `routeIO` entries carry `Owner` and `Settings`. The contract writes both per route (`owner`, `settings`) and gains a top-level `replica_error` schema (the 409 body was not in the contract before). `TestEveryRouteDeclaresOwnership` and `TestSettingsClassFromWhitelist` are in `ownership_test.go`, next to the contract test.
- *Settings check moved into F1* (the table lists it under F3). There is no route per setting key, so a settings route declares the keys it touches (`prefix.*` for `snapshot_exclude.<project>`); every route under `/settings/` must declare them. Other routes that read a setting (e.g. `GET /providers`, which also carries node-local capabilities) do not, and are classified by what else they serve.
- *There is no `/assignments/{id}` route.* Assignment writes are `/agents/{id}/assignments/{aid}/{ack,review,signoff}`. They are `agent` class on `{aid}` with the new kind `assignment` (`Param` names the wildcard), so a path that pairs a local cat with a replica's assignment is refused too (the old `ownerKind` passed it and the core answered 404).
- *A second new kind, `backlog`*: the Purrvisor holding a claimed backlog item, for `POST /backlog/{id}/release` (the core already checked the claimer; the design table had no class for release). An unclaimed item resolves to nobody, so the handler's `409 conflict` stays.
- *What F1 refuses.* `agent` and `agentBody` writes, `spawn` with another node's `node_id` (was `400` "remote spawn is not available yet"), and `node` routes whose `?node=` names another node, reads included (an unknown node is `404`). `spawn` does **not** fall back to `primary_node_id` yet: without forwarding that would refuse every spawn on the MBP, so the fallback comes with F3. `ownerRead` is declared but served locally until F3, because today's replica answers are useful (task output returns the synced state with empty output; `changes`/`diff` answer `400`).
- *Class calls that were not obvious.* `/ws/pty/{id}` is `node`, not `agent`: its id is a terminal id held in memory by the node that opened it (cat, login and canvas terminals alike), so F4 forwards it with `?node=`. `GET /agents/{id}/context` is `ownerRead` (it reads the account home on the cat's node). Issue sync (`GET/PUT …/issue-sync`, `run`) is `node` because `issue_sync` is a node-local table today; it moves to `shared` with sync-node-local slice 3. `GET /usage`, `/usage/suggestions` and `GET /secrets/{id}/access` are `node` (`account_usage`, `balance.config` and `vault_access` do not sync). Accounts (`provider_account`) and MCP servers are `shared`; an account's login status and `POST /accounts/{id}/status` (`account_node`) are `node`. `PUT /settings/mesh` is `local` (its `mesh.accept_v1` decides which peer signatures the node accepts, so a mesh request must never change it); `GET /settings/mesh` is `node`, as derived. `GET /nodes` and `PATCH /nodes/{id}` are `local` (this node's view of and names for its peers). `POST /projects/{id}/sync` is `node` (it refreshes this node's repo replica). `snapshot-exclude` is `node` because its key does not sync, which may be worth revisiting (a worker's snapshot exclusions probably should follow the project).
- *`owner_offline`/`reason`* are in the 409 body (omitted when empty) but nothing sets them yet: F1 never tries to reach the owner. F2 fills them from `mesh.Client` (and adds `since`).

Docs per slice: api.md (the routes and their behaviour; the contract is generated), data-model.md (new tables, generated sections by `gendocs`), sync.md (status line), auth.md (X, R1, R5), architecture.md (status of the Node mesh section), the storyboard (F5). Roadmap and features boxes as each lands.

## Decisions (user, 2027-01-01)

The user accepted all six recommendations that this note put to them. They are decided; the rejected alternatives are kept for the record.

1. **Pair once, join the mesh: yes.** A node paired with any one node gets the others introduced: their keys, vouched for by the node you paired with, and their addresses (R5). This comes with **mesh-wide revocation**: removing a node anywhere revokes it everywhere, through an add-only synced row. It changes sync.md decision 8 (no auto-discovery) for paired meshes. *Rejected*: pairing every pair by hand, which would mean pairing the MBP with Altair before Altair can relay for it.
2. **A forwarded user may do everything the local user can do on the owner**, through the `node` class (node settings, storage, account logins and shutdown; shutdown and account logins with a confirm dialog that names the node). The exception is the `local` class, which hands out credentials (pairing key, node credentials), changes pairings, or changes how the node is reached (primary node, mesh addresses). `request_deploy` stays user-confirmed at the owner, so a forwarded call can never skip the restart coordinator's question. *Rejected*: a narrower "remote user" role, at the cost of "manage everything from anywhere".
3. **A UI without a local node (Android, a borrowed laptop)** connects to an exposed node's external listener with **per-device tokens**: issued from a trusted session, listed and revocable in Settings, never the local token or the pairing key over the internet. traefik forward-auth / OIDC (Authentik) is an optional extra layer on that UI path only, never in front of `/mesh/*` (see [exposure](#7-exposure-and-listeners)). It is built with the Android work, not now. *Rejected*: Android running its own node, which is heavier (background limits) and gives it a full node identity.
4. **One relay hop in v1.** Every topology named so far needs at most one (MBP offsite → Altair → deneb on the LAN, or deneb exposed and reached directly). Multi-hop, with its route loops and hop limits, is added when a real topology needs it.
5. **Expose deneb and Altair**, both through `--external-listen` behind traefik with TLS: deneb because it runs 24/7 and the cats live there, Altair because it already runs traefik. **The MBP is never exposed** and uses reverse links. *Rejected*: exposing only Altair, which would put a relay hop in front of every cat action from offsite.
6. **Retiring the direct-to-primary path.** The direct path and `GET /nodes/{id}/credential` stay until F5 is installed on the user's app, and are removed one release later. From F5 on, the app talks only to its local node. `primary_node_id` stays as the "home node": the default for new cats and the first choice for a UI without a local node. *Rejected*: keeping the direct path as a second way in, which would keep the pairing key in the app and two code paths for every failure.
