package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestCatMessages(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "p1"}, &proj)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "name": "Whiskers", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": "tool spawn_agent {\"project\":\"p1\",\"task\":\"say working\",\"name\":\"Kid\",\"enabled_toys\":[\"request_review\"]}"}, &pv)
	var kids []store.Agent
	eventually(t, "kid spawned", func() bool { e.must("GET", "/agents?kind=agent", nil, &kids); return len(kids) == 1 })
	kid := kids[0]
	var msgs []store.Message
	eventually(t, "kid replied to its task", func() bool {
		e.must("GET", "/agents/"+kid.ID, nil, &kid)
		e.must("GET", "/agents/"+kid.ID+"/messages", nil, &msgs)
		return kid.Status == "idle" && len(msgs) >= 2
	})

	// the spawn task is a prompt from the Purrvisor, attributed in the kitten's chat
	if len(msgs) == 0 || msgs[0].From == nil || msgs[0].From.ID != pv.ID || msgs[0].From.Name != "Whiskers" || msgs[0].From.Kind != "purrvisor" || msgs[0].Role != "user" {
		t.Fatalf("first kitten message not from the Purrvisor: %+v", msgs)
	}
	var page catPage
	e.must("GET", "/agents/"+kid.ID+"/cat-messages", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Kind != "prompt" || page.Items[0].From.ID != pv.ID || page.Items[0].To.ID != kid.ID ||
		page.Items[0].Text != "say working" || page.Items[0].ChatMessageID != msgs[0].ID || page.HasMore {
		t.Fatalf("spawn record: %+v", page)
	}
	prompt := page.Items[0]

	// message_agent: default kind, answer with reply_to, note; an invalid kind is refused and leaves no record
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool message_agent {"agent":"Kid","text":"also do Y"}`}, nil)
	eventually(t, "second prompt recorded", func() bool { // the Purrvisor's turn runs async: keep the order of the records fixed
		e.must("GET", "/agents/"+kid.ID+"/cat-messages", nil, &page)
		return len(page.Items) == 2
	})
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": `tool ask_user {"question":"tabs or spaces?","body":"details"}`}, nil)
	var q store.CatMessage
	eventually(t, "question", func() bool {
		e.must("GET", "/agents/"+pv.ID+"/cat-messages?kind=question", nil, &page)
		if len(page.Items) == 1 {
			q = page.Items[0]
		}
		return len(page.Items) == 1
	})
	if q.From.ID != kid.ID || q.To.ID != pv.ID || !strings.Contains(q.Text, "tabs or spaces?") || strings.Contains(q.Text, "Answer with message_agent") {
		t.Fatalf("question %+v", q)
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool message_agent {"agent":"Kid","text":"spaces","kind":"answer","reply_to":%q}
tool message_agent {"agent":"Kid","text":"fyi","kind":"note"}
tool message_agent {"agent":"Kid","text":"bad","kind":"shout"}`, q.ID)}, nil)
	eventually(t, "answer and note", func() bool {
		e.must("GET", "/agents/"+kid.ID+"/cat-messages?with="+pv.ID+"&limit=200", nil, &page)
		return len(page.Items) == 5 // prompt, default prompt, question, answer, note
	})
	time.Sleep(200 * time.Millisecond)
	e.must("GET", "/agents/"+kid.ID+"/cat-messages", nil, &page)
	if len(page.Items) != 5 || page.Items[0].Kind != "note" || page.Items[1].Kind != "answer" || page.Items[1].ReplyTo != q.ID || page.Items[2].Kind != "question" ||
		page.Items[3].Kind != "prompt" || page.Items[3].Text != "also do Y" || page.Items[4].ID != prompt.ID {
		t.Fatalf("records (newest first): %+v", page.Items)
	}
	// the kitten's chat shows the sender and keeps the model-facing "Message from" text
	e.must("GET", "/agents/"+kid.ID+"/messages", nil, &msgs)
	found := false
	for _, m := range msgs {
		if m.From != nil && m.From.ID == pv.ID && strings.Contains(string(m.Content), "Message from Whiskers: spaces") && m.Role == "user" {
			found = true
		}
	}
	if !found {
		t.Fatalf("answer not attributed in the kitten's chat: %+v", msgs)
	}

	// report_done and request_review
	e.must("POST", "/agents/"+kid.ID+"/messages", map[string]string{"text": "tool request_review {\"message\":\"look\"}\ntool report_done {\"summary\":\"all done\"}"}, nil)
	eventually(t, "review and report", func() bool {
		e.must("GET", "/agents/"+pv.ID+"/cat-messages?with="+kid.ID+"&limit=200", nil, &page)
		kinds := map[string]bool{}
		for _, it := range page.Items {
			kinds[it.Kind] = true
		}
		return kinds["review"] && kinds["report"]
	})
	e.must("GET", "/agents/"+pv.ID+"/cat-messages?kind=report", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Text != "all done" || page.Items[0].From.ID != kid.ID {
		t.Fatalf("report %+v", page.Items)
	}
	e.must("GET", "/agents/"+pv.ID+"/cat-messages?kind=review", nil, &page)
	if len(page.Items) != 1 || page.Items[0].Text != "look" {
		t.Fatalf("review %+v", page.Items)
	}

	// paging: before + has_more, and filters
	var all catPage
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?limit=200", nil, &all)
	if len(all.Items) != 7 {
		t.Fatalf("want 7 records, got %d", len(all.Items))
	}
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?limit=3", nil, &page)
	if len(page.Items) != 3 || !page.HasMore || page.Items[0].ID != all.Items[0].ID {
		t.Fatalf("page 1: %+v", page)
	}
	var page2 catPage
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?limit=3&before="+page.Items[2].ID, nil, &page2)
	if len(page2.Items) != 3 || !page2.HasMore || page2.Items[0].ID != all.Items[3].ID {
		t.Fatalf("page 2: %+v", page2)
	}
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?limit=3&before="+page2.Items[2].ID, nil, &page)
	if len(page.Items) != 1 || page.HasMore {
		t.Fatalf("last page: %+v", page)
	}
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?with=nobody", nil, &page)
	if len(page.Items) != 0 {
		t.Fatalf("with filter: %+v", page)
	}
	if code := e.do("GET", "/agents/nope/cat-messages", nil, nil); code != 404 {
		t.Fatalf("unknown agent: %d", code)
	}
	for _, q := range []string{"kind=bogus", "limit=0", "limit=201", "limit=x"} {
		if code := e.do("GET", "/agents/"+kid.ID+"/cat-messages?"+q, nil, nil); code != 400 {
			t.Fatalf("%s: %d", q, code)
		}
	}

	// cat_message.created events were published with the record as payload
	evs, _ := e.m.DB.ListEvents(context.Background(), 0, 1000)
	n := 0
	for _, ev := range evs {
		if ev.Type == "cat_message.created" {
			n++
			var cm store.CatMessage
			if err := json.Unmarshal(ev.Payload, &cm); err != nil || cm.ID == "" || cm.From.Name == "" || cm.Kind == "" {
				t.Fatalf("event payload %s", ev.Payload)
			}
		}
	}
	if n != 7 {
		t.Fatalf("want 7 cat_message.created events, got %d", n)
	}

	// an ended Purrvisor still resolves in from/CatRef
	e.must("DELETE", "/agents/"+pv.ID, nil, nil)
	e.must("GET", "/agents/"+kid.ID+"/cat-messages?limit=200", nil, &all)
	for _, it := range all.Items {
		for _, r := range []store.CatRef{it.From, it.To} {
			if r.Name == "" || r.AvatarSeed == "" || r.Kind == "" {
				t.Fatalf("unresolved ref %+v", it)
			}
		}
	}
	e.must("GET", "/agents/"+kid.ID+"/messages", nil, &msgs)
	if msgs[0].From == nil || msgs[0].From.Name != "Whiskers" {
		t.Fatalf("from after archive: %+v", msgs[0].From)
	}

	// an unsupervised agent talks to the feed, not to a cat
	var solo store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Solo", "project_id": proj.ID, "account_id": acc.ID, "task": "say hi"}, &solo)
	eventually(t, "solo idle", func() bool { e.must("GET", "/agents/"+solo.ID, nil, &solo); return solo.Status == "idle" })
	e.must("POST", "/agents/"+solo.ID+"/messages", map[string]string{"text": `tool report_done {"summary":"solo done"}`}, nil)
	eventually(t, "solo done", func() bool { e.must("GET", "/agents/"+solo.ID, nil, &solo); return solo.Status == "done" })
	e.must("GET", "/agents/"+solo.ID+"/cat-messages", nil, &page)
	if len(page.Items) != 0 {
		t.Fatalf("unsupervised report_done made cat messages: %+v", page.Items)
	}
	var purrs []store.FeedItem
	e.must("GET", "/feed?kind=purr", nil, &purrs)
	if len(purrs) == 0 {
		t.Fatal("unsupervised report_done lost its purr")
	}
}

