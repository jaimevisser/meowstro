// Package seal is the node identity and the envelope crypto of sync stage 4b (docs/sync.md). It only composes stdlib
// primitives: Ed25519 signatures, X25519 key agreement, HKDF-SHA256 and AES-256-GCM.
package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Public is what a node publishes about itself and what peers pin.
type Public struct {
	Ed  ed25519.PublicKey // signs calls and vouches for X
	X   []byte            // X25519 key secrets are sealed to
	Sig []byte            // Ed signature over Statement(node id, X)
}

// Identity is this node's private key material.
type Identity struct {
	ed ed25519.PrivateKey
	x  *ecdh.PrivateKey
}

// LoadIdentity reads the identity file (32-byte Ed25519 seed + 32-byte X25519 key, mode 0600) or creates it.
func LoadIdentity(path string) (*Identity, error) {
	if b, err := os.ReadFile(path); err == nil && len(b) == 64 {
		x, err := ecdh.X25519().NewPrivateKey(b[32:])
		if err != nil {
			return nil, err
		}
		return &Identity{ed: ed25519.NewKeyFromSeed(b[:32]), x: x}, nil
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	raw := append(priv.Seed(), x.Bytes()...)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return nil, err
	}
	return &Identity{ed: priv, x: x}, nil
}

// Statement is what the Ed25519 key signs to vouch for the seal key (binding it to the node id).
func Statement(nodeID string, x []byte) []byte {
	return append([]byte("meowstro-node-v1|"+nodeID+"|"), x...)
}

// Public returns the public half, signed for nodeID.
func (id *Identity) Public(nodeID string) Public {
	x := id.x.PublicKey().Bytes()
	return Public{Ed: id.ed.Public().(ed25519.PublicKey), X: x, Sig: ed25519.Sign(id.ed, Statement(nodeID, x))}
}

// Verify checks that the seal key is vouched for by the Ed25519 key for nodeID.
func (p Public) Verify(nodeID string) error {
	if len(p.Ed) != ed25519.PublicKeySize || len(p.X) != 32 {
		return errors.New("malformed node key")
	}
	if !ed25519.Verify(p.Ed, Statement(nodeID, p.X), p.Sig) {
		return errors.New("node key signature does not verify")
	}
	return nil
}

// Fingerprint is the short form users compare when pairing: 8 groups of 4 hex digits.
func Fingerprint(ed []byte) string {
	h := sha256.Sum256(ed)
	s := hex.EncodeToString(h[:16])
	var g []string
	for i := 0; i < len(s); i += 4 {
		g = append(g, s[i:i+4])
	}
	return strings.Join(g, " ")
}

// Sign signs msg with the node's Ed25519 key.
func (id *Identity) Sign(msg []byte) []byte { return ed25519.Sign(id.ed, msg) }

// ---------- envelopes ----------

// AD binds a ciphertext to the row it was sealed for, so it cannot be replayed onto another secret, recipient or version.
func AD(kind, owner, env, recipient string, version int64) []byte {
	return []byte(strings.Join([]string{"meowstro-seal-v1", kind, owner, env, recipient, strconv.FormatInt(version, 10)}, "|"))
}

func aead(shared, ephPub, recipPub []byte) (cipher.AEAD, error) {
	k, err := hkdf.Key(sha256.New, shared, append(append([]byte{}, ephPub...), recipPub...), "meowstro-seal-v1 key", 32)
	if err != nil {
		return nil, err
	}
	blk, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

// Seal encrypts plain so only the holder of the private key behind recipientX can open it: ephemeral X25519 +
// HKDF + AES-GCM. Output: ephemeral public key (32) | nonce | ciphertext.
func Seal(recipientX, ad, plain []byte) ([]byte, error) {
	rp, err := ecdh.X25519().NewPublicKey(recipientX)
	if err != nil {
		return nil, err
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := eph.ECDH(rp)
	if err != nil {
		return nil, err
	}
	g, err := aead(shared, eph.PublicKey().Bytes(), recipientX)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append(eph.PublicKey().Bytes(), nonce...)
	return g.Seal(out, nonce, plain, ad), nil
}

// Open decrypts a Seal output addressed to this identity.
func (id *Identity) Open(ad, blob []byte) ([]byte, error) {
	if len(blob) < 32+12+16 {
		return nil, errors.New("envelope too short")
	}
	ep, err := ecdh.X25519().NewPublicKey(blob[:32])
	if err != nil {
		return nil, err
	}
	shared, err := id.x.ECDH(ep)
	if err != nil {
		return nil, err
	}
	g, err := aead(shared, blob[:32], id.x.PublicKey().Bytes())
	if err != nil {
		return nil, err
	}
	n := g.NonceSize()
	return g.Open(nil, blob[32:32+n], blob[32+n:], ad)
}

// EnvelopeMsg is what the sender signs so a recipient knows who sealed it (the seal key alone is public).
func EnvelopeMsg(sender string, ad, ct []byte) []byte {
	h := sha256.Sum256(ct)
	return []byte(fmt.Sprintf("meowstro-envelope-v1|%s|%x|%x", sender, ad, h))
}

// CallMsg is the signed part of a node-to-node request, signature v1 (no target, no nonce; accepted from old peers
// only, see CallMsgV2).
func CallMsg(method, pathQuery string, body []byte, ts int64) []byte {
	h := sha256.Sum256(body)
	return []byte(fmt.Sprintf("meowstro-call-v1|%s|%s|%x|%d", method, pathQuery, h, ts))
}

// CallMsgV2 is the signed part of a node-to-node request, signature v2 (design/mesh-one-workspace.md §3): it binds
// the sender, the target node and a nonce, so a call is refused by any other node and cannot be replayed. A streamed
// body (Meowstro-Body: stream) is signed as an empty body.
func CallMsgV2(from, to, method, pathQuery string, body []byte, ts int64, nonce string) []byte {
	h := sha256.Sum256(body)
	return []byte(fmt.Sprintf("meowstro-call-v2|%s|%s|%s|%s|%x|%d|%s", from, to, method, pathQuery, h, ts, nonce))
}
