// Package secretcli is `meowstro secret`, the helper a cat uses to fetch vault secrets on demand
// (docs/api.md "On-demand secrets"). It talks to the node it runs under ($MEOWSTRO_NODE_URL, POST /cat/secrets)
// with the cat's secrets token ($MEOWSTRO_CAT_TOKEN), and never puts a value on argv, in a URL or in an error.
package secretcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// Exit codes of the helper itself; `run` otherwise passes the command's own exit code through.
const (
	ExitUsage    = 2   // bad arguments
	ExitFailed   = 125 // denied, unknown, node unreachable (like env(1)/docker run)
	ExitNotExec  = 126 // the command cannot be executed
	ExitNotFound = 127 // the command was not found
)

const usage = `usage:
  meowstro secret run NAME [NAME..] [--reason TEXT] -- cmd [args]   run cmd with the secrets in its env only
  meowstro secret get NAME [--reason TEXT]                          print the value (for $(...))
Secrets in mode "ask" wait until the user allows them. Exit 125 when a secret is denied.
`

// IO is what the helper reads and writes (os.* in the real binary, buffers in tests).
type IO struct {
	Getenv  func(string) string
	Environ func() []string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
}

// Main runs `meowstro secret <args>` and returns the exit code.
func Main(args []string) int {
	return Run(args, IO{Getenv: os.Getenv, Environ: os.Environ, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
}

type parsed struct {
	sub, reason string
	names, cmd  []string
}

func parse(args []string) (parsed, error) {
	var p parsed
	if len(args) == 0 {
		return p, errors.New("missing subcommand")
	}
	p.sub, args = args[0], args[1:]
	if p.sub != "run" && p.sub != "get" {
		return p, fmt.Errorf("unknown subcommand %q", p.sub)
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			p.cmd = args[i+1:]
			i = len(args)
		case a == "--reason" || a == "-r":
			if i+1 >= len(args) {
				return p, errors.New("--reason needs a value")
			}
			p.reason = args[i+1]
			i++
		case strings.HasPrefix(a, "--reason="):
			p.reason = strings.TrimPrefix(a, "--reason=")
		case strings.HasPrefix(a, "-"):
			return p, fmt.Errorf("unknown flag %q", a)
		default:
			p.names = append(p.names, a)
		}
	}
	switch {
	case len(p.names) == 0:
		return p, errors.New("give at least one secret name")
	case p.sub == "get" && len(p.names) != 1:
		return p, errors.New("get takes exactly one name")
	case p.sub == "get" && p.cmd != nil:
		return p, errors.New("get does not run a command (use run)")
	case p.sub == "run" && len(p.cmd) == 0:
		return p, errors.New("run needs -- and a command")
	}
	return p, nil
}

// Run is Main with injectable IO.
func Run(args []string, io IO) int {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Fprint(io.Stdout, usage)
		return 0
	}
	p, err := parse(args)
	if err != nil {
		fmt.Fprintf(io.Stderr, "meowstro secret: %v\n%s", err, usage)
		return ExitUsage
	}
	command := ""
	if p.sub == "run" {
		command = strings.Join(p.cmd, " ")
		if len(command) > 300 {
			command = command[:300] + "…"
		}
	}
	// say at once when the user must allow a secret: the call blocks until then (up to 5 min), and a shell tool with
	// a short timeout would otherwise kill it without a word
	if ask, err := probe(io.Getenv, p.names); err == nil && len(ask) > 0 {
		fmt.Fprintf(io.Stderr, "meowstro secret: waiting for approval of %s (up to 5 min). %s\n", strings.Join(ask, ", "), askHint)
	}
	vals, err := fetch(io.Getenv, p.names, p.reason, command)
	if err != nil {
		fmt.Fprintf(io.Stderr, "meowstro secret: %v\n", err)
		var de deniedErr
		if errors.As(err, &de) && (de.code == "timeout" || de.code == "abandoned" || de.code == "refused") {
			fmt.Fprintf(io.Stderr, "meowstro secret: %s\n", askHint)
		}
		return ExitFailed
	}
	if p.sub == "get" {
		fmt.Fprint(io.Stdout, vals[p.names[0]])
		return 0
	}
	return runCmd(p.cmd, childEnv(io.Environ(), vals), io)
}

