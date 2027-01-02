package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Mesh slice F2 (docs/design/mesh-one-workspace.md §4, the F2 row of the slice table): an agent-class write on a
// replica is forwarded to the owner over a signed v2 POST /mesh/forward, idempotently on (entry node, key), and
// fails closed.

// withHeaders sends a request with extra headers to e's API and returns status, headers and body.
func (e *env) withHeaders(method, path string, body any, hdr map[string]string) (int, http.Header, []byte) {
	e.t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.url+"/api/v1"+path, rd)
	req.Header.Set("Authorization", "Bearer "+e.tok)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, b
}

// meshForward sends a hand-made forward envelope from e to o, signed by e's node key (what a misbehaving or
// compromised entry node could send). key is the Idempotency-Key header ("" = the envelope's id).
func (e *env) meshForward(o *env, envelope map[string]any, key string) (int, string) {
	e.t.Helper()
	if key == "" {
		key, _ = envelope["id"].(string)
	}
	b, _ := json.Marshal(envelope)
	req, _ := http.NewRequest("POST", core.ForwardPath, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	resp, err := e.m.Mesh.Do(context.Background(), o.m.NodeID, req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// envelopeFor builds a forward envelope from e for a request on o's API.
func envelopeFor(from *env, callerKind, method, path string, body any) map[string]any {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	return map[string]any{
		"id":     store.NewID(),
		"caller": map[string]any{"kind": callerKind, "subject": "", "entry_node": from.m.NodeID},
		"request": map[string]any{"method": method, "path": path, "query": "", "headers": map[string]string{"Content-Type": "application/json"},
			"body": base64.StdEncoding.EncodeToString(raw)},
		"attachments": []string{}, "owner_epoch": 0,
	}
}

// forwardWorld: on A a Purrvisor (Boss, for a work queue) and a cat of the user's (Kid: its Hairballs reach the
// feed) with an assignment that needs a human sign-off; B has synced both.
func forwardWorld(t *testing.T, a, b *env) (pv, kid store.Agent) {
	t.Helper()
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	a.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	a.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Boss", "project_ids": []string{proj.ID}, "account_id": acc.ID}, &pv)
	a.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Kid", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi",
		"assignment": map[string]any{"kind": "general", "goal": "the report", "requirements": []map[string]any{{"id": "sign", "type": "human_signoff", "label": "Sign-off"}}}}, &kid)
	a.waitSettled(kid.ID)
	a.waitSettled(pv.ID)
	if st := b.syncRun(); len(st.Parked) != 0 || st.Peers[0].Ops.Error != "" {
		t.Fatalf("sync status on B: %+v", st)
	}
	return pv, kid
}

// From B on A's cats: a message (the Fake turn runs on A), a Hairball answer, a work item and an assignment sign-off
// get the answer A itself gives, run on A only, and reach B through sync right after (the owner's nudge).
func TestForwardedWritesRunOnTheOwner(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	pv, kid := forwardWorld(t, a, b)

	// a message: B answers what A answers ({ok}), the turn runs on A, the transcript follows on B
	var ok map[string]any
	b.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "say forwarded hello"}, &ok)
	if ok["ok"] != true {
		t.Fatalf("message through B: %v", ok)
	}
	a.waitTranscript(kid.ID, "forwarded hello")
	a.waitSettled(kid.ID)
	b.waitOn("the message on B", func() bool { return strings.Contains(b.transcript(kid.ID), "say forwarded hello") })
	if n := b.count(`SELECT COUNT(*) FROM oplog WHERE origin=? AND tbl<>'project_replica'`, b.m.NodeID); n != 0 {
		t.Fatalf("B applied the write itself (%d own ops)", n)
	}

	// a Hairball: asked on A, answered through B
	b.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool ask_user {"question":"Proceed with plan B?","options":["Yes","No"]}`}, nil)
	var feed []store.FeedItem
	a.waitOn("the Hairball on A", func() bool {
		a.must("GET", "/feed?state=open", nil, &feed)
		return len(feed) == 1
	})
	b.waitOn("the Hairball on B", func() bool {
		b.must("GET", "/feed?state=open", nil, &feed)
		return len(feed) == 1
	})
	var answered store.FeedItem
	b.must("POST", "/feed/"+feed[0].ID+"/answer", map[string]string{"answer": "Yes"}, &answered)
	onA := feedItem(a, feed[0].ID)
	if answered.ID != feed[0].ID || answered.State != onA.State || onA.State != "answered" || onA.Answer != "Yes" {
		t.Fatalf("answer through B: %+v, on A: %+v", answered, onA)
	}
	a.waitTranscript(kid.ID, "User answered")
	b.waitOn("the answer on B", func() bool {
		f := feedItem(b, feed[0].ID)
		return f.State == "answered" && f.Answer == "Yes"
	})

	// a work item on the Purrvisor's queue: B's answer is A's row
	var w store.WorkItem
	b.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "say job from B", "mode": "later"}, &w)
	got, err := a.m.DB.GetWorkItem(context.Background(), w.ID)
	if err != nil || got.Text != "say job from B" || got.AgentID != pv.ID || got.State != w.State {
		t.Fatalf("work item through B: %+v, on A: %+v %v", w, got, err)
	}
	b.waitOn("the work item on B", func() bool { _, err := b.m.DB.GetWorkItem(context.Background(), w.ID); return err == nil })

	// an assignment: the kitten reports (a message through B), the user signs off through B
	a.waitSettled(kid.ID)
	b.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"the report is ready"}`}, nil)
	verification := func(e *env) core.Verification {
		var v core.Verification
		e.must("GET", "/agents/"+kid.ID+"/verification", nil, &v)
		return v
	}
	a.waitOn("submission 1 on A", func() bool { return verification(a).Completion.Submission == 1 })
	b.waitOn("submission 1 on B", func() bool { return verification(b).Completion.Submission == 1 })
	aid := verification(b).AssignmentID
	var signed core.ReviewResult
	b.must("POST", "/agents/"+kid.ID+"/assignments/"+aid+"/signoff", map[string]any{"submission": 1, "requirement": "sign", "decision": "approve"}, &signed)
	if !signed.Changed || signed.Submission != 1 {
		t.Fatalf("sign-off through B: %+v", signed)
	}
	if c := verification(a).Completion; c.State != "satisfied" {
		t.Fatalf("the assignment on A after the sign-off: %+v", c)
	}
	b.waitOn("the sign-off on B", func() bool { return verification(b).Completion.State == "satisfied" })

	// every one of them is on record at the owner, as the local user of B
	if n := a.count(`SELECT COUNT(*) FROM forward_request WHERE from_node=? AND caller_kind='local' AND status=200`, b.m.NodeID); n != 6 {
		t.Fatalf("forward_request rows on A: %d", n)
	}
	if n := b.count(`SELECT COUNT(*) FROM forward_request`); n != 0 {
		t.Fatalf("forward_request rows on B: %d", n)
	}
}

