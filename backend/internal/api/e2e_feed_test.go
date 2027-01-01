package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/gitx"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestAgentTaskFeedFlow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake · test"}, &acc)
	if len(acc.Nodes) != 1 || acc.Nodes[0].Status != "ready" {
		t.Fatalf("account %+v", acc)
	}
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "demo"}, &proj)
	if proj.DefaultBranch != "main" || len(proj.Replicas) != 1 {
		t.Fatalf("project %+v", proj)
	}

	// agent starts a background task; exit pokes it back
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": "say starting\ntool task_start {\"name\":\"build\",\"command\":\"echo hello-task; exit 3\"}"}, &ag)
	if ag.Name == "" || ag.WorktreePath == "" || ag.Branch == "" {
		t.Fatalf("agent %+v", ag)
	}
	eventually(t, "task poke in transcript", func() bool { return strings.Contains(e.transcript(ag.ID), "finished with exit code 3") })
	var tasks []store.Task
	e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &tasks)
	if len(tasks) != 1 || tasks[0].State != "failed" || tasks[0].ExitCode == nil || *tasks[0].ExitCode != 3 {
		t.Fatalf("tasks %+v", tasks)
	}
	var out struct {
		Output string
		Next   int
	}
	e.must("GET", "/tasks/"+tasks[0].ID+"/output", nil, &out)
	if !strings.Contains(out.Output, "hello-task") {
		t.Fatalf("output %q", out.Output)
	}

	// ask_user -> feed -> answer -> poke
	eventually(t, "agent idle after task poke", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a.Status == "idle"
	})
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": `tool ask_user {"question":"Proceed with plan B?","options":["Yes","No"]}`}, nil)
	var feed []store.FeedItem
	eventually(t, "feed item", func() bool { e.must("GET", "/feed?state=open", nil, &feed); return len(feed) == 1 })
	if feed[0].Kind != "question" || feed[0].AgentName != ag.Name {
		t.Fatalf("feed %+v", feed[0])
	}
	eventually(t, "agent waiting", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a.Status == "waiting"
	})
	e.must("POST", "/feed/"+feed[0].ID+"/answer", map[string]string{"answer": "Yes"}, nil)
	eventually(t, "answer poke", func() bool { return strings.Contains(e.transcript(ag.ID), "User answered") })
	eventually(t, "agent idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+ag.ID, nil, &a)
		return a.Status == "idle"
	})

	// the first turn installed the attribution hook in the worktree
	if out, err := gitx.Run(context.Background(), ag.WorktreePath, "config", "--get", "core.hooksPath"); err != nil || !strings.HasSuffix(out, "meowstro-hooks") {
		t.Fatalf("attribution hook not wired: %q %v", out, err)
	}
	// worktree changes -> diff -> merge
	os.WriteFile(filepath.Join(ag.WorktreePath, "hello.txt"), []byte("hi\nthere\n"), 0o644)
	var ch struct{ Files []struct{ Path string } }
	e.must("GET", "/agents/"+ag.ID+"/changes", nil, &ch)
	if len(ch.Files) != 1 || ch.Files[0].Path != "hello.txt" {
		t.Fatalf("changes %+v", ch)
	}
	var d struct{ Unified string }
	e.must("GET", "/agents/"+ag.ID+"/diff?path=hello.txt", nil, &d)
	if !strings.Contains(d.Unified, "+there") {
		t.Fatalf("diff %q", d.Unified)
	}
	// layers: hello.txt is uncommitted only; after commit it is committed only; a clean commit is a no-op
	var lay struct {
		Files, Uncommitted, Committed []struct{ Path string }
	}
	e.must("GET", "/agents/"+ag.ID+"/changes", nil, &lay)
	if len(lay.Files) != 1 || len(lay.Uncommitted) != 1 || lay.Uncommitted[0].Path != "hello.txt" || len(lay.Committed) != 0 {
		t.Fatalf("layers before commit: %+v", lay)
	}
	e.must("GET", "/agents/"+ag.ID+"/diff?path=hello.txt&layer=uncommitted", nil, &d)
	if !strings.Contains(d.Unified, "+there") {
		t.Fatalf("uncommitted diff %q", d.Unified)
	}
	e.must("GET", "/agents/"+ag.ID+"/diff?layer=committed", nil, &d)
	if d.Unified != "" {
		t.Fatalf("committed diff before commit %q", d.Unified)
	}
	var cm struct{ Committed bool }
	e.must("POST", "/agents/"+ag.ID+"/commit", map[string]string{"message": "hello"}, &cm)
	if !cm.Committed {
		t.Fatalf("commit: %+v", cm)
	}
	e.must("GET", "/agents/"+ag.ID+"/changes", nil, &lay)
	if len(lay.Files) != 1 || len(lay.Uncommitted) != 0 || len(lay.Committed) != 1 || lay.Committed[0].Path != "hello.txt" {
		t.Fatalf("layers after commit: %+v", lay)
	}
	e.must("GET", "/agents/"+ag.ID+"/diff?path=hello.txt&layer=committed", nil, &d)
	if !strings.Contains(d.Unified, "+there") {
		t.Fatalf("committed diff %q", d.Unified)
	}
	e.must("GET", "/agents/"+ag.ID+"/diff?layer=uncommitted", nil, &d)
	if d.Unified != "" {
		t.Fatalf("uncommitted diff after commit %q", d.Unified)
	}
	e.must("POST", "/agents/"+ag.ID+"/commit", nil, &cm)
	if cm.Committed {
		t.Fatalf("clean commit reported committed")
	}
	if code := e.do("GET", "/agents/"+ag.ID+"/diff?layer=bogus", nil, nil); code != 400 {
		t.Fatalf("bad layer: %d", code)
	}
	// a huge diff is capped on a line boundary and says so; a small one is not
	var cd struct {
		Unified    string
		Truncated  bool `json:"truncated"`
		TotalBytes int  `json:"total_bytes"`
	}
	e.must("GET", "/agents/"+ag.ID+"/diff?path=hello.txt&layer=committed", nil, &cd)
	if cd.Truncated || cd.TotalBytes != len(cd.Unified) {
		t.Fatalf("small diff: truncated=%v total=%d len=%d", cd.Truncated, cd.TotalBytes, len(cd.Unified))
	}
	bigPath := filepath.Join(ag.WorktreePath, "big.txt")
	os.WriteFile(bigPath, []byte(strings.Repeat("0123456789abcdef\n", 90000)), 0o644)
	for _, q := range []string{"?layer=uncommitted", "?layer=all", ""} {
		e.must("GET", "/agents/"+ag.ID+"/diff"+q, nil, &cd)
		if !cd.Truncated || len(cd.Unified) > gitx.MaxDiffBytes || cd.TotalBytes <= gitx.MaxDiffBytes || !strings.HasSuffix(cd.Unified, "\n") {
			t.Fatalf("big diff %q: truncated=%v len=%d total=%d", q, cd.Truncated, len(cd.Unified), cd.TotalBytes)
		}
	}
	os.Remove(bigPath)
	var mr struct {
		Merged         bool
		NothingToMerge bool `json:"nothing_to_merge"`
	}
	e.must("POST", "/agents/"+ag.ID+"/merge", nil, &mr)
	if !mr.Merged || mr.NothingToMerge {
		t.Fatalf("merge: %+v", mr)
	}
	// merged work is no longer "changes to review"; merging again is a harmless no-op
	e.must("GET", "/agents/"+ag.ID+"/changes", nil, &ch)
	if len(ch.Files) != 0 {
		t.Fatalf("changes after merge: %+v", ch)
	}
	e.must("POST", "/agents/"+ag.ID+"/merge", nil, &mr)
	if mr.Merged || !mr.NothingToMerge {
		t.Fatalf("second merge: %+v", mr)
	}
	// new work after the merge is the only thing counted
	os.WriteFile(filepath.Join(ag.WorktreePath, "later.txt"), []byte("x\n"), 0o644)
	e.must("GET", "/agents/"+ag.ID+"/changes", nil, &ch)
	if len(ch.Files) != 1 || ch.Files[0].Path != "later.txt" {
		t.Fatalf("changes after new work: %+v", ch)
	}
	e.must("POST", "/agents/"+ag.ID+"/merge", nil, nil)

	// slash commands
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": "/status"}, nil)
	if !strings.Contains(e.transcript(ag.ID), "fake · test") {
		t.Fatal("/status reply missing")
	}
	var cmds []core.Command
	e.must("GET", "/commands?agent="+ag.ID, nil, &cmds)
	hasSpawn := false
	for _, c := range cmds {
		if c.Name == "spawn" {
			hasSpawn = true
		}
	}
	if len(cmds) < 15 || hasSpawn {
		t.Fatalf("agent commands: %d (spawn should be purrvisor-only)", len(cmds))
	}
}