func TestDirectMessaging(t *testing.T) {
	slowTest(t)
	t.Parallel()
	clk := clock.NewFake(time.Now()) // the rate window runs on the node clock
	c := newCatsClock(t, clk, "Ann", "Bob", "Eve")
	ann, bob, eve := c.kids["Ann"], c.kids["Bob"], c.kids["Eve"]

	// siblings: record, attribution, supervisor copy (API only, not in the Purrvisor's transcript)
	c.must("POST", "/agents/"+ann.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Bob","text":"hello peer"}`}, nil)
	eventually(t, "sibling message", func() bool { return len(c.catMessages(bob.ID, "kind=note").Items) == 1 })
	m := c.catMessages(bob.ID, "kind=note").Items[0]
	if m.From.ID != ann.ID || m.To.ID != bob.ID || m.Text != "hello peer" || len(m.CC) != 1 || m.CC[0].ID != c.pv.ID || m.ChatMessageID == "" {
		t.Fatalf("sibling record %+v", m)
	}
	var msgs []store.Message
	c.must("GET", "/agents/"+bob.ID+"/messages", nil, &msgs)
	attributed := false
	for _, x := range msgs {
		if x.From != nil && x.From.ID == ann.ID && strings.Contains(string(x.Content), "Message from Ann: hello peer") &&
			strings.Contains(string(x.Content), "[message id: "+m.ID+"]") {
			attributed = true
		}
	}
	if !attributed {
		t.Fatalf("Bob's chat does not show Ann as sender: %+v", msgs)
	}
	if got := c.catMessages(c.pv.ID, "with="+ann.ID+"&kind=note").Items; len(got) != 1 || got[0].ID != m.ID {
		t.Fatalf("supervisor copy missing from its cat-messages: %+v", got)
	}
	if got := c.catMessages(c.pv.ID, "with="+bob.ID+"&kind=note").Items; len(got) != 1 {
		t.Fatalf("with filter must match either end: %+v", got)
	}
	if strings.Contains(c.transcript(c.pv.ID), "hello peer") {
		t.Fatal("supervisor copy leaked into the Purrvisor's transcript")
	}
	evs, _ := c.m.DB.ListEvents(context.Background(), 0, 1000)
	n := 0
	for _, ev := range evs {
		if ev.Type == "cat_message.created" && strings.Contains(string(ev.Payload), m.ID) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("cat_message.created published %d times", n)
	}

	// kitten to its own Purrvisor: no copy
	c.must("POST", "/agents/"+ann.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Whiskers","text":"hi boss"}`}, nil)
	eventually(t, "to purrvisor", func() bool { return len(c.catMessages(c.pv.ID, "with="+ann.ID+"&kind=note").Items) == 2 })
	if got := c.catMessages(ann.ID, "kind=note&limit=1").Items[0]; got.To.ID != c.pv.ID || len(got.CC) != 0 {
		t.Fatalf("hierarchy message %+v", got)
	}

	// refusals leave no record
	var solo store.Agent
	accs := []store.Account{}
	c.must("GET", "/accounts", nil, &accs)
	acc := accs[0]
	c.must("POST", "/agents", map[string]any{"name": "Solo", "project_id": c.proj2.ID, "account_id": acc.ID}, &solo)
	c.must("DELETE", "/agents/"+eve.ID, nil, nil)
	before := len(c.catMessages(ann.ID, "limit=200").Items)
	c.must("POST", "/agents/"+ann.ID+"/messages", map[string]string{"text": fmt.Sprintf(`tool send_message {"to":"Solo","text":"x"}
tool send_message {"to":"Ann","text":"x"}
tool send_message {"to":%q,"text":"x"}
tool send_message {"to":"Bob","text":"x","kind":"prompt"}
tool send_message {"to":"Bob","text":"x","kind":"shout"}
tool send_message {"to":"Nobody","text":"x"}`, eve.ID)}, nil)
	var tr string
	eventually(t, "refusals", func() bool {
		tr = c.transcript(ann.ID)
		return strings.Contains(tr, "unknown cat") && strings.Contains(tr, "kind must be")
	})
	for _, want := range []string{"ask your Purrvisor Whiskers to relay", "cannot message yourself", "Eve has ended", "only for your own children"} {
		if !strings.Contains(tr, want) {
			t.Fatalf("missing refusal %q in %s", want, tr)
		}
	}
	if after := len(c.catMessages(ann.ID, "limit=200").Items); after != before {
		t.Fatalf("refused sends left records: %d -> %d", before, after)
	}

	// find_cats and whoami.relations
	c.must("POST", "/agents/"+ann.ID+"/messages", map[string]string{"text": "tool find_cats {}\ntool whoami {}"}, nil)
	unesc := func(s string) string { return strings.NewReplacer(`\"`, `"`, `\n`, "\n").Replace(s) }
	eventually(t, "find_cats", func() bool { return strings.Contains(unesc(c.transcript(ann.ID)), `"permissions"`) })
	tr = unesc(c.transcript(ann.ID))
	for _, want := range []string{`"relation":"sibling"`, `"relation":"parent"`, `"relation":"other"`, `"can_message":true`, `"can_message":false`, `"siblings"`, `"parent"`} {
		if !strings.Contains(tr, want) {
			t.Fatalf("find_cats/whoami output lacks %s", want)
		}
	}

	// rate cap: CatRateLimit messages per sender per minute on the node clock, the rest is refused without a record.
	// Bob has sent nothing yet; all but one of his allowance is written straight to the store (stamped from the fake
	// clock), so his turn makes two MCP calls instead of a dozen: under load a dozen serial calls outlast the wait.
	// The fake clock does not move, so no message ages out of the window however slow the test is.
	sentBy := func(id string) int {
		n := 0
		for _, it := range c.catMessages(id, "limit=200").Items {
			if it.From.ID == id {
				n++
			}
		}
		return n
	}
	if n := sentBy(bob.ID); n != 0 {
		t.Fatalf("Bob sent %d messages before the rate cap check", n)
	}
	for i := 0; i < core.CatRateLimit-1; i++ {
		if _, err := c.m.DB.AddCatMessage(context.Background(), store.CatMessage{From: store.CatRef{ID: bob.ID}, To: store.CatRef{ID: ann.ID}, Kind: "note", Text: fmt.Sprintf("spam %d", i), CreatedAt: clk.Now().UnixMilli()}); err != nil {
			t.Fatal(err)
		}
	}
	c.must("POST", "/agents/"+bob.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Ann","text":"last one"}
tool send_message {"to":"Ann","text":"one too many"}`}, nil)
	// the refusal is the turn's last call, and the first call wrote its record before returning
	c.waitTranscript(bob.ID, "slow down")
	if tr := c.transcript(bob.ID); strings.Count(tr, "slow down") != 1 || strings.Count(tr, `\"status\":\"sent\"`) != 1 {
		t.Fatalf("want one send and one refusal:\n%s", tr)
	}
	if n := sentBy(bob.ID); n != core.CatRateLimit {
		t.Fatalf("Bob has %d records, want exactly the cap %d", n, core.CatRateLimit)
	}

	// the window rolls with the clock: a message exactly CatRateWindow old still counts, one ms older no longer does
	clk.Advance(time.Duration(core.CatRateWindow) * time.Millisecond)
	c.must("POST", "/agents/"+bob.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Ann","text":"still counted"}`}, nil)
	eventually(t, "second refusal", func() bool { return strings.Count(c.transcript(bob.ID), "slow down") == 2 })
	clk.Advance(time.Millisecond)
	c.must("POST", "/agents/"+bob.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Ann","text":"window rolled"}`}, nil)
	eventually(t, "sent after the window", func() bool { return strings.Count(c.transcript(bob.ID), `\"status\":\"sent\"`) == 2 })
	if n := sentBy(bob.ID); n != core.CatRateLimit+1 {
		t.Fatalf("Bob has %d records, want %d", n, core.CatRateLimit+1)
	}
}

// testLoopLimit is the loop limit of the nodes of the loop-guard tests: a short chain is quick under a loaded suite.
const testLoopLimit = 4

func TestLoopGuard(t *testing.T) {
	slowTest(t)
	t.Parallel()
	c := newCatsLoop(t, testLoopLimit, "Cy", "Dot")
	cy, dot := c.kids["Cy"], c.kids["Dot"]
	pair := func() store.CatPair { p, _ := c.m.DB.GetCatPair(context.Background(), cy.ID, dot.ID); return p }
	steps := make([][2]string, testLoopLimit)
	for i := range steps {
		if i%2 == 0 {
			steps[i] = [2]string{"Cy", "Dot"}
		} else {
			steps[i] = [2]string{"Dot", "Cy"}
		}
	}
	c.must("POST", "/agents/"+cy.ID+"/messages", map[string]string{"text": chainTool(steps)}, nil)
	eventually(t, "pair paused", func() bool { return pair().Paused })
	p := pair()
	if p.Count != testLoopLimit || p.FeedID == "" {
		t.Fatalf("pair %+v", p)
	}
	var open []store.FeedItem
	c.must("GET", "/feed?state=open", nil, &open)
	var loops []store.FeedItem
	for _, f := range open {
		if strings.Contains(f.Title, "look stuck in a loop") {
			loops = append(loops, f)
		}
	}
	if len(loops) != 1 || loops[0].ID != p.FeedID || loops[0].Kind != "question" || !strings.Contains(string(loops[0].Options), "Let them continue") ||
		!strings.Contains(string(loops[0].Options), "Keep paused") || !strings.Contains(loops[0].Body, "hop") {
		t.Fatalf("loop hairball: %+v", loops)
	}
	// the pause is recorded before the supervisor's poke is delivered, so wait for it
	eventually(t, "supervisor poked", func() bool { return strings.Contains(c.transcript(c.pv.ID), "look stuck in a loop") })

	// further sends are refused, and no second Hairball appears
	c.must("POST", "/agents/"+cy.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Dot","text":"again"}`}, nil)
	eventually(t, "refused", func() bool { return strings.Contains(c.transcript(cy.ID), "paused:") })
	c.must("GET", "/feed?state=open", nil, &open)
	n := 0
	for _, f := range open {
		if strings.Contains(f.Title, "look stuck in a loop") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d loop hairballs", n)
	}
	// a user message in Chat does not lift the pause
	if !pair().Paused {
		t.Fatal("pause lifted")
	}

	// Keep paused resolves the item and keeps the pause; Let them continue clears it (new loop item after re-trip is not needed here)
	c.must("POST", "/feed/"+p.FeedID+"/answer", map[string]string{"answer": "Let them continue"}, nil)
	if q := pair(); q.Paused || q.Count != 0 {
		t.Fatalf("after continue: %+v", q)
	}
	c.must("POST", "/agents/"+cy.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Dot","text":"back at it"}`}, nil)
	eventually(t, "send works again", func() bool { return pair().Count == 1 })

	// outside input resets the counter: a user message in Chat to either cat, a message from their Purrvisor
	c.must("POST", "/agents/"+dot.ID+"/messages", map[string]string{"text": "hello from the user"}, nil)
	eventually(t, "reset by user", func() bool { return pair().Count == 0 })
	c.must("POST", "/agents/"+cy.ID+"/messages", map[string]string{"text": `tool send_message {"to":"Dot","text":"one more"}`}, nil)
	eventually(t, "counting", func() bool { return pair().Count == 1 })
	c.must("POST", "/agents/"+c.pv.ID+"/messages", map[string]string{"text": `tool message_agent {"agent":"Cy","text":"carry on"}`}, nil)
	eventually(t, "reset by supervisor", func() bool { return pair().Count == 0 })
}

func TestLoopGuardKeepPaused(t *testing.T) {
	slowTest(t)
	t.Parallel()
	c := newCatsLoop(t, testLoopLimit, "Cy", "Dot")
	cy, dot := c.kids["Cy"], c.kids["Dot"]
	steps := make([][2]string, testLoopLimit)
	for i := range steps {
		steps[i] = [2]string{[]string{"Cy", "Dot"}[i%2], []string{"Dot", "Cy"}[i%2]}
	}
	c.must("POST", "/agents/"+cy.ID+"/messages", map[string]string{"text": chainTool(steps)}, nil)
	var p store.CatPair
	// one wait per hop: every hop is a turn of its own, and under load a turn takes seconds, so one wait for the whole
	// chain would bound the sum of all its turns. The pair counter grows by one per delivered hop.
	for n := 1; n <= testLoopLimit; n++ {
		eventually(t, fmt.Sprintf("hop %d/%d counted", n, testLoopLimit), func() bool {
			p, _ = c.m.DB.GetCatPair(context.Background(), cy.ID, dot.ID)
			return p.Count >= n || p.Paused
		})
	}
	eventually(t, "paused", func() bool { p, _ = c.m.DB.GetCatPair(context.Background(), cy.ID, dot.ID); return p.Paused })
	c.must("POST", "/feed/"+p.FeedID+"/answer", map[string]string{"answer": "Keep paused"}, nil)
	if q, _ := c.m.DB.GetCatPair(context.Background(), cy.ID, dot.ID); !q.Paused {
		t.Fatal("Keep paused lifted the pause")
	}
}

// parent <-> child traffic is never paused or loop-counted
func TestHierarchyNeverPaused(t *testing.T) {
	slowTest(t)
	t.Parallel()
	c := newCatsLoop(t, testLoopLimit, "Kit")
	kit := c.kids["Kit"]
	steps := make([][2]string, testLoopLimit+2) // over the loop limit
	for i := range steps {
		steps[i] = [2]string{[]string{"Whiskers", "Kit"}[i%2], []string{"Kit", "Whiskers"}[i%2]}
	}
	c.must("POST", "/agents/"+c.pv.ID+"/messages", map[string]string{"text": chainTool(steps)}, nil)
	t.Cleanup(func() { // a stalled chain shows where it stopped
		if t.Failed() {
			t.Logf("delivered %d; Whiskers:\n%s\nKit:\n%s", len(c.catMessages(kit.ID, "kind=note&limit=200").Items), c.transcript(c.pv.ID), c.transcript(kit.ID))
		}
	})
	// one wait per hop: every hop is a turn of its own, and under load a turn takes seconds, so one wait for the whole
	// chain would bound the sum of all its turns
	for n := 1; n <= len(steps); n++ {
		eventually(t, fmt.Sprintf("hop %d/%d delivered", n, len(steps)), func() bool { return len(c.catMessages(kit.ID, "kind=note&limit=200").Items) >= n })
	}
	if got := len(c.catMessages(kit.ID, "kind=note&limit=200").Items); got != len(steps) {
		t.Fatalf("delivered %d of %d hops", got, len(steps))
	}
	if p, _ := c.m.DB.GetCatPair(context.Background(), c.pv.ID, kit.ID); p.Paused || p.Count != 0 {
		t.Fatalf("hierarchy pair tracked: %+v", p)
	}
	var open []store.FeedItem
	c.must("GET", "/feed?state=open", nil, &open)
	if len(open) != 0 {
		t.Fatalf("hairballs: %+v", open)
	}
}

// cat_idle fires only once the turn has ended and no task of the cat runs: not when a task exits while its exit
// notification is about to start the next turn, and not between two queued turns.
func TestCatIdleWaitsForTaskWakeTurn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "idle-watch"}, &proj)
	var pv, kit store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "Keyring", "parent_id": pv.ID, "task": "say hi"}, &kit)
	eventually(t, "kitten idle", func() bool { return e.status(kit.ID) == "idle" })
	fires := func() int { // system lines only: the fake echoes every poke as an assistant line
		n := 0
		for _, l := range strings.Split(e.transcript(pv.ID), "\n") {
			if strings.HasPrefix(l, "system:") && strings.Contains(l, "Keyring finished its turn, no tasks running.") {
				n++
			}
		}
		return n
	}
	var b store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Keyring idle", "agent_id": pv.ID, "source": "cat_idle", "config": map[string]any{"agent": kit.ID, "once": false}, "prompt": "check on it"}, &b)
	eventually(t, "fires at creation", func() bool { return fires() == 1 })

	// the kitten starts a task and ends its turn: not idle while the task runs
	// (held until released: a timed sleep can end under load before "task started" is seen)
	release := filepath.Join(t.TempDir(), "release")
	e.must("POST", "/agents/"+kit.ID+"/messages", map[string]string{"text": `tool task_start {"command":"while [ ! -e ` + release + ` ]; do sleep 0.05; done","name":"nap"}`}, nil)
	eventually(t, "task started", func() bool { a, _ := e.m.DB.GetAgent(ctx, kit.ID); return a.TasksRunning == 1 })
	e.waitSettled(kit.ID) // the turn that started the task is over: the exit then wakes the kitten with a new turn
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// the task exits; its exit notification starts a turn. The boop must wait for that turn, then fire once.
	woke := func() bool {
		return strings.Contains(e.transcript(kit.ID), `You said: [meowstro notification] Background task \"nap\"`)
	}
	eventually(t, "fired after the wake turn", func() bool { return fires() == 2 })
	if !woke() {
		t.Fatalf("cat_idle fired before the task's exit notification was handled:\n%s", e.transcript(kit.ID))
	}
	time.Sleep(500 * time.Millisecond)
	if n := fires(); n != 2 {
		t.Fatalf("cat_idle fired %d times; want one fire per real idle", n)
	}

	// two prompts queued back to back: one fire after both, none in between
	e.must("POST", "/agents/"+kit.ID+"/messages", map[string]string{"text": "sleep 300\nsay first"}, nil)
	e.must("POST", "/agents/"+kit.ID+"/messages", map[string]string{"text": "say second"}, nil)
	eventually(t, "fired after both turns", func() bool { return fires() == 3 })
	if !strings.Contains(e.transcript(kit.ID), "second") {
		t.Fatal("fired before the queued prompt ran")
	}
	time.Sleep(500 * time.Millisecond)
	if n := fires(); n != 3 {
		t.Fatalf("fires %d", n)
	}
}

// A supervisor's answer to a kitten's question reaches the kitten exactly once: attached to the result of its next
// Meowstro tool call while its turn runs (other kinds, like a note, still wait for the turn to end), or as a new
// turn when the kitten's turn already ended. The transcript row says which (delivery).
func TestAnswerReachesKittenMidTurnOrAsTurn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "answers"}, &proj)
	var pv, kit store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Miso", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "Keyring", "parent_id": pv.ID, "task": "say hi"}, &kit)
	eventually(t, "kitten idle", func() bool { return e.status(kit.ID) == "idle" })

	question := func(n int) string { // id of the kitten's n-th question to Miso (1-based)
		var ids []string
		rows, err := e.m.DB.QueryContext(ctx, `SELECT id FROM cat_message WHERE from_agent_id=? AND kind='question' ORDER BY id`, kit.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			rows.Scan(&id)
			ids = append(ids, id)
		}
		if len(ids) < n {
			return ""
		}
		return ids[n-1]
	}
	delivery := func(text string) store.Message { // the kitten's transcript row that carries text
		var ms []store.Message
		e.must("GET", "/agents/"+kit.ID+"/messages", nil, &ms)
		for _, m := range ms {
			if m.Role != "assistant" && m.Role != "tool_result" && strings.Contains(string(m.Content), text) && m.From != nil {
				return m
			}
		}
		return store.Message{}
	}
	assistantLines := func(s string) int {
		n := 0
		for _, l := range strings.Split(e.transcript(kit.ID), "\n") {
			if strings.HasPrefix(l, "assistant:") && strings.Contains(l, s) {
				n++
			}
		}
		return n
	}
	miso := func(line string) {
		e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": "tool " + line}, nil)
	}

	// 1. mid-turn: the kitten asks and keeps working; Miso answers (and sends a note) while the turn runs
	// the turn waits at gate until both rows are queued, then calls whoami: the answer is sure to arrive mid-turn
	gate := filepath.Join(t.TempDir(), "gate")
	e.must("POST", "/agents/"+kit.ID+"/messages", map[string]string{"text": "tool ask_user {\"question\":\"Which default?\"}\nawait " + gate + "\ntool whoami {}\nsay carrying on"}, nil)
	eventually(t, "question sent", func() bool { return question(1) != "" })
	miso(`message_agent {"agent":"Keyring","kind":"answer","reply_to":"` + question(1) + `","text":"Use on_demand for every secret."}`)
	miso(`message_agent {"agent":"Keyring","kind":"note","text":"FYI the gate is slow today."}`)
	eventually(t, "both rows written, queued", func() bool {
		return delivery("Use on_demand").Delivery == "queued" && delivery("gate is slow").Delivery == "queued"
	})
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// the answer rides on the whoami result, fenced after it; the note does not
	eventually(t, "answer delivered mid-turn", func() bool { return delivery("Use on_demand").Delivery == "mid_turn" })
	// The row is marked mid_turn when the toy call claims it (TakeMidTurn), before the call returns; the tool_result
	// that carries it lands in the transcript only after the provider got the result. Wait for that, not the flag.
	e.waitTranscript(kit.ID, "Answer from your supervisor Miso to your question (delivered mid-turn")
	tr := e.transcript(kit.ID)
	var whoami string
	for _, l := range strings.Split(tr, "\n") {
		if strings.HasPrefix(l, "tool_result:") && strings.Contains(l, "Use on_demand") {
			whoami = l
		}
	}
	if whoami == "" || strings.Contains(whoami, "gate is slow") || strings.Index(whoami, "=====") < strings.Index(whoami, kit.ID) {
		t.Fatalf("answer not after the tool's own result, or the note rode along: %s", whoami)
	}
	if delivery("Use on_demand").DeliveredAt == 0 {
		t.Fatal("delivered_at not set")
	}
	// the note waits for the turn to end and then starts a turn of its own
	eventually(t, "note as a turn", func() bool { return delivery("gate is slow").Delivery == "turn" && assistantLines("gate is slow") == 1 })
	// nothing more is queued: a second delivery would be in the transcript by now
	e.waitSettled(kit.ID)
	if n := assistantLines("Use on_demand"); n != 0 { // the fake echoes a turn's prompt: the answer never ran as one
		t.Fatalf("mid-turn answer was delivered again as a turn (%d)", n)
	}

	// 2. turn end: the kitten asks and ends its turn; the answer starts a turn that carries it, once
	e.must("POST", "/agents/"+kit.ID+"/messages", map[string]string{"text": "tool ask_user {\"question\":\"Ship it?\"}\nsay waiting for Miso"}, nil)
	eventually(t, "second question", func() bool { return question(2) != "" })
	e.waitDelivered(kit.ID, "waiting for Miso")
	miso(`message_agent {"agent":"Keyring","kind":"answer","reply_to":"` + question(2) + `","text":"Yes, ship it."}`)
	eventually(t, "answer starts a turn", func() bool { return assistantLines("You said: Message from Miso: Yes, ship it.") == 1 })
	if d := delivery("Yes, ship it."); d.Delivery != "turn" || d.DeliveredAt == 0 {
		t.Fatalf("delivery %+v", d)
	}
	e.waitSettled(kit.ID)
	if n := assistantLines("Yes, ship it."); n != 1 || strings.Count(e.transcript(kit.ID), "delivered mid-turn") != 1 {
		t.Fatalf("answer delivered %d times", n)
	}
}

