package vault

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// Masking: vault values (>= minRedactLen) are replaced with ‹secret:NAME›. The Masker is the primitive; the node's
// outbound sink (core/outbound.go) is what applies it to every path that stores, publishes or posts text.

const (
	minRedactLen = 8 // shorter values are not redacted (too many false hits)
	secretToken  = "‹secret:%s›"
)

// secret is one delivered secret (value in memory only).
type secret struct{ Name, Value string }

func tokenFor(name string) []byte { return []byte(strings.Replace(secretToken, "%s", name, 1)) }

// Masker replaces a fixed set of vault values. A nil *Masker masks nothing (no values to mask), so every method is
// nil-safe.
type Masker struct {
	vals []secret // longest first
}

func newMasker(vs []secret) *Masker {
	var vals []secret
	for _, v := range vs {
		if len(v.Value) >= minRedactLen {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return nil
	}
	sort.Slice(vals, func(i, j int) bool { return len(vals[i].Value) > len(vals[j].Value) })
	return &Masker{vals: vals}
}

// Empty: nothing to mask.
func (k *Masker) Empty() bool { return k == nil }

func (k *Masker) replace(s []byte) []byte {
	for _, v := range k.vals {
		s = bytes.ReplaceAll(s, []byte(v.Value), tokenFor(v.Name))
	}
	return s
}

// Bytes masks one self-contained chunk (no held-back tail). The input is not modified.
func (k *Masker) Bytes(b []byte) []byte {
	if k == nil {
		return b
	}
	return k.replace(append([]byte(nil), b...))
}

// String masks one self-contained text.
func (k *Masker) String(s string) string {
	if k == nil {
		return s
	}
	return string(k.replace([]byte(s)))
}

// JSON masks the JSON form of a value (raw and JSON-escaped values).
func (k *Masker) JSON(raw []byte) []byte {
	if k == nil {
		return raw
	}
	out := raw
	for _, v := range k.vals {
		tok := tokenFor(v.Name)
		esc, _ := json.Marshal(v.Value)
		esc = bytes.Trim(esc, `"`)
		out = bytes.ReplaceAll(out, esc, tok)
		out = bytes.ReplaceAll(out, []byte(v.Value), tok)
	}
	return out
}

// Stream returns a masker for a chunked stream (nil when there is nothing to mask; Stream methods are nil-safe).
func (k *Masker) Stream() *Stream {
	if k == nil {
		return nil
	}
	return &Stream{k: k}
}

// Stream masks a stream of chunks. A tail that could be the start of a value is held back until more arrives (or
// Final is set), so a value split across chunks is still recognised once it forms in the assembled stream.
type Stream struct {
	k     *Masker
	carry []byte
	final bool
}

// Push masks a streamed chunk.
func (r *Stream) Push(b []byte) []byte {
	if r == nil {
		return b
	}
	buf := append(r.carry, b...)
	r.carry = nil
	buf = r.k.replace(append([]byte(nil), buf...))
	if r.final {
		return buf
	}
	hold := 0
	for _, v := range r.k.vals {
		val := []byte(v.Value)
		for n := min(len(val)-1, len(buf)); n > hold; n-- {
			if bytes.HasSuffix(buf, val[:n]) {
				hold = n
				break
			}
		}
	}
	if hold > 0 {
		r.carry = append([]byte(nil), buf[len(buf)-hold:]...)
		buf = buf[:len(buf)-hold]
	}
	return buf
}

// Final marks the end of the stream: the next Push returns everything held back.
func (r *Stream) Final() {
	if r != nil {
		r.final = true
	}
}

// Reset drops a held-back tail.
func (r *Stream) Reset() {
	if r != nil {
		r.carry = nil
	}
}
