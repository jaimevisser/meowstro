package api_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestBoops(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Biscuit", "account_id": acc.ID}, &ag)
	eventually(t, "idle", func() bool { var a store.Agent; e.must("GET", "/agents/"+ag.ID, nil, &a); return a.Status == "idle" })

	// validation
	if code := e.do("POST", "/boops", map[string]any{"name": "x", "agent_id": ag.ID, "config": map[string]any{"kind": "daily", "time": "99:99"}}, nil); code != 400 {
		t.Fatalf("bad time should be 400, got %d", code)
	}
	var b store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Morning stretch", "agent_id": ag.ID, "prompt": "say good morning",
		"config": map[string]any{"kind": "daily", "time": "09:00"}}, &b)
	if !b.Enabled || b.NextFireAt <= 0 || b.AgentName != "Biscuit" {
		t.Fatalf("boop %+v", b)
	}
	// boop now: the cat is poked with the prompt
	e.must("POST", "/boops/"+b.ID+"/fire", nil, &b)
	eventually(t, "cat boop-ed", func() bool {
		return strings.Contains(e.transcript(ag.ID), "Morning stretch") && strings.Contains(e.transcript(ag.ID), "say good morning")
	})
	if b.FireCount != 1 || b.LastFiredAt == 0 {
		t.Fatalf("after firing %+v", b)
	}
	// a one-off in the near future fires by itself and is removed afterwards
	var once store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Soon", "agent_id": ag.ID, "prompt": "say soon-fired",
		"config": map[string]any{"kind": "once", "at": time.Now().Add(1500 * time.Millisecond).UnixMilli()}}, &once)
	eventually(t, "scheduled boop fired", func() bool { return strings.Contains(e.transcript(ag.ID), "soon-fired") })
	eventually(t, "one-off deleted", func() bool {
		var list []store.Boop
		e.must("GET", "/boops", nil, &list)
		for _, x := range list {
			if x.ID == once.ID {
				return false
			}
		}
		return true
	})
	// pause / resume / delete
	e.must("PATCH", "/boops/"+b.ID, map[string]any{"enabled": false}, &b)
	if b.Enabled || b.NextFireAt != 0 {
		t.Fatalf("paused %+v", b)
	}
	e.must("PATCH", "/boops/"+b.ID, map[string]any{"enabled": true}, &b)
	if !b.Enabled || b.NextFireAt == 0 {
		t.Fatalf("resumed %+v", b)
	}
	events, unsub := e.m.Bus.Subscribe()
	defer unsub()
	e.must("DELETE", "/boops/"+b.ID, nil, nil)
	// the cat's own turn events may interleave: wait for the boop.deleted one
	deadline := time.After(waitLimit)
	for got := false; !got; {
		select {
		case ev := <-events:
			got = ev.Type == "boop.deleted"
		case <-deadline:
			t.Fatal("no boop.deleted event")
		}
	}
	var list []store.Boop
	e.must("GET", "/boops", nil, &list)
	for _, x := range list {
		if x.ID == b.ID {
			t.Fatal("not deleted")
		}
	}
}

