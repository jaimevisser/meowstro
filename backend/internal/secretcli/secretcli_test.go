package secretcli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"run", "A", "B", "--", "sh", "-c", "x"}, true},
		{[]string{"run", "A", "--reason", "why", "--", "env"}, true},
		{[]string{"run", "A", "--reason=why", "--", "env"}, true},
		{[]string{"get", "A", "-r", "why"}, true},
		{[]string{"get", "A", "B"}, false},
		{[]string{"get", "A", "--", "x"}, false},
		{[]string{"run", "A"}, false},
		{[]string{"run", "--", "env"}, false},
		{[]string{"run", "A", "--weird", "--", "env"}, false},
		{[]string{"serve"}, false},
		{nil, false},
	} {
		if _, err := parse(c.args); (err == nil) != c.ok {
			t.Errorf("%v: err=%v", c.args, err)
		}
	}
	p, _ := parse([]string{"run", "A", "--reason", "r", "--", "cmd", "--reason", "x"})
	if p.reason != "r" || len(p.names) != 1 || strings.Join(p.cmd, " ") != "cmd --reason x" {
		t.Fatalf("flags after -- belong to the command: %+v", p)
	}
}

func TestRunAndGet(t *testing.T) {
	var got struct {
		Names           []string
		Reason, Command string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cat/secrets" || r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"unknown cat token"}}`))
			return
		}
		var in struct {
			Names           []string
			Reason, Command string
			Probe           bool
		}
		json.NewDecoder(r.Body).Decode(&in)
		if in.Probe {
			ask := []string{}
			for _, n := range in.Names {
				if strings.HasPrefix(n, "ASK") {
					ask = append(ask, n)
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"ask": ask})
			return
		}
		got.Names, got.Reason, got.Command = in.Names, in.Reason, in.Command
		if got.Names[0] == "ASK_LATE" {
			w.WriteHeader(403)
			w.Write([]byte(`{"error":{"code":"timeout","message":"secret ASK_LATE denied: timeout","name":"ASK_LATE"}}`))
			return
		}
		if got.Names[0] == "NOPE" {
			w.WriteHeader(403)
			w.Write([]byte(`{"error":{"code":"unknown","message":"secret NOPE denied: unknown","name":"NOPE"}}`))
			return
		}
		out := []map[string]string{}
		for _, n := range got.Names {
			out = append(out, map[string]string{"name": n, "value": "v-" + n})
		}
		json.NewEncoder(w).Encode(map[string]any{"secrets": out})
	}))
	defer srv.Close()
	vars := map[string]string{"MEOWSTRO_NODE_URL": srv.URL, "MEOWSTRO_CAT_TOKEN": "tok"}
	io := func(out, errb *bytes.Buffer) IO {
		return IO{Getenv: func(k string) string { return vars[k] }, Environ: func() []string { return append(os.Environ(), "A=old") },
			Stdin: strings.NewReader(""), Stdout: out, Stderr: errb}
	}
	var out, errb bytes.Buffer
	if rc := Run([]string{"get", "A", "--reason", "why"}, io(&out, &errb)); rc != 0 || out.String() != "v-A" || got.Reason != "why" {
		t.Fatalf("get: rc=%d out=%q err=%q got=%+v", rc, out.String(), errb.String(), got)
	}
	out.Reset()
	rc := Run([]string{"run", "A", "B", "--", "sh", "-c", `printf '%s %s' "$A" "$B"; exit 4`}, io(&out, &errb))
	if rc != 4 || out.String() != "v-A v-B" || !strings.Contains(got.Command, "sh -c") {
		t.Fatalf("run: rc=%d out=%q got=%+v", rc, out.String(), got)
	}
	out.Reset()
	errb.Reset()
	if rc := Run([]string{"get", "NOPE"}, io(&out, &errb)); rc != ExitFailed || !strings.Contains(errb.String(), "denied: unknown") || out.Len() != 0 {
		t.Fatalf("denied: rc=%d err=%q", rc, errb.String())
	}
	errb.Reset()
	if rc := Run([]string{"get", "ASK_ME"}, io(&out, &errb)); rc != 0 || !strings.Contains(errb.String(), "waiting for approval of ASK_ME (up to 5 min)") ||
		!strings.Contains(errb.String(), "task_start") {
		t.Fatalf("ask notice: rc=%d err=%q", rc, errb.String())
	}
	errb.Reset()
	if rc := Run([]string{"get", "A"}, io(&out, &errb)); rc != 0 || errb.Len() != 0 {
		t.Fatalf("no notice without an ask secret: %q", errb.String())
	}
	errb.Reset()
	if rc := Run([]string{"get", "ASK_LATE"}, io(&out, &errb)); rc != ExitFailed || strings.Count(errb.String(), "task_start") != 2 {
		t.Fatalf("a timed-out ask repeats the hint: rc=%d err=%q", rc, errb.String())
	}
	if rc := Run([]string{"run", "A", "--", "no-such-command-xyz"}, io(&out, &errb)); rc != ExitNotFound {
		t.Fatalf("missing command: rc=%d", rc)
	}
	vars["MEOWSTRO_CAT_TOKEN"] = "bad"
	errb.Reset()
	if rc := Run([]string{"get", "A"}, io(&out, &errb)); rc != ExitFailed || !strings.Contains(errb.String(), "unknown cat token") {
		t.Fatalf("bad token: rc=%d err=%q", rc, errb.String())
	}
	delete(vars, "MEOWSTRO_NODE_URL")
	if rc := Run([]string{"get", "A"}, io(&out, &errb)); rc != ExitFailed {
		t.Fatalf("outside a cat: rc=%d", rc)
	}
	if rc := Run([]string{"bogus"}, io(&out, &errb)); rc != ExitUsage {
		t.Fatalf("usage: rc=%d", rc)
	}
}