// The same Idempotency-Key twice from one entry node is one write (the second answer is replayed); the same key from
// two entry nodes is two writes; reusing a key for another body is refused; an answer over 64 KiB is replayed as its
// status alone.
func TestForwardIdempotency(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 3)
	a, b, c := ns[0], ns[1], ns[2]
	pv, _ := forwardWorld(t, a, b)
	c.syncRun()
	path := "/agents/" + pv.ID + "/work"
	job := map[string]any{"text": "say exactly once", "mode": "later"}
	items := func(text string) int { return a.count(`SELECT COUNT(*) FROM work_item WHERE text=?`, text) }

	key := store.NewID()
	code1, h1, body1 := b.withHeaders("POST", path, job, map[string]string{"Idempotency-Key": key})
	code2, h2, body2 := b.withHeaders("POST", path, job, map[string]string{"Idempotency-Key": key})
	if code1 != 200 || code2 != 200 || !bytes.Equal(body1, body2) || h1.Get("Meowstro-Replayed") != "" || h2.Get("Meowstro-Replayed") != "1" {
		t.Fatalf("the same key twice: %d %q %s / %d %q %s", code1, h1.Get("Meowstro-Replayed"), body1, code2, h2.Get("Meowstro-Replayed"), body2)
	}
	if n := items("say exactly once"); n != 1 {
		t.Fatalf("%d work items for one key", n)
	}
	// the same key for a different request is refused, and applies nothing
	if code, _, body := b.withHeaders("POST", path, map[string]any{"text": "say something else", "mode": "later"}, map[string]string{"Idempotency-Key": key}); code != 409 || errCode(string(body)) != "conflict" {
		t.Fatalf("a reused key: %d %s", code, body)
	}
	if items("say something else") != 0 {
		t.Fatal("a reused key applied its request")
	}
	// the same key from another entry node is another request: the key is (from_node, id)
	if code, h, _ := c.withHeaders("POST", path, job, map[string]string{"Idempotency-Key": key}); code != 200 || h.Get("Meowstro-Replayed") != "" {
		t.Fatalf("the same key from C: %d %q", code, h.Get("Meowstro-Replayed"))
	}
	if n := items("say exactly once"); n != 2 {
		t.Fatalf("%d work items for one key from two entry nodes", n)
	}
	if n := a.count(`SELECT COUNT(*) FROM forward_request WHERE id=?`, key); n != 2 {
		t.Fatalf("forward_request rows for the key: %d", n)
	}
	// a malformed key never reaches the owner
	if code, _, _ := b.withHeaders("POST", path, job, map[string]string{"Idempotency-Key": "not a key!"}); code != 400 {
		t.Fatalf("a malformed key: %d", code)
	}

	// an answer over 64 KiB: the first call gets it all, a replay the status alone
	big := strings.Repeat("x", core.ForwardMaxStored+1024)
	bigKey := store.NewID()
	code, h, body := b.withHeaders("POST", path, map[string]any{"text": big, "mode": "later"}, map[string]string{"Idempotency-Key": bigKey})
	var w store.WorkItem
	if code != 200 || json.Unmarshal(body, &w) != nil || w.Text != big || h.Get("Content-Type") != "application/json" {
		t.Fatalf("the big write: %d %d bytes", code, len(body))
	}
	code, h, body = b.withHeaders("POST", path, map[string]any{"text": big, "mode": "later"}, map[string]string{"Idempotency-Key": bigKey})
	if code != 200 || len(body) != 0 || h.Get("Meowstro-Replayed") != "1" {
		t.Fatalf("the big replay: %d %q, %d bytes", code, h.Get("Meowstro-Replayed"), len(body))
	}
	if n := items(big); n != 1 {
		t.Fatalf("%d big work items", n)
	}
}