func TestNodeStartBoop(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	var eb struct {
		Error struct{ Code, Message string }
	}

	// the API: create, validation, next_fire_at stays 0
	var b store.Boop
	e.must("POST", "/boops", map[string]any{"name": "Check the cats", "agent_id": pv.ID, "source": "node_start", "config": map[string]any{}, "prompt": "see who needs to continue"}, &b)
	if b.Source != "node_start" || b.NextFireAt != 0 || !b.Enabled || string(b.Config) != "{}" {
		t.Fatalf("boop %+v", b)
	}
	if code := e.do("POST", "/boops", map[string]any{"name": "x", "agent_id": pv.ID, "source": "bogus", "config": map[string]any{}}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "unknown boop source") {
		t.Fatalf("unknown source: %d %+v", code, eb)
	}
	if code := e.do("POST", "/boops", map[string]any{"name": "x", "agent_id": pv.ID, "source": "node_start", "config": []int{1}}, &eb); code != 400 {
		t.Fatalf("bad config: %d", code)
	}
	// no time passes it by: the due loop never picks it up
	if due, _ := e.m.DB.DueBoops(context.Background(), store.Now()+1<<40); len(due) != 0 {
		t.Fatalf("node_start boops are never due by time: %+v", due)
	}

	// nothing fires by itself in tests; a node start fires it, every time
	if strings.Contains(e.transcript(pv.ID), "the node just started") {
		t.Fatal("fired without a start")
	}
	for i := 1; i <= 2; i++ {
		if n := e.m.FireStartBoops(); n != 1 {
			t.Fatalf("start %d fired %d", i, n)
		}
		eventually(t, "boop delivered", func() bool {
			return strings.Count(e.transcript(pv.ID), `Boop! \"Check the cats\": the node just started.`) >= 1 &&
				strings.Count(e.transcript(pv.ID), "see who needs to continue") >= i
		})
		eventually(t, "idle", func() bool { return e.status(pv.ID) == "idle" })
	}
	var got store.Boop
	e.must("GET", "/boops", nil, &[]store.Boop{})
	got, _ = e.m.DB.GetBoop(context.Background(), b.ID)
	if got.FireCount != 2 || got.LastFiredAt == 0 || got.NextFireAt != 0 {
		t.Fatalf("bookkeeping: %+v", got)
	}

	// pause stops it; resume starts it again; manual fire still works
	e.must("PATCH", "/boops/"+b.ID, map[string]any{"enabled": false}, nil)
	if n := e.m.FireStartBoops(); n != 0 {
		t.Fatalf("paused boop fired %d", n)
	}
	e.must("POST", "/boops/"+b.ID+"/fire", nil, &got)
	if got.FireCount != 3 {
		t.Fatalf("manual fire: %+v", got)
	}
	e.must("PATCH", "/boops/"+b.ID, map[string]any{"enabled": true}, &got)
	if got.NextFireAt != 0 || e.m.FireStartBoops() != 1 {
		t.Fatalf("resume: %+v", got)
	}

	// an archived cat is skipped and the boop says why
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Gone", "account_id": acc.ID}, &kid)
	var b2 store.Boop
	e.must("POST", "/boops", map[string]any{"name": "gone boop", "agent_id": kid.ID, "source": "node_start", "config": map[string]any{}, "prompt": "hi"}, &b2)
	e.must("DELETE", "/agents/"+kid.ID, nil, nil)
	e.m.FireStartBoops()
	if g, _ := e.m.DB.GetBoop(context.Background(), b2.ID); !strings.Contains(g.LastError, "archived") || g.FireCount != 0 {
		t.Fatalf("archived cat: %+v", g)
	}
}