// TestCatMessageImages: a cat passes an image attachment to another cat; the recipient's provider gets it, and one
// that cannot take images is refused.
func TestCatMessageImages(t *testing.T) {
	t.Parallel()
	c := newCats(t, "Ann", "Bob")
	ann, bob := c.kids["Ann"], c.kids["Bob"]
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	img := c.upload("image/png", png)

	if out, ok := c.mcpTool(ann.ID, "send_message", map[string]any{"to": "Bob", "text": "look at this", "attachments": []string{img}}); !ok {
		t.Fatalf("send_message: %s", out)
	}
	c.waitTranscript(bob.ID, "images received: "+img+"(image/png,72B)")
	var msgs []store.Message
	c.must("GET", "/agents/"+bob.ID+"/messages", nil, &msgs)
	found := false
	for _, m := range msgs {
		if m.From != nil && m.From.ID == ann.ID && strings.Contains(string(m.Content), img) && strings.Contains(string(m.Content), "look at this") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no attributed row with the image: %+v", msgs)
	}

	if out, ok := c.mcpTool(ann.ID, "send_message", map[string]any{"to": "Bob", "text": "x", "attachments": []string{"nope"}}); ok || !strings.Contains(out, "unknown attachment") {
		t.Fatalf("unknown attachment: %v %s", ok, out)
	}
	c.waitSettled(bob.ID)
	if _, err := c.m.DB.ExecContext(context.Background(), `UPDATE provider_account SET protocol='acp-none'`); err != nil {
		t.Fatal(err)
	}
	if out, ok := c.mcpTool(ann.ID, "send_message", map[string]any{"to": "Bob", "text": "again", "attachments": []string{img}}); ok || !strings.Contains(out, "cannot take images") {
		t.Fatalf("unsupported: %v %s", ok, out)
	}
}

