package auth

import (
	"net/http"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
)

// The replay set of signature v2 (design/mesh-one-workspace.md §3): every (node, nonce) is remembered for
// replayWindow. It is in memory only (empty after a restart, which the design accepts: every write that reaches
// /mesh/* is idempotent).
//
// The window must outlast every arrival at which the same signed ts still passes the skew check. A call first accepted
// at arrival a has ts in [a-maxSkew, a+maxSkew], and a replay at b passes the skew check only while b is in
// [ts-maxSkew, ts+maxSkew], so b-a <= 2*maxSkew. Both checks are inclusive at that edge, so the window is strictly
// longer: it is derived from maxSkew rather than written down, and cannot drift below it.
const (
	replayWindow     = 2*maxSkew + time.Minute
	replayMaxPerPeer = 100_000
)

// replaySet is bounded in time (entries expire replayWindow after they arrived, on the node clock) and in memory (at
// most max live entries per node). It fails closed: a node whose set is full of live entries gets its further calls
// refused (429) until the oldest expire, rather than losing replay protection.
type replaySet struct {
	clk    clock.Clock
	window time.Duration
	max    int

	mu    sync.Mutex
	peers map[string]*nonces
}

// nonces is one node's live nonces, in arrival order (a queue with a moving head).
type nonces struct {
	seen  map[string]bool
	order []nonceAt
	head  int
}

type nonceAt struct {
	nonce string
	at    time.Time
}

func newReplaySet(clk clock.Clock, window time.Duration, max int) *replaySet {
	return &replaySet{clk: clk, window: window, max: max, peers: map[string]*nonces{}}
}

// check records nonce for node, or refuses it when it was seen within the window (or the node's set is full).
func (s *replaySet) check(node, nonce string) *sigError {
	if s == nil {
		return refused("unauthorized", "no replay protection") // fail closed: SetPeers was never called
	}
	now := s.clk.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(now)
	p := s.peers[node]
	if p == nil {
		p = &nonces{seen: map[string]bool{}}
		s.peers[node] = p
	}
	if p.seen[nonce] {
		return refused("replayed", "this signed call was already received")
	}
	if len(p.seen) >= s.max {
		return &sigError{http.StatusTooManyRequests, "replay_capacity", "too many signed calls from this node in the replay window"}
	}
	p.seen[nonce] = true
	p.order = append(p.order, nonceAt{nonce, now})
	return nil
}

// expire drops every entry older than the window, and forgets nodes with none left.
func (s *replaySet) expire(now time.Time) {
	for id, p := range s.peers {
		for p.head < len(p.order) && now.Sub(p.order[p.head].at) >= s.window {
			delete(p.seen, p.order[p.head].nonce)
			p.order[p.head] = nonceAt{}
			p.head++
		}
		if p.head == len(p.order) {
			delete(s.peers, id)
			continue
		}
		if p.head > len(p.order)/2 { // compact, so the queue's backing array stays within twice the live entries
			p.order = append([]nonceAt(nil), p.order[p.head:]...)
			p.head = 0
		}
	}
}

// size is the number of live entries for node (tests).
func (s *replaySet) size(node string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(s.clk.Now())
	if p := s.peers[node]; p != nil {
		return len(p.seen)
	}
	return 0
}