func TestBoopToolsForCats(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv, other store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Other", "account_id": acc.ID}, &other)
	ctx := context.Background()
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool create_boop {"prompt":"check the cats"}`}, nil)
	eventually(t, "boop created", func() bool { bs, _ := e.m.DB.ListBoops(ctx); return len(bs) == 1 })
	bs, _ := e.m.DB.ListBoops(ctx)
	if bs[0].AgentID != pv.ID || bs[0].Source != "node_start" || bs[0].Prompt != "check the cats" || bs[0].Name == "" {
		t.Fatalf("created boop %+v", bs[0])
	}
	// another cat cannot see or delete it
	e.must("POST", "/agents/"+other.ID+"/messages", map[string]string{"text": `tool delete_boop {"id":"` + bs[0].ID + `"}`}, nil)
	eventually(t, "refused", func() bool { return strings.Contains(e.transcript(other.ID), "no such boop of yours") })
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool list_boops {}`}, nil)
	eventually(t, "listed", func() bool { return strings.Contains(e.transcript(pv.ID), bs[0].ID) })
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool delete_boop {"id":"` + bs[0].ID + `"}`}, nil)
	eventually(t, "deleted", func() bool { b, _ := e.m.DB.ListBoops(ctx); return len(b) == 0 })
}

func TestOnceBoopsAreDeletedAfterFiring(t *testing.T) {
	t.Parallel()
	e := newEnvClock(t, clock.NewFake(time.Now())) // the scheduler only ticks when the test says so
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	ctx := context.Background()
	boops := func() []store.Boop { bs, _ := e.m.DB.ListBoops(ctx); return bs }

	// the tool: in_secs becomes a once schedule boop with the standard message; validation
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool create_boop {"in_secs":-5,"prompt":"bad"}`}, nil)
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool create_boop {"in_secs":2,"prompt":"re-check CI"}`}, nil)
	eventually(t, "boop created", func() bool { return len(boops()) == 1 })
	b := boops()[0]
	var cfg struct {
		Kind string
		At   int64
	}
	json.Unmarshal(b.Config, &cfg)
	if b.Source != "schedule" || cfg.Kind != "once" || b.Name != "Boss wake-up" || b.NextFireAt != cfg.At || cfg.At != e.clk.Now().Add(2*time.Second).UnixMilli() {
		t.Fatalf("boop %+v cfg %+v", b, cfg)
	}
	if !strings.Contains(e.transcript(pv.ID), "in_secs must be positive") {
		eventually(t, "validation error", func() bool { return strings.Contains(e.transcript(pv.ID), "in_secs must be positive") })
	}

	// it fires once with the standard message and is then gone (and the UI is told)
	e.tick() // 2s later
	e.waitOn("fired", func() bool {
		return strings.Contains(e.transcript(pv.ID), `Boop! \"Boss wake-up\" was scheduled for you.`) && strings.Contains(e.transcript(pv.ID), "re-check CI")
	})
	e.waitOn("deleted after firing", func() bool { return len(boops()) == 0 })
	deletedEvents := func() int {
		evs, _ := e.m.DB.ListEvents(ctx, 0, 5000)
		n := 0
		for _, ev := range evs {
			if ev.Type == "boop.deleted" && strings.Contains(string(ev.Payload), b.ID) {
				n++
			}
		}
		return n
	}
	// the row is deleted before the event is stored: wait for the event, then check there is exactly one
	e.waitOn("boop.deleted event", func() bool { return deletedEvents() > 0 })
	if deleted := deletedEvents(); deleted != 1 {
		t.Fatalf("boop.deleted events: %d", deleted)
	}

	// a once boop that cannot be delivered (archived cat) stays and says why
	var kid store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "name": "Gone", "account_id": acc.ID}, &kid)
	var kb store.Boop
	e.must("POST", "/boops", map[string]any{"name": "late", "agent_id": kid.ID, "source": "schedule", "prompt": "x",
		"config": map[string]any{"kind": "once", "at": e.clk.Now().Add(1500 * time.Millisecond).UnixMilli()}}, &kb)
	e.must("DELETE", "/agents/"+kid.ID, nil, nil)
	e.tick()
	e.waitOn("failed once boop keeps its error", func() bool {
		g, err := e.m.DB.GetBoop(ctx, kb.ID)
		return err == nil && strings.Contains(g.LastError, "archived")
	})
	if g, _ := e.m.DB.GetBoop(ctx, kb.ID); g.FireCount != 0 || g.Enabled {
		t.Fatalf("failed once boop: %+v", g)
	}

	// DELETE /boops publishes boop.deleted and a manual fire leaves a once boop in place
	var mb store.Boop
	e.must("POST", "/boops", map[string]any{"name": "manual", "agent_id": pv.ID, "source": "schedule", "prompt": "y",
		"config": map[string]any{"kind": "once", "at": e.clk.Now().Add(time.Hour).UnixMilli()}}, &mb)
	e.must("POST", "/boops/"+mb.ID+"/fire", nil, nil)
	if _, err := e.m.DB.GetBoop(ctx, mb.ID); err != nil {
		t.Fatal("a manual fire must not delete the boop")
	}
	e.must("DELETE", "/boops/"+mb.ID, nil, nil)
	evs, _ := e.m.DB.ListEvents(ctx, 0, 5000)
	n := 0
	for _, ev := range evs {
		if ev.Type == "boop.deleted" && strings.Contains(string(ev.Payload), mb.ID) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("DELETE must publish boop.deleted, got %d", n)
	}
}