func TestImagesInChat(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Pic", "account_id": acc.ID}, &ag)
	if !ag.SupportsImages {
		t.Fatalf("fake provider should support images: %+v", ag)
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	img1, img2 := e.upload("image/png", png), e.upload("image/jpeg", []byte("\xff\xd8\xff\xe0jpegdata"))

	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"text": "what is this?", "attachments": []string{img1, img2}}, nil)
	var msgs []store.Message
	eventually(t, "image delivered to the provider", func() bool {
		return strings.Contains(e.transcript(ag.ID), "images received: "+img1+"(image/png,72B) "+img2+"(image/jpeg,")
	})
	e.must("GET", "/agents/"+ag.ID+"/messages", nil, &msgs)
	var row store.Message
	for _, m := range msgs {
		if m.Role == "user" && strings.Contains(string(m.Content), img1) {
			row = m
		}
	}
	var blocks []map[string]any
	json.Unmarshal(row.Content, &blocks)
	if len(blocks) != 3 || blocks[0]["type"] != "text" || blocks[0]["text"] != "what is this?" ||
		blocks[1]["type"] != "image" || blocks[1]["attachment_id"] != img1 || blocks[2]["attachment_id"] != img2 {
		t.Fatalf("transcript row: %s", row.Content)
	}

	// an image alone is fine: no text block, a prompt for the model anyway
	eventually(t, "idle", func() bool { e.must("GET", "/agents/"+ag.ID, nil, &ag); return ag.Status == "idle" })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"attachments": []string{img1}}, nil)
	eventually(t, "image-only turn", func() bool { return strings.Contains(e.transcript(ag.ID), "See the attached image(s).") })

	// a message sent mid-turn is queued and keeps its images
	eventually(t, "idle again", func() bool { e.must("GET", "/agents/"+ag.ID, nil, &ag); return ag.Status == "idle" })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"text": "sleep 600"}, nil)
	eventually(t, "working", func() bool { e.must("GET", "/agents/"+ag.ID, nil, &ag); return ag.Status == "working" })
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"text": "queued with image", "attachments": []string{img2}}, nil)
	eventually(t, "queued image delivered", func() bool {
		return strings.Contains(e.transcript(ag.ID), "images received: "+img2+"(image/jpeg") && strings.Contains(e.transcript(ag.ID), "You said: queued with image")
	})

	// limits and errors
	type errBody struct {
		Error struct{ Code, Message string }
	}
	check := func(name string, body map[string]any, wantCode, wantMsg string) {
		t.Helper()
		var eb errBody
		if code := e.do("POST", "/agents/"+ag.ID+"/messages", body, &eb); code != 400 || eb.Error.Code != wantCode || !strings.Contains(eb.Error.Message, wantMsg) {
			t.Fatalf("%s: %d %+v", name, code, eb)
		}
	}
	six := []string{img1, img1, img1, img1, img1, img1}
	check("too many", map[string]any{"text": "x", "attachments": six}, "bad_request", "at most 5")
	check("unknown id", map[string]any{"text": "x", "attachments": []string{"nope"}}, "bad_request", "unknown attachment")
	check("not an image", map[string]any{"text": "x", "attachments": []string{e.upload("text/plain", []byte("hello"))}}, "bad_request", "only png, jpeg, gif and webp")
	check("too big", map[string]any{"text": "x", "attachments": []string{e.upload("image/png", make([]byte, core.MaxChatImageBytes+1))}}, "bad_request", "larger than 5 MB")
	check("empty", map[string]any{"text": " "}, "bad_request", "empty message")

	// slash commands ignore attachments
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]any{"text": "/status", "attachments": []string{img1}}, nil)

	// a provider that cannot take images is refused, not silently dropped
	var acc2 store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "noimg"}, &acc2)
	var ag2 store.Agent
	e.must("POST", "/agents", map[string]any{"name": "NoPic", "account_id": acc2.ID}, &ag2)
	if _, err := e.m.DB.ExecContext(context.Background(), `UPDATE provider_account SET protocol='acp-none' WHERE id=?`, acc2.ID); err != nil {
		t.Fatal(err)
	}
	e.must("GET", "/agents/"+ag2.ID, nil, &ag2)
	if ag2.SupportsImages {
		t.Fatal("supports_images should be false")
	}
	var eb errBody
	if code := e.do("POST", "/agents/"+ag2.ID+"/messages", map[string]any{"text": "x", "attachments": []string{img1}}, &eb); code != 400 || eb.Error.Code != "images_unsupported" {
		t.Fatalf("unsupported: %d %+v", code, eb)
	}
}

func TestImagesInHairballAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"name": "Asker", "account_id": acc.ID}, &ag)
	img := e.upload("image/png", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...))

	ask := func(q string) store.FeedItem {
		e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": `tool ask_user {"question":"` + q + `"}`}, nil)
		var items []store.FeedItem
		eventually(t, "question "+q, func() bool {
			e.must("GET", "/feed", nil, &items)
			for _, f := range items {
				if f.Title == q && f.State == "open" {
					return true
				}
			}
			return false
		})
		for _, f := range items {
			if f.Title == q {
				return f
			}
		}
		return store.FeedItem{}
	}
	f := ask("which one?")
	type errBody struct {
		Error struct{ Code, Message string }
	}
	var eb errBody
	if code := e.do("POST", "/feed/"+f.ID+"/answer", map[string]any{"answer": "x", "attachments": []string{"nope"}}, &eb); code != 400 || !strings.Contains(eb.Error.Message, "unknown attachment") {
		t.Fatalf("unknown attachment: %d %+v", code, eb)
	}
	e.must("POST", "/feed/"+f.ID+"/answer", map[string]any{"answer": "this one", "attachments": []string{img}}, nil)
	eventually(t, "image delivered with the answer", func() bool {
		return strings.Contains(e.transcript(ag.ID), "images received: "+img+"(image/png,72B)")
	})
	var msgs []store.Message
	e.must("GET", "/agents/"+ag.ID+"/messages", nil, &msgs)
	found := false
	for _, m := range msgs {
		if m.Role == "user" && strings.Contains(string(m.Content), img) && strings.Contains(string(m.Content), "this one") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no user row with the image: %+v", msgs)
	}

	// a provider without image input is refused and the question stays open
	eventually(t, "idle", func() bool { e.must("GET", "/agents/"+ag.ID, nil, &ag); return ag.Status == "idle" })
	f2 := ask("again?")
	if _, err := e.m.DB.ExecContext(context.Background(), `UPDATE provider_account SET protocol='acp-none' WHERE id=?`, acc.ID); err != nil {
		t.Fatal(err)
	}
	if code := e.do("POST", "/feed/"+f2.ID+"/answer", map[string]any{"answer": "x", "attachments": []string{img}}, &eb); code != 400 || eb.Error.Code != "images_unsupported" {
		t.Fatalf("unsupported: %d %+v", code, eb)
	}
	var items []store.FeedItem
	e.must("GET", "/feed", nil, &items)
	for _, f := range items {
		if f.ID == f2.ID && f.State != "open" {
			t.Fatalf("question should stay open: %+v", f)
		}
	}
}

