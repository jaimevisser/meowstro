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
	"github.com/jaimevisser/meowstro/backend/internal/core/keepawake"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"github.com/jaimevisser/meowstro/backend/internal/secretcli"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// pairingKeyFile holds the key other nodes use to pair with this one (separate from the local app token and from node.key,
// which encrypts secrets at rest and never leaves the node).
const pairingKeyFile = "pairing-key"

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
	stateDir, accountsDir, oldAccountsDir, defaultDir, storageErr string
	configurable                                                  bool
	dataSet                                                       bool
	data, listen, name, docker, publicURL                         string
	oidcIssuer, oidcClient, oidcGroup                             string
	noLocalToken, noPairingKey, showVersion                       bool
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
	fs.BoolVar(&o.noPairingKey, "no-pairing-key", env("MEOWSTRO_NO_PAIRING_KEY", "") != "", "do not accept the pairing key (other nodes cannot pair; OIDC only) [MEOWSTRO_NO_PAIRING_KEY]")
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
	o.data, o.stateDir, o.accountsDir, o.oldAccountsDir, o.configurable, o.storageErr = l.Data, l.State, l.Accounts, l.OldAccounts, l.Configurable, l.LastError
}

// selfExe is this binary's resolved path: cats run it as `meowstro secret` through a wrapper on their PATH.
func selfExe() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

func main() {
	// `meowstro secret ...` is the cats' on-demand vault helper: no flags, no storage, no logging setup
	if len(os.Args) > 1 && os.Args[1] == "secret" {
		os.Exit(secretcli.Main(os.Args[2:]))
	}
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
	case "pair":
		// Prints what another node needs to pair with this one: the pairing key (created on first use).
		if o.noPairingKey {
			fmt.Fprintln(os.Stderr, "pairing is disabled (--no-pairing-key)")
			os.Exit(1)
		}
		if err := os.MkdirAll(o.stateDir, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		k, err := auth.LoadSecretFile(filepath.Join(o.stateDir, pairingKeyFile))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(k)
		fmt.Fprintf(os.Stderr, "Pairing key for this node. On the other node: Settings -> Cat trees -> Add, with this node's URL (listening on %s) and this key.\n", o.listen)
	case "repair":
		// For a data dir that was moved or restored by hand: re-point repos and worktrees and relink git. Stop the node first.
		rep, err := storage.Repair(o.data)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("data dir %s: %d repo path(s) and %d worktree path(s) updated", o.data, rep.Repos, rep.Worktrees)
		if len(rep.OldRoots) > 0 {
			fmt.Printf(" (were under %s)", strings.Join(rep.OldRoots, ", "))
		}
		fmt.Println("; git worktree links relinked")
	default:
		fmt.Fprintf(os.Stderr, "usage: meowstro [serve|token|pair|repair] [flags] | meowstro secret ...\n")
		os.Exit(2)
	}
}

// serve runs the node until interrupted. started (optional) is called with the listen address.
func serve(o options, started func(addr string)) error {
	if err := os.MkdirAll(o.data, 0o755); err != nil {
		return err
	}
	// A data dir moved or restored by hand keeps stale absolute paths (repos, worktrees); fix them before anything uses them.
	if rep, err := storage.Repair(o.data); err != nil {
		slog.Warn("path repair failed (run `meowstro repair` for details)", "err", err)
	} else if rep.Repos+rep.Worktrees > 0 {
		slog.Info("data dir moved: repaired stored paths", "repos", rep.Repos, "worktrees", rep.Worktrees, "from", rep.OldRoots)
	}
	db, err := store.Open(filepath.Join(o.data, "meowstro.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	// account homes copied to <data>/accounts: re-point the paths recorded for the old location
	if n, err := storage.FixAccountHomes(db.DB, o.oldAccountsDir, o.accountsDir); err != nil {
		slog.Warn("could not update account home paths", "err", err)
	} else if n > 0 {
		slog.Info("account home paths updated", "accounts", n, "to", o.accountsDir)
	}
	if labels, err := storage.MarkLoginsLoggedOut(db.DB, o.accountsDir); err != nil {
		slog.Warn("could not check logins after the account homes moved", "err", err)
	} else if len(labels) > 0 {
		slog.Warn("account homes moved to the data folder: these browser-login accounts must log in again (the keychain credential is tied to the old folder path)", "accounts", labels)
	}
	// id-named repos/work/scratch folders of the old layout get the names the user sees (idempotent, before any cat starts)
	if rep, err := storage.MigrateNames(o.data, db.DB); err != nil {
		slog.Warn("could not rename data folders to project/cat names", "err", err)
	} else if rep.Repos+rep.Worktrees+rep.Scratch > 0 {
		slog.Info("data folders renamed to project/cat names", "repos", rep.Repos, "worktrees", rep.Worktrees, "scratch", rep.Scratch)
	}
	bus := events.New(db)

	_, port, err := net.SplitHostPort(o.listen)
	if err != nil {
		return fmt.Errorf("invalid --listen: %w", err)
	}
	mcpBase := o.publicURL
	if mcpBase == "" {
		mcpBase = "http://127.0.0.1:" + port
	}
	m, err := core.New(core.Config{DataDir: o.data, NodeName: o.name, MCPBase: mcpBase, ListenAddr: o.listen, DockerMode: o.docker, Version: version,
		StateDir: o.stateDir, AccountsDir: o.accountsDir, DefaultDir: o.defaultDir, Configurable: o.configurable, StorageError: o.storageErr, Restart: restartSelf, App: appControl(), Exit: os.Exit, StartBoops: true, WorktreeSweeper: true, KeepAwake: keepawake.Caffeinate(),
		SecretHelper: selfExe()}, db, bus)
	if err != nil {
		return err
	}
	defer m.Close()

	acfg := auth.Config{OIDCIssuer: o.oidcIssuer, OIDCClientID: o.oidcClient, OIDCGroup: o.oidcGroup, PairingFile: filepath.Join(o.stateDir, pairingKeyFile)}
	if !o.noPairingKey {
		_, statErr := os.Stat(acfg.PairingFile)
		k, err := auth.LoadSecretFile(acfg.PairingFile)
		if err != nil {
			return err
		}
		acfg.PairingKey = k
		if statErr != nil { // first start: tell a headless operator how to get the key
			slog.Info("pairing key created; show it with `meowstro pair` (in Docker: `docker compose exec meowstro meowstro pair`) and add this node from another one with its URL and that key", "file", acfg.PairingFile)
		}
	}
	if !o.noLocalToken || o.oidcIssuer == "" {
		tok, err := auth.LoadLocalToken(filepath.Join(o.stateDir, "local-token"))
		if err != nil {
			return err
		}
		acfg.LocalToken = tok
	}
	authn := auth.New(acfg)
	if !auth.IsLoopback(o.listen) && !authn.Enabled() {
		return fmt.Errorf("refusing to listen on %s without any credential: enable the local token, the pairing key or OIDC", o.listen)
	}
	srv := &http.Server{Addr: o.listen, Handler: api.New(m, authn).Handler(), ReadHeaderTimeout: 10 * time.Second}
	ln, err := net.Listen("tcp", o.listen)
	if err != nil {
		return err
	}
	slog.Info("meowstro node started", "version", version, "name", o.name, "node_id", m.NodeID, "listen", ln.Addr().String(), "data", o.data,
		"docker", m.Caps.Docker.Mode, "oidc", o.oidcIssuer != "", "local_token_file", filepath.Join(o.stateDir, "local-token"),
		"pairing", !o.noPairingKey, "pairing_key_file", acfg.PairingFile)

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
