package core

import (
	"path/filepath"
	"testing"

	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store/storetest"
)

// noDocker is the Config.DockerProbe of the test managers: it skips running `docker info` on every node start.
// The managers of restart_test.go and prune_backups_test.go leave it nil, so the real probe still runs.
func noDocker() bool { return false }

// The capabilities probe asks Config.DockerProbe when it is set; its answer is what Caps reports.
func TestDockerProbeSeam(t *testing.T) {
	t.Parallel()
	const avail = "docker available but not enabled for agents (use --docker=host|isolated)"
	for _, works := range []bool{false, true} {
		dir := t.TempDir()
		db, err := storetest.Open(filepath.Join(dir, "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		m, err := New(Config{DataDir: dir, NodeName: "test", Version: "test", DockerProbe: func() bool { return works }}, db, events.New(db))
		if err != nil {
			t.Fatal(err)
		}
		if got := m.Caps.Docker.Detail == avail; got != works || m.Caps.Docker.Mode != "none" {
			t.Fatalf("probe %v: caps %+v", works, m.Caps.Docker)
		}
	}
}
