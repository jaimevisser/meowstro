package core

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

func TestObservedChecks(t *testing.T) {
	t.Parallel()
	code := 3
	tasks := []store.Task{
		{ID: "old", Name: "lint", State: "exited", ExitCode: &code, StartedAt: 100},
		{ID: "run", Name: "serve", State: "running", StartedAt: 200},
		{ID: "new", Name: "test", State: "killed", StartedAt: 300},
	}
	checks, unavailable := observedChecks(tasks, nil)
	if unavailable != "" || len(checks) != 2 || checks[0].TaskID != "new" || checks[1].TaskID != "old" || checks[1].ExitCode == nil {
		t.Fatalf("checks %+v unavailable %q", checks, unavailable)
	}
	// a read error is reported as unavailable, never as an empty list
	checks, unavailable = observedChecks(nil, errors.New("db down"))
	if unavailable == "" || checks == nil || len(checks) != 0 {
		t.Fatalf("read error: checks %#v unavailable %q", checks, unavailable)
	}
	// a check's JSON carries no command text, so a secret in one cannot leak through evidence
	b, _ := json.Marshal(CheckRun{TaskID: "t", State: "exited"})
	if strings.Contains(string(b), "command") || strings.Contains(string(b), "name") {
		t.Fatalf("check exposes a command: %s", b)
	}
}