// TestUploadDownscalesLargeImages: a big png is shrunk on upload (aspect kept), a small one is left alone.
func TestUploadDownscalesLargeImages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	enc := func(w, h int) []byte {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.Set(x, y, color.RGBA{uint8(x / 8), uint8(y / 8), uint8((x / 40) * 40), 255})
			}
		}
		var b bytes.Buffer
		png.Encode(&b, img)
		return b.Bytes()
	}
	fetch := func(id string) []byte {
		req, _ := http.NewRequest("GET", e.url+"/api/v1/attachments/"+id, nil)
		req.Header.Set("Authorization", "Bearer "+e.tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return b
	}
	big, small := enc(2000, 1000), enc(300, 200)
	bigID, smallID := e.upload("image/png", big), e.upload("image/png", small)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(fetch(bigID)))
	if err != nil || cfg.Width != core.DefaultImageMaxSide || cfg.Height != core.DefaultImageMaxSide/2 {
		t.Fatalf("big image stored as %+v (%v)", cfg, err)
	}
	if !bytes.Equal(fetch(smallID), small) {
		t.Fatal("small image was changed")
	}
	a, err := e.m.DB.GetAttachment(context.Background(), bigID)
	if err != nil || a.OrigWidth != 2000 || a.OrigHeight != 1000 || a.Width != core.DefaultImageMaxSide || a.OrigSize != int64(len(big)) || a.Size != int64(len(a.Data)) {
		t.Fatalf("recorded sizes %+v (%v)", a.AttachmentInfo, err)
	}
	// the limit is a node setting; 0 turns it off
	if err := e.m.DB.SetSetting(context.Background(), core.ImageMaxSideKey, "0"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fetch(e.upload("image/png", enc(1700, 10))), enc(1700, 10)) {
		t.Fatal("downscaled although disabled")
	}
}