func TestWatchBoops(t *testing.T) {
	slowTest(t)
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "watch"}, &proj)
	var pv, ag, other store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": e.pvProject(), "name": "Boss", "account_id": acc.ID}, &pv)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "Gearbox", "task": "say hi"}, &ag)
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "name": "Pixel", "task": "say hi"}, &other)
	eventually(t, "idle", func() bool { return e.status(ag.ID) == "idle" })
	ctx := context.Background()
	boops := func() []store.Boop { bs, _ := e.m.DB.ListBoops(ctx); return bs }
	get := func(id string) (store.Boop, error) { return e.m.DB.GetBoop(ctx, id) }
	count := func(s string) int { // system lines only: the fake provider echoes every poke as an assistant line
		n := 0
		for _, l := range strings.Split(e.transcript(pv.ID), "\n") {
			if strings.HasPrefix(l, "system:") && strings.Contains(l, s) {
				n++
			}
		}
		return n
	}
	create := func(src string, cfg map[string]any) store.Boop {
		var b store.Boop
		e.must("POST", "/boops", map[string]any{"name": "watch " + src, "agent_id": pv.ID, "source": src, "config": cfg, "prompt": "next step please"}, &b)
		return b
	}

	// validation: one sentence, 400
	var eb struct{ Error struct{ Message string } }
	for _, c := range []struct {
		src string
		cfg any
		msg string
	}{
		{"cat_context", map[string]any{"agent": ag.ID}, "tokens"},
		{"cat_context", map[string]any{"agent": "Nobody", "tokens": 5}, "no cat"},
		{"cat_idle", map[string]any{}, "pick the cat"},
		{"cat_idle", []int{1}, "config must be an object"},
	} {
		if code := e.do("POST", "/boops", map[string]any{"name": "x", "agent_id": pv.ID, "source": c.src, "config": c.cfg}, &eb); code != 400 || !strings.Contains(eb.Error.Message, c.msg) {
			t.Fatalf("%s %v: %d %q", c.src, c.cfg, code, eb.Error.Message)
		}
	}

	// cat_context, once (default): config is normalised to the id, nothing fires below the limit
	b := create("cat_context", map[string]any{"agent": "gearbox", "tokens": 5000})
	var cfg struct {
		Agent  string
		Tokens int64
		Once   bool
	}
	json.Unmarshal(b.Config, &cfg)
	if cfg.Agent != ag.ID || cfg.Tokens != 5000 || !cfg.Once || b.NextFireAt != 0 || !b.Enabled {
		t.Fatalf("boop %+v cfg %+v", b, cfg)
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say a\nusage 0 0 4000 0"}, nil)
	e.waitOn("turn", func() bool { return strings.Contains(e.transcript(ag.ID), "say a") && e.settled(ag.ID) })
	if count("Boop!") != 0 || len(boops()) != 1 {
		t.Fatalf("fired below the limit: %s", e.transcript(pv.ID))
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say b\nusage 0 0 6000 0"}, nil)
	eventually(t, "fired", func() bool { return count("Gearbox reached 6,000 context tokens (limit you set: 5,000).") == 1 })
	if !strings.Contains(e.transcript(pv.ID), "next step please") {
		t.Fatal("boop prompt missing")
	}
	eventually(t, "once boop deleted", func() bool { return len(boops()) == 0 })

	// cat_context, standing: fires at creation when already above, not again while above, re-arms after /compact
	b = create("cat_context", map[string]any{"agent": ag.ID, "tokens": 5000, "once": false})
	eventually(t, "fires at once", func() bool { return count("reached 6,000") == 2 })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say c\nusage 0 0 7000 0"}, nil)
	e.waitOn("turn", func() bool { return strings.Contains(e.transcript(ag.ID), "say c") && e.settled(ag.ID) })
	if count("Boop!") != 2 {
		t.Fatalf("fired again while above the limit: %d", count("Boop!"))
	}
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/compact\ncompacted 1000"}, nil)
	eventually(t, "compacted", func() bool { a, _ := e.m.DB.GetAgent(ctx, ag.ID); return a.ContextTokens == 1000 })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say d\nusage 0 0 9000 0"}, nil)
	// the prompt is delivered before the fire is recorded: wait for both
	eventually(t, "re-armed", func() bool {
		g, _ := get(b.ID)
		return count("reached 9,000 context tokens (limit you set: 5,000)") == 1 && g.FireCount == 2
	})
	if g, _ := get(b.ID); g.FireCount != 2 || g.LastError != "" {
		t.Fatalf("standing boop %+v", g)
	}
	e.must("DELETE", "/boops/"+b.ID, nil, nil)

	// cat_idle, standing: idle with no tasks right now fires at creation; then once per turn end
	n0 := count("Boop!")
	b = create("cat_idle", map[string]any{"agent": ag.ID, "once": false})
	eventually(t, "immediate", func() bool { return count("Gearbox finished its turn, no tasks running.") == 1 })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "say e"}, nil)
	eventually(t, "turn end", func() bool { return count("Gearbox finished its turn, no tasks running.") == 2 })
	if count("Boop!") != n0+2 {
		t.Fatalf("boops %d", count("Boop!"))
	}
	// a running background task holds it back until the task ends
	// the task holds until released, so settling slowly under load cannot let it end before the check
	release := filepath.Join(t.TempDir(), "release")
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": `tool task_start {"command":"while [ ! -e ` + release + ` ]; do sleep 0.05; done","name":"nap"}`}, nil)
	e.waitOn("turn with task", func() bool { return strings.Contains(e.transcript(ag.ID), "nap") && e.settled(ag.ID) })
	if count("no tasks running") != 2 {
		t.Fatalf("fired with a task running: %d", count("no tasks running"))
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "fires when the task ended", func() bool { return count("no tasks running") == 3 })
	e.must("DELETE", "/boops/"+b.ID, nil, nil)

	// cat_idle once: deleted after firing; archiving the watched cat gives a last word, then removes the boop
	b = create("cat_idle", map[string]any{"agent": other.ID})
	eventually(t, "once idle fired", func() bool { return count("Pixel finished its turn") == 1 })
	eventually(t, "deleted", func() bool { _, err := get(b.ID); return err != nil })
	// a boop that is already deleted must not come back, and a standing cat_context dies with its cat
	c := create("cat_context", map[string]any{"agent": other.ID, "tokens": 50000})
	d := create("cat_idle", map[string]any{"agent": other.ID, "once": false})
	eventually(t, "d fired", func() bool { return count("Pixel finished its turn") == 2 })
	e.must("DELETE", "/agents/"+other.ID, nil, nil)
	eventually(t, "last word", func() bool { return count("Pixel is archived.") == 1 })
	eventually(t, "boops removed", func() bool { _, e1 := get(c.ID); _, e2 := get(d.ID); return e1 != nil && e2 != nil })

	// regular cats may only watch themselves (and their children) through MCP; Purrvisors may watch any cat
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool create_boop {"source":"cat_context","config":{"agent":"Gearbox","tokens":900000},"prompt":"x"}`}, nil)
	eventually(t, "purrvisor watches any cat", func() bool { return len(boops()) == 1 })
	e.must("DELETE", "/boops/"+boops()[0].ID, nil, nil)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": `tool create_boop {"source":"cat_idle","config":{"agent":"Boss"},"prompt":"x"}`}, nil)
	eventually(t, "kitten refused", func() bool { return strings.Contains(e.transcript(ag.ID), "only watch yourself and your own children") })
	if len(boops()) != 0 {
		t.Fatalf("boop created: %+v", boops())
	}
	e.must("POST", "/agents/"+pv.ID+"/messages", map[string]string{"text": `tool create_boop {"source":"cat_context","config":{"agent":"Boss","tokens":100},"prompt":"x"}`}, nil)
	eventually(t, "own boop", func() bool { return len(boops()) == 1 })
	if g := boops()[0]; g.Source != "cat_context" || g.AgentID != pv.ID {
		t.Fatalf("boop %+v", g)
	}
}