// TestSpawnWithImages: a Purrvisor (spawn_agent) and the API route start a kitten whose first prompt carries an image;
// unknown ids and a provider without image input are refused before any kitten exists.
func TestSpawnWithImages(t *testing.T) {
	t.Parallel()
	c := newCats(t, "Ann")
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	img := c.upload("image/png", png)
	count := func() int {
		var as []store.Agent
		c.must("GET", "/agents?kind=agent", nil, &as)
		return len(as)
	}

	if out, ok := c.mcpTool(c.pv.ID, "spawn_agent", map[string]any{"project": "p1", "task": "look at the picture", "name": "Eve", "enabled_toys": []string{}, "attachments": []string{img}}); !ok {
		t.Fatalf("spawn_agent: %s", out)
	}
	var eve store.Agent
	eventually(t, "Eve exists", func() bool {
		var as []store.Agent
		c.must("GET", "/agents?kind=agent", nil, &as)
		for _, a := range as {
			if a.Name == "Eve" {
				eve = a
			}
		}
		return eve.ID != ""
	})
	c.waitTranscript(eve.ID, "images received: "+img+"(image/png,72B)")
	var msgs []store.Message
	c.must("GET", "/agents/"+eve.ID+"/messages", nil, &msgs)
	found := false
	for _, m := range msgs {
		if strings.Contains(string(m.Content), img) && strings.Contains(string(m.Content), "look at the picture") {
			found = true
		}
	}
	if !found {
		t.Fatalf("first prompt row has no image block: %+v", msgs)
	}

	// the plain API route
	var api store.Agent
	c.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Zed", "project_id": c.proj.ID, "account_id": c.pv.AccountID, "task": "see", "attachments": []string{img}}, &api)
	c.waitTranscript(api.ID, "images received: "+img)

	before := count()
	if out, ok := c.mcpTool(c.pv.ID, "spawn_agent", map[string]any{"project": "p1", "task": "x", "name": "Bad", "enabled_toys": []string{}, "attachments": []string{"nope"}}); ok || !strings.Contains(out, "unknown attachment") {
		t.Fatalf("unknown attachment: %v %s", ok, out)
	}
	if _, err := c.m.DB.ExecContext(context.Background(), `UPDATE provider_account SET protocol='acp-none'`); err != nil {
		t.Fatal(err)
	}
	if out, ok := c.mcpTool(c.pv.ID, "spawn_agent", map[string]any{"project": "p1", "task": "x", "name": "Bad", "account": c.pv.AccountID, "enabled_toys": []string{}, "attachments": []string{img}}); ok || !strings.Contains(out, "cannot take images") {
		t.Fatalf("unsupported: %v %s", ok, out)
	}
	if n := count(); n != before {
		t.Fatalf("a refused spawn created a kitten: %d -> %d", before, n)
	}
}