// An owner out of reach: 409 replica, owner_offline with the reason and since, nothing applied and nothing queued.
// An owner that removed the entry node: reason revoked. An owner too old to take forwards: reason unsupported.
func TestForwardOwnerOfflineFailsClosed(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 2)
	a, b := ns[0], ns[1]
	pv, kid := forwardWorld(t, a, b)
	before := a.count(`SELECT COUNT(*) FROM message`)

	b.block(a)
	code, er := b.code("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "say while blocked"})
	if code != 409 || er.Error.Code != "replica" || er.Error.OwnerNode != a.m.NodeID || !er.Error.OwnerOffline || er.Error.Reason != "no_route" || er.Error.Since == 0 {
		t.Fatalf("a message with the owner blocked: %d %+v", code, er)
	}
	if code, er := b.code("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "say blocked job"}); code != 409 || !er.Error.OwnerOffline {
		t.Fatalf("a work item with the owner blocked: %d %+v", code, er)
	}
	b.unblock(a)
	a.waitSettled(kid.ID)
	if a.count(`SELECT COUNT(*) FROM message`) != before || a.count(`SELECT COUNT(*) FROM work_item WHERE text='say blocked job'`) != 0 ||
		a.count(`SELECT COUNT(*) FROM forward_request`) != 0 {
		t.Fatal("a refused forward was applied on the owner")
	}
	if n := b.count(`SELECT COUNT(*) FROM oplog WHERE origin=? AND tbl<>'project_replica'`, b.m.NodeID); n != 0 {
		t.Fatalf("B applied or queued the refused writes (%d own ops)", n)
	}

	// A removes B: B's signature is refused there, nothing runs
	a.must("DELETE", "/nodes/"+b.m.NodeID, nil, nil)
	if code, er := b.code("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "say after removal"}); code != 409 || !er.Error.OwnerOffline || er.Error.Reason != "revoked" {
		t.Fatalf("a message to an owner that removed B: %d %+v", code, er)
	}
	if a.count(`SELECT COUNT(*) FROM message WHERE content LIKE '%after removal%'`) != 0 {
		t.Fatal("a node the owner removed got a write through")
	}
}

// A node from before F2 (capabilities.mesh < 3) has no /mesh/forward: the write is refused with reason unsupported.
func TestForwardToAnOldOwnerIsRefused(t *testing.T) {
	t.Parallel()
	old := newEnvOpts(t, envOpts{meshLegacyV1: true})
	b := newEnv(t)
	pairAll(old, b)
	var acc store.Account
	old.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	old.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	cat := old.spawnCat(proj.ID, acc.ID, "Oldie", "say hi")
	b.syncRun()
	code, er := b.code("POST", "/agents/"+cat.ID+"/messages", map[string]string{"text": "say to the old node"})
	if code != 409 || er.Error.Code != "replica" || er.Error.OwnerOffline || er.Error.Reason != "unsupported" {
		t.Fatalf("a write for a node without forwarding: %d %+v", code, er)
	}
}

// The owner trusts only what it checks itself: a pairing-key caller stays a pairing caller (no user rights by
// forwarding), the entry node must be the signer, only agent-class writes to clean /api/v1 paths run, and local,
// node-class and peer routes are never reached through a forward.
func TestForwardCallerMappingFailsClosed(t *testing.T) {
	t.Parallel()
	const pk = "pairing-key-of-b-pairing-key-of-b-0123"
	a := newEnv(t)
	b := newEnvAuth(t, auth.Config{PairingKey: pk})
	pairAll(a, b)
	pv, _ := forwardWorld(t, a, b)

	// a pairing-key caller at B: its write is forwarded as a pairing caller and recorded as one
	pair := *b
	pair.tok = pk
	var w store.WorkItem
	pair.must("POST", "/agents/"+pv.ID+"/work", map[string]any{"text": "say from a paired peer", "mode": "later"}, &w)
	if n := a.count(`SELECT COUNT(*) FROM forward_request WHERE caller_kind='pairing' AND status=200`); n != 1 {
		t.Fatalf("pairing forwards on A: %d", n)
	}
	// ... and the user-only routes stay closed to it on B (they are never forwarded)
	if code, _ := pair.code("GET", "/pairing", nil); code != 403 {
		t.Fatalf("GET /pairing with the pairing key: %d", code)
	}

	// hand-made envelopes, signed by B: every one is refused and changes nothing on A
	var pBefore struct{ Key string }
	a.must("GET", "/pairing", nil, &pBefore)
	cases := []struct {
		what   string
		env    map[string]any
		status int
	}{
		{"shutdown as a pairing caller", envelopeFor(b, "pairing", "POST", "/api/v1/admin/shutdown", map[string]any{}), 403},
		{"shutdown as the user (node class: not forwarded in F2)", envelopeFor(b, "local", "POST", "/api/v1/admin/shutdown", map[string]any{}), 403},
		{"rotate the pairing key as a pairing caller", envelopeFor(b, "pairing", "POST", "/api/v1/pairing/rotate", nil), 403},
		{"rotate the pairing key as the user (local class)", envelopeFor(b, "local", "POST", "/api/v1/pairing/rotate", nil), 403},
		{"remove a node (local class)", envelopeFor(b, "local", "DELETE", "/api/v1/nodes/"+b.m.NodeID, nil), 403},
		{"read a credential (reads are not forwarded)", envelopeFor(b, "local", "GET", "/api/v1/nodes/"+b.m.NodeID+"/credential", nil), 403},
		{"a peer route", envelopeFor(b, "local", "POST", "/api/v1/mesh/nudge", map[string]any{"node_id": b.m.NodeID}), 403},
		{"a nested forward", envelopeFor(b, "local", "POST", "/api/v1/mesh/forward", map[string]any{}), 403},
		{"a path with dot segments", envelopeFor(b, "local", "POST", "/api/v1/agents/"+pv.ID+"/../../pairing/rotate", nil), 400},
		{"a path outside the API", envelopeFor(b, "local", "POST", "/mcp/x", nil), 400},
		{"an unknown route", envelopeFor(b, "local", "POST", "/api/v1/no/such/route", nil), 404},
		{"a peer as the caller", envelopeFor(b, "peer", "POST", "/api/v1/agents/"+pv.ID+"/work", map[string]any{"text": "x"}), 403},
		{"an agent token as the caller (before M5)", envelopeFor(b, "agent", "POST", "/api/v1/agents/"+pv.ID+"/work", map[string]any{"text": "x"}), 403},
		{"no caller kind", envelopeFor(b, "", "POST", "/api/v1/agents/"+pv.ID+"/work", map[string]any{"text": "x"}), 403},
	}
	spoofed := envelopeFor(b, "local", "POST", "/api/v1/agents/"+pv.ID+"/work", map[string]any{"text": "say spoofed"})
	spoofed["caller"].(map[string]any)["entry_node"] = a.m.NodeID
	cases = append(cases, struct {
		what   string
		env    map[string]any
		status int
	}{"an entry node that is not the signer", spoofed, 403})
	for _, c := range cases {
		if code, body := b.meshForward(a, c.env, ""); code != c.status {
			t.Errorf("%s: %d %s", c.what, code, body)
		}
	}
	// the header and the envelope id must agree
	if code, body := b.meshForward(a, envelopeFor(b, "local", "POST", "/api/v1/agents/"+pv.ID+"/work", map[string]any{"text": "say mismatched"}), store.NewID()); code != 400 {
		t.Errorf("a mismatched Idempotency-Key: %d %s", code, body)
	}
	var pAfter struct{ Key string }
	a.must("GET", "/pairing", nil, &pAfter)
	if pAfter.Key != pBefore.Key {
		t.Fatal("a refused forward changed the pairing key")
	}
	if code, _ := a.code("GET", "/info", nil); code != 200 {
		t.Fatal("A stopped answering")
	}
	if a.count(`SELECT COUNT(*) FROM work_item WHERE text IN ('x','say spoofed','say mismatched')`) != 0 || a.count(`SELECT COUNT(*) FROM forward_request WHERE status<>200`) != 0 {
		t.Fatal("a refused forward left something behind")
	}
	// a well-formed envelope from B is taken, as the caller it names
	if code, body := b.meshForward(a, envelopeFor(b, "local", "POST", "/api/v1/agents/"+pv.ID+"/work", map[string]any{"text": "say by envelope", "mode": "later"}), ""); code != 200 || !strings.Contains(body, `"status":200`) {
		t.Fatalf("a valid envelope: %d %s", code, body)
	}
	// the pairing key itself never opens /mesh/forward
	code, _, _ := (&env{t: t, url: a.url, tok: pBefore.Key}).withHeaders("POST", "/mesh/forward", envelopeFor(b, "local", "POST", "/api/v1/agents/"+pv.ID+"/work", map[string]any{"text": "x"}), nil)
	if code != 403 && code != 401 {
		t.Fatalf("/mesh/forward with a pairing key: %d", code)
	}
}