// childEnv is env with the fetched secrets set (replacing any same-named entry).
func childEnv(env []string, vals map[string]string) []string {
	out := make([]string, 0, len(env)+len(vals))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := vals[k]; !ok {
			out = append(out, kv)
		}
	}
	for k, v := range vals {
		out = append(out, k+"="+v)
	}
	return out
}

// askHint is how a cat keeps an ask-mode fetch alive long enough for the user to answer.
const askHint = "Ask-mode secrets wait up to 5 min for the user: run the command with task_start, or give your shell tool a timeout of 6+ min."

type apiErr struct {
	Error struct{ Code, Message, Name string } `json:"error"`
}

// deniedErr is the node's refusal: its message and code (never a value).
type deniedErr struct{ code, msg string }

func (e deniedErr) Error() string { return e.msg }

// call POSTs body to /cat/secrets and returns the 200 body.
func call(getenv func(string) string, body map[string]any, timeout time.Duration) ([]byte, error) {
	base, tok := strings.TrimRight(getenv("MEOWSTRO_NODE_URL"), "/"), getenv("MEOWSTRO_CAT_TOKEN")
	if base == "" || tok == "" {
		return nil, errors.New("MEOWSTRO_NODE_URL / MEOWSTRO_CAT_TOKEN are not set: run this inside a Meowstro cat (turn, task or terminal)")
	}
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/cat/secrets", bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("bad MEOWSTRO_NODE_URL")
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errors.New("cannot reach the node at " + base)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, errors.New("reading the node's answer failed")
	}
	if resp.StatusCode != http.StatusOK {
		var e apiErr
		if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
			return nil, deniedErr{e.Error.Code, e.Error.Message}
		}
		return nil, fmt.Errorf("the node answered %d", resp.StatusCode)
	}
	return raw, nil
}

// probe returns which of the names will wait for the user (mode ask). Best effort: an error means "don't know".
func probe(getenv func(string) string, names []string) ([]string, error) {
	raw, err := call(getenv, map[string]any{"names": names, "probe": true}, 10*time.Second)
	if err != nil {
		return nil, err
	}
	var out struct{ Ask []string }
	err = json.Unmarshal(raw, &out)
	return out.Ask, err
}

// fetch asks the node for the names, all or nothing.
func fetch(getenv func(string) string, names []string, reason, command string) (map[string]string, error) {
	// an "ask" secret waits for the user (the node denies after its timeout); this is only a backstop
	raw, err := call(getenv, map[string]any{"names": names, "reason": reason, "command": command}, 15*time.Minute)
	if err != nil {
		return nil, err
	}
	var ok struct {
		Secrets []struct{ Name, Value string } `json:"secrets"`
	}
	if err := json.Unmarshal(raw, &ok); err != nil {
		return nil, errors.New("unreadable answer from the node")
	}
	out := map[string]string{}
	for _, s := range ok.Secrets {
		out[s.Name] = s.Value
	}
	for _, n := range names {
		if _, have := out[n]; !have {
			return nil, fmt.Errorf("the node did not return %s", n)
		}
	}
	return out, nil
}

// runCmd starts the command with env, forwards the usual termination signals and returns its exit code
// (128+signal when it was killed by one).
func runCmd(argv, env []string, io IO) int {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		fmt.Fprintf(io.Stderr, "meowstro secret: %s: command not found\n", argv[0])
		return ExitNotFound
	}
	c := exec.Command(path, argv[1:]...)
	c.Args[0] = argv[0]
	c.Env, c.Stdin, c.Stdout, c.Stderr = env, io.Stdin, io.Stdout, io.Stderr
	if err := c.Start(); err != nil {
		fmt.Fprintf(io.Stderr, "meowstro secret: %s: cannot execute\n", argv[0])
		return ExitNotExec
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				c.Process.Signal(s)
			case <-done:
				return
			}
		}
	}()
	err = c.Wait()
	close(done)
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return ExitFailed
}
