package core

import (
	"os"
	"os/exec"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const ptyBacklog = 256 << 10

// PTY is a running pseudo-terminal process with a replayable output tail and live subscribers.
type PTY struct {
	ptmx *os.File
	cmd  *exec.Cmd

	mu     sync.Mutex
	tail   []byte
	subs   map[chan []byte]struct{}
	done   chan struct{}
	code   int
	killed bool
}

// StartPTY starts cmd in a pty. onData is called (from a single goroutine) for every output chunk;
// onExit once after the process exits and all output has been delivered.
func StartPTY(cmd *exec.Cmd, onData func([]byte), onExit func(code int, killed bool)) (*PTY, error) {
	return StartPTYSize(cmd, 40, 120, onData, onExit)
}

// StartPTYSize is StartPTY with an explicit terminal size (use a very wide terminal so long URLs are not wrapped).
func StartPTYSize(cmd *exec.Cmd, rows, cols uint16, onData func([]byte), onExit func(code int, killed bool)) (*PTY, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: rows, Cols: cols})
	if err != nil {
		return nil, err
	}
	p := &PTY{ptmx: ptmx, cmd: cmd, subs: map[chan []byte]struct{}{}, done: make(chan struct{})}
	go func() {
		buf := make([]byte, 8192)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				chunk := append([]byte(nil), buf[:n]...)
				p.mu.Lock()
				p.tail = append(p.tail, chunk...)
				if len(p.tail) > ptyBacklog {
					p.tail = p.tail[len(p.tail)-ptyBacklog:]
				}
				for ch := range p.subs {
					select {
					case ch <- chunk:
					default:
					}
				}
				p.mu.Unlock()
				if onData != nil {
					onData(chunk)
				}
			}
			if err != nil {
				break
			}
		}
		werr := cmd.Wait()
		code := 0
		if werr != nil {
			code = -1
			if ee, ok := werr.(*exec.ExitError); ok {
				code = ee.ExitCode()
			}
		}
		p.mu.Lock()
		p.code = code
		killed := p.killed
		for ch := range p.subs {
			close(ch)
		}
		p.subs = map[chan []byte]struct{}{}
		p.mu.Unlock()
		ptmx.Close()
		close(p.done)
		if onExit != nil {
			onExit(code, killed)
		}
	}()
	return p, nil
}

// Subscribe returns the backlog and a channel of subsequent output (closed on exit).
func (p *PTY) Subscribe() ([]byte, <-chan []byte, func()) {
	ch := make(chan []byte, 256)
	p.mu.Lock()
	backlog := append([]byte(nil), p.tail...)
	select {
	case <-p.done:
		close(ch)
	default:
		p.subs[ch] = struct{}{}
	}
	p.mu.Unlock()
	return backlog, ch, func() {
		p.mu.Lock()
		if _, ok := p.subs[ch]; ok {
			delete(p.subs, ch)
			close(ch)
		}
		p.mu.Unlock()
	}
}

// WaitReady blocks until a freshly started shell has printed its prompt and gone quiet (or the timeout
// passes). Typing before that can lose input: shells such as zsh discard typeahead while initialising.
func (p *PTY) WaitReady(timeout time.Duration) {
	backlog, out, unsub := p.Subscribe()
	defer unsub()
	deadline := time.After(timeout)
	const quiet = 300 * time.Millisecond
	seen := len(backlog) > 0
	t := time.NewTimer(quiet)
	defer t.Stop()
	for {
		select {
		case _, ok := <-out:
			if !ok {
				return
			}
			seen = true
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
			t.Reset(quiet)
		case <-t.C:
			if seen {
				return
			}
			t.Reset(quiet)
		case <-p.done:
			return
		case <-deadline:
			return
		}
	}
}

func (p *PTY) Write(b []byte) (int, error) { return p.ptmx.Write(b) }

func (p *PTY) Resize(rows, cols uint16) {
	pty.Setsize(p.ptmx, &pty.Winsize{Rows: rows, Cols: cols})
}

// Kill terminates the process group (SIGTERM, then SIGKILL after 3s).
func (p *PTY) Kill() {
	p.mu.Lock()
	p.killed = true
	p.mu.Unlock()
	if p.cmd.Process == nil {
		return
	}
	pgid, err := syscall.Getpgid(p.cmd.Process.Pid)
	if err != nil {
		p.cmd.Process.Kill()
		return
	}
	syscall.Kill(-pgid, syscall.SIGTERM)
	go func() {
		select {
		case <-p.done:
		case <-afterSeconds(3):
			syscall.Kill(-pgid, syscall.SIGKILL)
		}
	}()
}

// Done is closed when the process has exited.
func (p *PTY) Done() <-chan struct{} { return p.done }

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07|\r`)

// StripANSI removes terminal escape sequences and carriage returns.
func StripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }
