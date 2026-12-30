package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// withSecretHelper makes this node put a `meowstro` wrapper on its cats' PATH that runs the test binary as the
// `meowstro secret` helper (TestMain dispatches on secretHelperEnv).
func (e *env) withSecretHelper() {
	e.t.Helper()
	exe, _ := os.Executable()
	p := filepath.Join(e.t.TempDir(), "secret-helper")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+secretHelperEnv+"=1 exec '"+exe+"' \"$@\"\n"), 0o755); err != nil {
		e.t.Fatal(err)
	}
	e.m.Cfg.SecretHelper = p
}

// lockedBuf is a log sink safe for concurrent writes and reads.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// taskScript is a Fake-provider script line that starts one background task running cmd.
func taskScript(name, cmd string) string {
	b, _ := json.Marshal(map[string]string{"name": name, "command": cmd})
	return "tool task_start " + string(b)
}

// endedTask waits for the cat's task called name to end and returns it with its (stored, redacted) output.
func (e *env) endedTask(agentID, name string) (store.Task, string) {
	e.t.Helper()
	var got store.Task
	eventually(e.t, "task "+name+" ends", func() bool {
		var tasks []store.Task
		e.must("GET", "/agents/"+agentID+"/tasks", nil, &tasks)
		for _, tk := range tasks {
			if tk.Name == name && tk.State != "running" && tk.State != "queued" {
				got = tk
				return true
			}
		}
		return false
	})
	var out struct{ Output string }
	e.must("GET", "/tasks/"+got.ID+"/output", nil, &out)
	return got, out.Output
}

type accessEntry struct {
	Name      string `json:"name"`
	AgentName string `json:"agent_name"`
	Reason    string `json:"reason"`
	Outcome   string `json:"outcome"`
	Asked     bool   `json:"asked"`
	Why       string `json:"why"`
}

func (e *env) secretAccess(id string) []accessEntry {
	e.t.Helper()
	var out []accessEntry
	e.must("GET", "/secrets/"+id+"/access", nil, &out)
	return out
}

func (e *env) waitIdle(agentID string) {
	e.t.Helper()
	eventually(e.t, "cat idle", func() bool {
		var a store.Agent
		e.must("GET", "/agents/"+agentID, nil, &a)
		return a.Status == "idle"
	})
}

// A cat fetches an on_demand secret with `meowstro secret run`: only the command gets it, the exit code passes
// through, the spawn env holds only auto secrets; another project's secret and a kittens=false secret are denied;
// a Purrvisor gets the kittens=false one. No value reaches a log, an event, the database or a response.
func TestVaultOnDemandRunAndScope(t *testing.T) {
	logs := &lockedBuf{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	e := newEnv(t)
	e.withSecretHelper()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj, other store.Project
	e.must("POST", "/projects", map[string]any{"name": "od"}, &proj)
	e.must("POST", "/projects", map[string]any{"name": "od-other"}, &other)
	const (
		vRun   = "run-value-abc123xyz"
		vAuto  = "auto-value-def456uvw"
		vOther = "other-value-ghi789rst"
		vKit   = "kitten-value-jkl012opq"
	)
	var all []string
	mk := func(project, name, val string, extra map[string]any) vaultItem {
		body := map[string]any{"name": name, "value": val}
		for k, v := range extra {
			body[k] = v
		}
		path := "/secrets"
		if project != "" {
			path += "?project=" + project
		}
		var it vaultItem
		code, raw := e.vaultCall("POST", path, body, &it)
		all = append(all, raw)
		if code != 200 {
			t.Fatalf("create %s: %d %s", name, code, raw)
		}
		return it
	}
	run := mk(proj.ID, "RUN_KEY", vRun, nil) // default mode: on_demand
	var runRow struct {
		Mode    string `json:"mode"`
		Kittens bool   `json:"kittens"`
	}
	e.vaultCall("GET", "/secrets?project="+proj.ID, nil, nil)
	_, raw := e.vaultCall("POST", "/secrets?project="+proj.ID, map[string]any{"name": "MODE_PROBE", "mode": "nope"}, nil)
	if !strings.Contains(raw, "mode") {
		t.Fatalf("bad mode accepted: %s", raw)
	}
	mk("", "AUTO_KEY", vAuto, map[string]any{"mode": "auto"})
	// the helper's own env vars can never be shadowed by a vault secret (reserved MEOWSTRO_ prefix)
	for _, n := range []string{"MEOWSTRO_NODE_URL", "MEOWSTRO_CAT_TOKEN"} {
		if code, raw := e.vaultCall("POST", "/secrets?project="+proj.ID, map[string]any{"name": n, "value": "shadow-value-123"}, nil); code != 400 || !strings.Contains(raw, "reserved") {
			t.Errorf("%s accepted as a secret name: %d %s", n, code, raw)
		}
	}
	oth := mk(other.ID, "OTHER_KEY", vOther, nil)
	kit := mk(proj.ID, "KIT_KEY", vKit, map[string]any{"kittens": false})
	var list []json.RawMessage
	e.must("GET", "/secrets?project="+proj.ID, nil, &list)
	for _, r := range list {
		if strings.Contains(string(r), `"RUN_KEY"`) {
			json.Unmarshal(r, &runRow)
		}
	}
	if runRow.Mode != "on_demand" || !runRow.Kittens {
		t.Fatalf("defaults: %+v", runRow)
	}

	script := strings.Join([]string{
		taskScript("probe", `echo spawn=${RUN_KEY:-unset} auto=$AUTO_KEY kit=${KIT_KEY:-unset} tok=${MEOWSTRO_CAT_TOKEN:+set}; `+
			`meowstro secret get OTHER_KEY; echo other-rc=$?; meowstro secret get KIT_KEY; echo kit-rc=$?; meowstro secret get NO_SUCH_KEY; echo none-rc=$?; meowstro serve; echo serve-rc=$?`),
		taskScript("run", `meowstro secret run RUN_KEY --reason "deploy it" -- sh -c 'echo up=$(printf %s "$RUN_KEY" | tr a-z A-Z); exit 3'; echo after=${RUN_KEY:-unset}`),
		taskScript("rc", `meowstro secret run RUN_KEY -- sh -c 'exit 7'`),
		taskScript("get", `v=$(meowstro secret get RUN_KEY --reason inline); echo len=${#v}`),
		"tool list_secrets {}",
	}, "\n")
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID, "task": script}, &ag)

	_, out := e.endedTask(ag.ID, "probe")
	all = append(all, out)
	for _, want := range []string{"spawn=unset", "auto=‹secret:AUTO_KEY›", "kit=unset", "tok=set", "other-rc=125", "kit-rc=125", "none-rc=125", "OTHER_KEY denied: unknown", "KIT_KEY denied: kittens", "serve-rc=2"} {
		if !strings.Contains(out, want) {
			t.Errorf("probe output lacks %q: %q", want, out)
		}
	}
	tk, out := e.endedTask(ag.ID, "run")
	all = append(all, out)
	if !strings.Contains(out, "up="+strings.ToUpper(vRun)) || !strings.Contains(out, "after=unset") {
		t.Errorf("run output: %q", out)
	}
	if tk.ExitCode == nil || *tk.ExitCode != 0 { // the last command of the task is the echo
		t.Errorf("run task exit: %+v", tk.ExitCode)
	}
	tk, _ = e.endedTask(ag.ID, "rc")
	if tk.ExitCode == nil || *tk.ExitCode != 7 {
		t.Errorf("exit code not passed through: %+v", tk.ExitCode)
	}
	_, out = e.endedTask(ag.ID, "get")
	if !strings.Contains(out, fmt.Sprintf("len=%d", len(vRun))) {
		t.Errorf("get output: %q", out)
	}
	e.waitIdle(ag.ID)
	tr := e.transcript(ag.ID)
	all = append(all, tr)
	if !strings.Contains(tr, `\"mode\":\"on_demand\"`) || !strings.Contains(tr, "meowstro secret run") || strings.Contains(tr, `\"name\":\"KIT_KEY\"`) {
		t.Errorf("list_secrets: %s", tr)
	}

	// access log: granted with the reason; the other project's secret shows the attempt; kittens denied
	acc1 := e.secretAccess(run.ID) // the three tasks run concurrently: any order
	reasons := map[string]bool{}
	for _, a := range acc1 {
		if a.Outcome != "granted" || a.AgentName != ag.Name || a.Asked {
			t.Errorf("RUN_KEY entry: %+v", a)
		}
		reasons[a.Reason] = true
	}
	if len(acc1) != 3 || !reasons["deploy it"] || !reasons["inline"] || !reasons[""] {
		t.Errorf("RUN_KEY access: %+v", acc1)
	}
	if a := e.secretAccess(oth.ID); len(a) != 1 || a[0].Outcome != "denied" || a[0].Why != "scope" {
		t.Errorf("OTHER_KEY access: %+v", a)
	}
	if a := e.secretAccess(kit.ID); len(a) != 1 || a[0].Outcome != "denied" || a[0].Why != "kittens" {
		t.Errorf("KIT_KEY access: %+v", a)
	}

	// a Purrvisor (primary project = proj) may have the kittens=false secret
	var pv store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "purrvisor", "project_ids": []string{proj.ID}, "account_id": acc.ID,
		"task": taskScript("pv", `v=$(meowstro secret get KIT_KEY); echo pv-len=${#v}`)}, &pv)
	_, out = e.endedTask(pv.ID, "pv")
	if !strings.Contains(out, fmt.Sprintf("pv-len=%d", len(vKit))) {
		t.Errorf("purrvisor get: %q", out)
	}
	if a := e.secretAccess(kit.ID); len(a) != 2 || a[0].Outcome != "granted" {
		t.Errorf("KIT_KEY access after the Purrvisor: %+v", a)
	}

	// the endpoint fails closed: no token, a wrong one, the node's own token
	for _, authz := range []string{"", "Bearer nope", "Bearer " + e.tok} {
		code, body := e.raw("POST", "/cat/secrets", authz, []byte(`{"names":["RUN_KEY"]}`))
		all = append(all, body)
		if code != 401 {
			t.Errorf("POST /cat/secrets with %q: %d %s", authz, code, body)
		}
	}

	for _, v := range []string{vRun, vAuto, vOther, vKit} {
		if hits := e.dbHasText(v); len(hits) != 0 {
			t.Errorf("value %q in the database outside the sealed table: %v", v, hits)
		}
		if strings.Contains(logs.String(), v) {
			t.Errorf("value %q in the node log", v)
		}
		for _, r := range all {
			if strings.Contains(r, v) {
				t.Errorf("value %q in a response/transcript/output: %.300s", v, r)
			}
		}
	}
	if e.count(`SELECT COUNT(*) FROM event WHERE type='secrets.accessed'`) == 0 {
		t.Error("no secrets.accessed event")
	}
}

// mode ask: the helper waits for the user's Allow; without an answer it is denied after the timeout.
func TestVaultAskApprovedAndTimedOut(t *testing.T) {
	e := newEnv(t)
	e.withSecretHelper()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "ask"}, &proj)
	const vAsk = "ask-value-mno345pqr"
	var s vaultItem
	e.must("POST", "/secrets?project="+proj.ID, map[string]any{"name": "ASK_KEY", "value": vAsk, "mode": "ask"}, &s)

	seen := map[string]bool{}
	openApproval := func() store.FeedItem { // a NEW open approval for ASK_KEY (never one of an earlier fetch)
		var f store.FeedItem
		eventually(t, "approval Hairball", func() bool {
			var items []store.FeedItem
			e.must("GET", "/feed?state=open", nil, &items)
			for _, it := range items {
				if it.Kind == "approval" && strings.Contains(it.Title, "ASK_KEY") && !seen[it.ID] {
					f = it
					seen[it.ID] = true
					return true
				}
			}
			return false
		})
		return f
	}
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": taskScript("ask", `meowstro secret run ASK_KEY --reason "release build" -- sh -c 'echo up=$(printf %s "$ASK_KEY" | tr a-z A-Z)'`)}, &ag)
	f := openApproval()
	if !strings.Contains(f.Body, "release build") || strings.Contains(f.Body, vAsk) {
		t.Errorf("approval body: %q", f.Body)
	}
	var waiting store.Agent
	e.must("GET", "/agents/"+ag.ID, nil, &waiting)
	if waiting.Status == "waiting" {
		t.Errorf("a secret ask must not flip the cat to waiting (AnswerFeed would then idle a working cat)")
	}
	e.must("POST", "/feed/"+f.ID+"/answer", map[string]string{"answer": "Allow"}, nil)
	_, out := e.endedTask(ag.ID, "ask")
	if !strings.Contains(out, "up="+strings.ToUpper(vAsk)) || !strings.Contains(out, "waiting for approval of ASK_KEY (up to 5 min)") {
		t.Fatalf("approved run: %q", out)
	}
	if a := e.secretAccess(s.ID); len(a) != 1 || a[0].Outcome != "granted" || !a[0].Asked {
		t.Fatalf("access after approval: %+v", a)
	}

	// nobody answers: denied after the timeout and the Hairball is closed
	e.m.SetVaultAskTimeout(700 * time.Millisecond)
	e.waitIdle(ag.ID)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": taskScript("ask2", `meowstro secret get ASK_KEY; echo rc=$?`)}, nil)
	f2 := openApproval()
	_, out = e.endedTask(ag.ID, "ask2")
	if !strings.Contains(out, "rc=125") || !strings.Contains(out, "timeout") || !strings.Contains(out, "6+ min") {
		t.Fatalf("timed-out ask: %q", out)
	}
	fi, _ := e.m.DB.GetFeedItem(context.Background(), f2.ID)
	if fi.State == "open" {
		t.Errorf("the Hairball of a timed-out ask is still open: %+v", fi)
	}
	if a := e.secretAccess(s.ID); len(a) != 2 || a[0].Outcome != "denied" || !a[0].Asked || a[0].Why != "timeout" {
		t.Fatalf("access after the timeout: %+v", a)
	}
	// a Deny answer is a denial too
	e.m.SetVaultAskTimeout(time.Minute)
	e.waitIdle(ag.ID)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": taskScript("ask3", `meowstro secret get ASK_KEY; echo rc=$?`)}, nil)
	f3 := openApproval()
	e.must("POST", "/feed/"+f3.ID+"/answer", map[string]string{"answer": "Deny"}, nil)
	_, out = e.endedTask(ag.ID, "ask3")
	if !strings.Contains(out, "rc=125") || !strings.Contains(out, "refused") {
		t.Fatalf("denied ask: %q", out)
	}
	// the helper goes away while the user has not answered (killed, a shell tool timeout): the Hairball is closed
	// and the fetch is logged as abandoned
	e.waitIdle(ag.ID)
	e.must("POST", "/agents/"+ag.ID+"/messages", map[string]string{"text": taskScript("ask4", `meowstro secret get ASK_KEY; echo rc=$?`)}, nil)
	f4 := openApproval()
	var tasks []store.Task
	e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &tasks)
	for _, tk := range tasks {
		if tk.Name == "ask4" {
			e.must("POST", "/tasks/"+tk.ID+"/stop", nil, nil)
		}
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		a := e.secretAccess(s.ID)
		fi, _ := e.m.DB.GetFeedItem(context.Background(), f4.ID)
		if len(a) == 4 && a[0].Why == "abandoned" && a[0].Asked && fi.State != "open" {
			break
		}
		if time.Now().After(deadline) {
			var tk []store.Task
			e.must("GET", "/agents/"+ag.ID+"/tasks", nil, &tk)
			t.Fatalf("abandoned ask not logged/closed: access=%+v feed=%s tasks=%+v", a, fi.State, tk)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if hits := e.dbHasText(vAsk); len(hits) != 0 {
		t.Errorf("value in the database: %v", hits)
	}
}

// Revocation is immediate: one running process fetches, the secret is deleted (or hidden), the same process is
// refused on its next fetch. The node is the source of truth, not the env the process started with.
func TestVaultRevokedMidSession(t *testing.T) {
	e := newEnv(t)
	e.withSecretHelper()
	var acc store.Account
	e.must("POST", "/accounts", map[string]any{"provider": "fake", "label": "fake"}, &acc)
	var proj store.Project
	e.must("POST", "/projects", map[string]any{"name": "rev"}, &proj)
	var del, hide vaultItem
	e.must("POST", "/secrets?project="+proj.ID, map[string]any{"name": "REV_KEY", "value": "revoke-value-stu678vwx"}, &del)
	e.must("POST", "/secrets", map[string]any{"name": "HIDE_KEY", "value": "hidden-value-yza901bcd"}, &hide)
	gate := filepath.Join(t.TempDir(), "go")
	var ag store.Agent
	e.must("POST", "/agents", map[string]any{"kind": "agent", "project_id": proj.ID, "account_id": acc.ID,
		"task": taskScript("rev", `meowstro secret get REV_KEY >/dev/null && meowstro secret get HIDE_KEY >/dev/null && echo first-ok; `+
			`while [ ! -f '`+gate+`' ]; do sleep 0.1; done; meowstro secret get REV_KEY; echo rev-rc=$?; meowstro secret get HIDE_KEY; echo hide-rc=$?`)}, &ag)
	eventually(t, "first fetches", func() bool { return len(e.secretAccess(del.ID)) == 1 && len(e.secretAccess(hide.ID)) == 1 })
	e.must("DELETE", "/secrets/"+del.ID, nil, nil)
	e.must("PUT", "/secrets/"+hide.ID, map[string]any{"expose": false}, nil)
	os.WriteFile(gate, nil, 0o644)
	_, out := e.endedTask(ag.ID, "rev")
	for _, want := range []string{"first-ok", "rev-rc=125", "REV_KEY denied: unknown", "hide-rc=125", "HIDE_KEY denied: not_exposed"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q: %q", want, out)
		}
	}
	if a := e.secretAccess(hide.ID); len(a) != 2 || a[0].Outcome != "denied" || a[0].Why != "not_exposed" {
		t.Errorf("HIDE_KEY access: %+v", a)
	}
}