// A cat that moved (here: A hands it to C, B's replica still says A): A answers not_owner naming C and the epoch, B
// pulls from C once and forwards there once. When the second node points elsewhere again, B stops with 409 replica.
func TestForwardNotOwnerFollowsOnce(t *testing.T) {
	t.Parallel()
	ns := startNodes(t, 3)
	a, b, c := ns[0], ns[1], ns[2]
	var acc store.Account
	a.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	a.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	cat := a.spawnCat(proj.ID, acc.ID, "Mover", "say hi")
	b.syncRun()
	c.syncRun()
	// the "move": A and C agree the cat runs on C now (epoch 1); B has not heard
	a.sql(`UPDATE agent SET node_id=?, epoch=1 WHERE id=?`, c.m.NodeID, cat.ID)
	c.sql(`UPDATE agent SET node_id=?, epoch=1 WHERE id=?`, c.m.NodeID, cat.ID)

	// asked directly, A names the new owner and its epoch
	code, body := b.meshForward(a, envelopeFor(b, "local", "PATCH", "/api/v1/agents/"+cat.ID, map[string]any{"name": "Direct"}), "")
	var no apiErr
	json.Unmarshal([]byte(body), &no)
	if code != 409 || no.Error.Code != "not_owner" || no.Error.OwnerNode != c.m.NodeID || no.Error.Epoch != 1 {
		t.Fatalf("not_owner from A: %d %s", code, body)
	}

	var got store.Agent
	b.must("PATCH", "/agents/"+cat.ID, map[string]any{"name": "Moved"}, &got)
	if got.Name != "Moved" || got.NodeID != c.m.NodeID {
		t.Fatalf("the write through B after the move: %+v", got)
	}
	if name := nameOf(c, cat.ID); name != "Moved" {
		t.Fatalf("on C: %q", name)
	}
	if name := nameOf(a, cat.ID); name != "Mover" {
		t.Fatalf("the old owner applied it: %q", name)
	}
	if a.count(`SELECT COUNT(*) FROM forward_request`) != 0 || c.count(`SELECT COUNT(*) FROM forward_request WHERE from_node=?`, b.m.NodeID) != 1 {
		t.Fatal("forward_request rows after the follow-up")
	}

	// C now points back to A (and A still to C): one follow-up only, then 409 replica naming the last answer
	c.sql(`UPDATE agent SET node_id=? WHERE id=?`, a.m.NodeID, cat.ID)
	code, er := b.code("PATCH", "/agents/"+cat.ID, map[string]any{"name": "Looped"})
	if code != 409 || er.Error.Code != "replica" || er.Error.OwnerNode != a.m.NodeID {
		t.Fatalf("a second not_owner: %d %+v", code, er)
	}
	if nameOf(a, cat.ID) == "Looped" || nameOf(c, cat.ID) == "Looped" {
		t.Fatal("the looped write was applied")
	}
}

// feedItem reads one item of e's feed (state "" when it has none with that id).
func feedItem(e *env, id string) store.FeedItem {
	var all []store.FeedItem
	e.must("GET", "/feed", nil, &all)
	for _, f := range all {
		if f.ID == id {
			return f
		}
	}
	return store.FeedItem{}
}

func nameOf(e *env, agentID string) string {
	var n string
	e.m.DB.QueryRowContext(context.Background(), `SELECT name FROM agent WHERE id=?`, agentID).Scan(&n)
	return n
}
