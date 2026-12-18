# Backend → frontend: node keys and sealed secrets (stage 4b)

Contract: `docs/api.md` (node keys, `/mesh/secrets`, sync status). No frontend change is required to keep working; these make it usable:

- **Pairing:** `GET /nodes` and `GET /sync/status` peers carry `fingerprint` (show it after pairing so users can compare out of band).
- **`409 key_changed`** from `POST /nodes`, and `key_changed: true` on a node/peer: show "identity changed, sync refused"; fix = remove the node and re-pair.
- **Secrets pending:** show "secrets pending: owner offline" when `/sync/status.secrets_missing > 0` or a peer's `secrets.deferred > 0` (the secret reaches this node only while a node holding it is online).
- **Unpair warning:** on Nodes → Remove, warn that the removed node keeps secrets it already received; rotate tokens and remove the node on every node.
- `peer.registered=false` for a while after pairing is normal (next poll).
