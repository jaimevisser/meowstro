// Command meowstro runs a Meowstro node.
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/storage"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/api"
	"github.com/jaimevisser/meowstro/backend/internal/auth"
	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func defaultDataDir() string {
	if d := os.Getenv("MEOWSTRO_DATA"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Meowstro")
	}
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "meowstro")
	}
	return filepath.Join(home, ".local", "share", "meowstro")
}

type options struct {
	stateDir, accountsDir, defaultDir, storageErr string
	configurable                                  bool
	dataSet                                       bool
	data, listen, name, docker, publicURL         string
	oidcIssuer, oidcClient, oidcGroup             string
	noLocalToken, showVersion                     bool
}

func parseFlags(args []string) options {
	var o options
	host, _ := os.Hostname()
	fs := flag.NewFlagSet("meowstro", flag.ExitOnError)
	fs.StringVar(&o.data, "data", defaultDataDir(), "data directory (SQLite, repos, worktrees, account homes) [MEOWSTRO_DATA]")
	fs.StringVar(&o.listen, "listen", env("MEOWSTRO_LISTEN", "127.0.0.1:7777"), "listen address [MEOWSTRO_LISTEN]")
	fs.StringVar(&o.name, "name", env("MEOWSTRO_NAME", host), "node name [MEOWSTRO_NAME]")
	fs.StringVar(&o.docker, "docker", env("MEOWSTRO_DOCKER", "none"), "docker for agents: none|host|isolated [MEOWSTRO_DOCKER]")
	fs.StringVar(&o.publicURL, "mcp-url", env("MEOWSTRO_MCP_URL", ""), "base URL agents use to reach this node's MCP endpoint (default http://127.0.0.1:<port>)")
	fs.StringVar(&o.oidcIssuer, "oidc-issuer", env("MEOWSTRO_OIDC_ISSUER", ""), "OIDC issuer URL, e.g. your Authentik application [MEOWSTRO_OIDC_ISSUER]")
	fs.StringVar(&o.oidcClient, "oidc-client-id", env("MEOWSTRO_OIDC_CLIENT_ID", ""), "OIDC client id (expected audience) [MEOWSTRO_OIDC_CLIENT_ID]")
	fs.StringVar(&o.oidcGroup, "oidc-group", env("MEOWSTRO_OIDC_GROUP", ""), "required group claim value [MEOWSTRO_OIDC_GROUP]")
	fs.BoolVar(&o.noLocalToken, "no-local-token", env("MEOWSTRO_NO_LOCAL_TOKEN", "") != "", "disable the local token (OIDC only) [MEOWSTRO_NO_LOCAL_TOKEN]")
	fs.BoolVar(&o.showVersion, "version", false, "print version")
	fs.Parse(args)
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "data" {
			o.dataSet = true
		}
	})
	return o
}

// resolveStorage picks the data directory: --data / MEOWSTRO_DATA win; otherwise the location chosen in the app
// (storage pointer in the default dir), executing a pending move first.
func resolveStorage(o *options) {
	o.defaultDir = defaultDataDir()
	explicit := ""
	if os.Getenv("MEOWSTRO_DATA") != "" || o.dataSet {
		explicit = o.data
	}
	l := storage.Resolve(o.defaultDir, explicit)
	o.data, o.stateDir, o.accountsDir, o.configurable, o.storageErr = l.Data, l.State, l.Accounts, l.Configurable, l.LastError
}

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	o := parseFlags(args)
	if !o.showVersion {
		resolveStorage(&o)
	}
	if o.showVersion {
		fmt.Println(version)
		return
	}
	switch cmd {
	case "serve":
		setupLogging(o.stateDir)
		if err := runApp(o); err != nil {
			slog.Error("fatal", "err", err)
			os.Exit(1)
		}
	case "token":
		if err := os.MkdirAll(o.stateDir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		t, err := auth.LoadLocalToken(filepath.Join(o.stateDir, "local-token"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(t)
	default:
		fmt.Fprintf(os.Stderr, "usage: meowstro [serve|token] [flags]\n")
		os.Exit(2)
	}
}

// serve runs the node until interrupted. started (optional) is called with the listen address.
func serve(o options, started func(addr string)) error {
	if err := os.MkdirAll(o.data, 0o755); err != nil {
		return err
	}
	db, err := store.Open(filepath.Join(o.data, "meowstro.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	bus := events.New(db)

	_, port, err := net.SplitHostPort(o.listen)
	if err != nil {
		return fmt.Errorf("invalid --listen: %w", err)
	}
	mcpBase := o.publicURL
	if mcpBase == "" {
		mcpBase = "http://127.0.0.1:" + port
	}
	m, err := core.New(core.Config{DataDir: o.data, NodeName: o.name, MCPBase: mcpBase, DockerMode: o.docker, Version: version,
		StateDir: o.stateDir, AccountsDir: o.accountsDir, DefaultDir: o.defaultDir, Configurable: o.configurable, StorageError: o.storageErr, Restart: restartSelf}, db, bus)
	if err != nil {
		return err
	}
	defer m.Close()

	acfg := auth.Config{OIDCIssuer: o.oidcIssuer, OIDCClientID: o.oidcClient, OIDCGroup: o.oidcGroup}
	if !o.noLocalToken || o.oidcIssuer == "" {
		tok, err := auth.LoadLocalToken(filepath.Join(o.stateDir, "local-token"))
		if err != nil {
			return err
		}
		acfg.LocalToken = tok
	}
	srv := &http.Server{Addr: o.listen, Handler: api.New(m, auth.New(acfg)).Handler(), ReadHeaderTimeout: 10 * time.Second}
	ln, err := net.Listen("tcp", o.listen)
	if err != nil {
		return err
	}
	slog.Info("meowstro node started", "version", version, "name", o.name, "node_id", m.NodeID, "listen", ln.Addr().String(), "data", o.data,
		"docker", m.Caps.Docker.Mode, "oidc", o.oidcIssuer != "", "local_token_file", filepath.Join(o.stateDir, "local-token"))

	if started != nil {
		started(ln.Addr().String())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
	case err := <-errc:
		return err
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

// restartSelf replaces the process with a fresh copy of itself (used after a storage move is scheduled).
func restartSelf() {
	exe, err := os.Executable()
	if err != nil {
		slog.Error("restart", "err", err)
		return
	}
	slog.Info("restarting node")
	if err := syscall.Exec(exe, os.Args, os.Environ()); err != nil {
		slog.Error("restart", "err", err)
	}
}

// setupLogging also writes logs to <state dir>/node.log (kept to the last ~5 MB) so problems
// of a node that runs as a login item can be diagnosed afterwards.
func setupLogging(dir string) {
	if dir == "" {
		return
	}
	path := filepath.Join(dir, "node.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 5<<20 {
		os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(os.Stderr, f), &slog.HandlerOptions{Level: slog.LevelInfo})))
}
