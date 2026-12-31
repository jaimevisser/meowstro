package core

import (
	"context"
	"errors"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/core/clock"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// The memory repo (<data>/memory/, see docs/architecture.md "Memory repo"): markdown files are the truth, SQLite
// (knowledge_entry / knowledge_fts) is only the index, rebuilt from the files at start and updated on write.

// gitAttributes: log files are append-only and single-writer; union is the safety net for legacy same-named files.
const gitAttributes = "general/log/*.md merge=union\nprojects/*/log/*.md merge=union\n"

const (
	// MaxLogText is the longest log entry text in characters; longer text is cut.
	MaxLogText = 400
	// MaxManualBytes is the largest manual body.
	MaxManualBytes = 64 << 10
	commitDelay    = 2 * time.Second
	userCat        = "User"
)

// ErrTooLarge: the request body is over the limit (HTTP 413).
var ErrTooLarge = errors.New("too large")

var (
	logLineRE    = regexp.MustCompile(`^(\d\d):(\d\d) > \[([^\]]*)\] (.*)$`)
	manualNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	logFileRE    = regexp.MustCompile(`^(\d{4}-\d\d-\d\d)-.+\.md$`)
)

// knowledgeState is the Manager's memory repo state. mu serialises every write to the repo's files (log lines are
// appended and line numbers are ids, so two appenders to one file must not interleave); gitMu serialises git.
type knowledgeState struct {
	mu     sync.Mutex
	gitMu  sync.Mutex
	timer  clock.Timer
	labels map[string]bool
}

// LogEntry is one log line as the API shows it (Project is the project id).
type LogEntry struct {
	ID      string `json:"id"`
	TS      int64  `json:"ts"`
	Date    string `json:"date"`
	Cat     string `json:"cat"`
	Project string `json:"project"`
	Scope   string `json:"scope"`
	Text    string `json:"text"`
}

// ManualInfo describes a manual; Body is only set when one manual is read.
type ManualInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body,omitempty"`
	UpdatedAt   int64  `json:"updated_at"`
}

// LogQuery is the filter of GET /knowledge/logs.
type LogQuery struct {
	ProjectID, Scope, Cat, Q, Before string
	Limit                            int
}

func (m *Manager) memoryDir() string { return filepath.Join(m.Cfg.DataDir, "memory") }

// initKnowledge creates the repo, seeds manuals when there are none and rebuilds the index. Failures are logged:
// the node works without the memory repo.
func (m *Manager) initKnowledge() {
	dir := m.memoryDir()
	for _, d := range []string{"manuals", "general/log", "projects"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			slog.Warn("memory repo", "err", err)
			return
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if out, err := m.memGit("init", "-q", "-b", "main"); err != nil {
			slog.Warn("memory repo init", "err", err, "out", out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitattributes")); err != nil {
		os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte(gitAttributes), 0o644)
		m.kCommitNow("sync: gitattributes")
	}
	if ents, _ := os.ReadDir(filepath.Join(dir, "manuals")); len(ents) == 0 {
		for name, body := range seedManuals {
			os.WriteFile(filepath.Join(dir, "manuals", name), []byte(body), 0o644)
		}
		m.kCommitNow("seed manuals")
	}
	if err := m.rebuildKnowledge(m.ctx); err != nil {
		slog.Warn("memory index", "err", err)
	}
}

// rebuildKnowledge rescans the files into the index.
func (m *Manager) rebuildKnowledge(ctx context.Context) error {
	m.kn.mu.Lock()
	defer m.kn.mu.Unlock()
	entries := scanLogs(m.memoryDir())
	var manuals []store.KnowledgeManual
	for _, mi := range m.readManuals(true) {
		manuals = append(manuals, store.KnowledgeManual{Name: mi.Name, Description: mi.Description, Body: mi.Body})
	}
	return m.DB.KnowledgeRebuild(ctx, entries, manuals)
}

func scanLogs(root string) []store.KnowledgeEntry {
	var out []store.KnowledgeEntry
	var files []string
	for _, pat := range []string{"general/log/*.md", "projects/*/log/*.md"} {
		g, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(pat)))
		files = append(files, g...)
	}
	sort.Strings(files)
	for _, f := range files {
		rel, err := filepath.Rel(root, f)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		out = append(out, parseLogFile(rel, string(b))...)
	}
	return out
}

// parseLogFile turns one log file (rel is its path inside the repo) into entries; lines that do not match
// "HH:MM > [Cat] text" are skipped but still count for the line numbers.
func parseLogFile(rel, content string) []store.KnowledgeEntry {
	parts := strings.Split(rel, "/")
	scope, project := "general", ""
	if len(parts) == 4 && parts[0] == "projects" {
		scope, project = "project", parts[1]
	} else if len(parts) != 3 || parts[0] != "general" {
		return nil
	}
	fm := logFileRE.FindStringSubmatch(parts[len(parts)-1])
	if fm == nil {
		return nil
	}
	date := fm[1]
	var out []store.KnowledgeEntry
	for i, ln := range strings.Split(content, "\n") {
		lm := logLineRE.FindStringSubmatch(strings.TrimRight(ln, "\r"))
		if lm == nil {
			continue
		}
		t, err := time.ParseInLocation("2006-01-02 15:04", date+" "+lm[1]+":"+lm[2], time.Local)
		if err != nil {
			continue
		}
		out = append(out, store.KnowledgeEntry{ID: fmt.Sprintf("%s:%d", rel, i+1), TS: t.UnixMilli(), Date: date, Cat: lm[3], Project: project,
			Scope: scope, Text: lm[4], File: rel, Line: i + 1})
	}
	return out
}

// cleanLogText makes text a single line of at most MaxLogText characters.
func cleanLogText(text string) (string, bool) {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= MaxLogText {
		return text, false
	}
	r := []rune(text)
	return strings.TrimSpace(string(r[:MaxLogText])), true
}

func cleanCat(cat string) string {
	cat = strings.Join(strings.Fields(strings.NewReplacer("[", "", "]", "").Replace(cat)), " ")
	if cat == "" {
		cat = "Cat"
	}
	return cat
}

// appendLog writes one line to the log of projectDir ("" = general) and indexes it.
func (m *Manager) appendLog(ctx context.Context, cat, text, projectDir, projectID string) (LogEntry, bool, error) {
	text, truncated := cleanLogText(text)
	if text == "" {
		return LogEntry{}, false, badf("text is empty")
	}
	cat = cleanCat(cat)
	now := time.Now()
	date := now.Format("2006-01-02")
	rel := "general/log/"
	scope := "general"
	if projectDir != "" {
		rel, scope = "projects/"+projectDir+"/log/", "project"
	}
	catDir := DirName(cat)
	if catDir == "" {
		catDir = "cat"
	}
	// The node suffix keeps the file single-writer across the mesh (cat names are only unique per node).
	rel += date + "-" + strings.ToLower(catDir) + "-" + m.nodeTag() + ".md"
	path := filepath.Join(m.memoryDir(), filepath.FromSlash(rel))
	line := now.Format("15:04") + " > [" + cat + "] " + text + "\n"

	m.kn.mu.Lock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		m.kn.mu.Unlock()
		return LogEntry{}, false, err
	}
	prev, _ := os.ReadFile(path)
	if len(prev) > 0 && prev[len(prev)-1] != '\n' {
		line = "\n" + line
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		_, err = f.WriteString(line)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		m.kn.mu.Unlock()
		return LogEntry{}, false, err
	}
	n := strings.Count(string(prev), "\n")
	if len(prev) > 0 && prev[len(prev)-1] != '\n' {
		n++
	}
	ts := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), now.Minute(), 0, 0, time.Local).UnixMilli()
	e := store.KnowledgeEntry{ID: fmt.Sprintf("%s:%d", rel, n+1), TS: ts, Date: date, Cat: cat, Project: projectDir, Scope: scope,
		Text: text, File: rel, Line: n + 1}
	err = m.DB.KnowledgeAddEntry(ctx, e)
	m.kn.mu.Unlock()
	if err != nil {
		return LogEntry{}, false, err
	}
	m.kScheduleCommit("log: " + cat)
	m.Bus.Publish("knowledge.updated", "", projectID, events.KnowledgeUpdated{Kind: "log", Project: projectID})
	return LogEntry{ID: e.ID, TS: ts, Date: date, Cat: cat, Project: projectID, Scope: scope, Text: text}, truncated, nil
}

// LogNote is the log_note tool: scope "" or "project" logs to the cat's project (a Purrvisor's primary project),
// falling back to the general log when there is none; "general" always logs there.
func (m *Manager) LogNote(ctx context.Context, a store.Agent, text, scope string) (LogEntry, bool, error) {
	if scope != "" && scope != "project" && scope != "general" {
		return LogEntry{}, false, badf("scope must be project or general")
	}
	var dir, pid string
	if scope != "general" {
		pid = a.ProjectID
		if pid == "" {
			pid = primaryProject(a)
		}
		if pid != "" {
			if dir = m.projectDir(ctx, pid); dir == NoProjectDir {
				dir = ""
			}
		}
		if dir == "" {
			pid = ""
		}
	}
	return m.appendLog(ctx, a.Name, text, dir, pid)
}

// AddUserLog is POST /knowledge/logs: a note written as the user.
func (m *Manager) AddUserLog(ctx context.Context, text, scope, projectID string) (LogEntry, bool, error) {
	switch scope {
	case "general":
		return m.appendLog(ctx, userCat, text, "", "")
	case "project":
		if projectID == "" {
			return LogEntry{}, false, badf("project is required for scope project")
		}
		if _, err := m.DB.GetProject(ctx, projectID); err != nil {
			return LogEntry{}, false, err
		}
		dir := m.projectDir(ctx, projectID)
		if dir == NoProjectDir {
			return LogEntry{}, false, badf("the project has no replica on this node")
		}
		return m.appendLog(ctx, userCat, text, dir, projectID)
	}
	return LogEntry{}, false, badf("scope must be project or general")
}

// projectDirIDs maps project folder names to project ids.
func (m *Manager) projectDirIDs(ctx context.Context) map[string]string {
	out := map[string]string{}
	ps, _ := m.DB.ListProjects(ctx)
	for _, p := range ps {
		if d := m.projectDir(ctx, p.ID); d != NoProjectDir {
			out[d] = p.ID
		}
	}
	return out
}

// KnowledgeLogs is GET /knowledge/logs; next is "" on the last page.
func (m *Manager) KnowledgeLogs(ctx context.Context, q LogQuery) ([]LogEntry, string, error) {
	if q.Scope != "" && q.Scope != "project" && q.Scope != "general" {
		return nil, "", badf("scope must be project or general")
	}
	if q.Limit < 0 || q.Limit > 200 {
		return nil, "", badf("limit must be between 1 and 200")
	}
	f := store.KnowledgeFilter{Scope: q.Scope, Cat: q.Cat, Q: q.Q, Before: q.Before, Limit: q.Limit}
	if q.ProjectID != "" && q.Scope != "general" {
		if _, err := m.DB.GetProject(ctx, q.ProjectID); err != nil {
			return nil, "", err
		}
		f.HasProject, f.Project = true, m.projectDir(ctx, q.ProjectID)
		if f.Project == NoProjectDir {
			if q.Before != "" {
				if _, _, _, err := decodeCursorCheck(q.Before); err != nil {
					return nil, "", badf("bad before cursor")
				}
			}
			return []LogEntry{}, "", nil
		}
	}
	es, next, err := m.DB.KnowledgeLogs(ctx, f)
	if errors.Is(err, store.ErrBadCursor) {
		return nil, "", badf("bad before cursor")
	}
	if err != nil {
		return nil, "", err
	}
	ids := m.projectDirIDs(ctx)
	out := make([]LogEntry, 0, len(es))
	for _, e := range es {
		out = append(out, LogEntry{ID: e.ID, TS: e.TS, Date: e.Date, Cat: e.Cat, Project: ids[e.Project], Scope: e.Scope, Text: e.Text})
	}
	return out, next, nil
}

func decodeCursorCheck(s string) (int64, int, string, error) { return store.DecodeCursor(s) }

// KnowledgeCats is GET /knowledge/cats.
func (m *Manager) KnowledgeCats(ctx context.Context, projectID string) ([]string, error) {
	if projectID == "" {
		return m.DB.KnowledgeCats(ctx, false, "")
	}
	if _, err := m.DB.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	d := m.projectDir(ctx, projectID)
	if d == NoProjectDir {
		return []string{}, nil
	}
	return m.DB.KnowledgeCats(ctx, true, d)
}

// ---------- manuals ----------

func manualDescription(body string) string {
	for _, ln := range strings.Split(body, "\n") {
		if ln = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(ln), "#")); ln != "" {
			return ln
		}
	}
	return ""
}

// readManuals lists the manuals (README excluded), sorted by name.
func (m *Manager) readManuals(withBody bool) []ManualInfo {
	ents, _ := os.ReadDir(filepath.Join(m.memoryDir(), "manuals"))
	out := []ManualInfo{}
	for _, e := range ents {
		name := strings.TrimSuffix(e.Name(), ".md")
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || !manualNameRE.MatchString(name) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(m.memoryDir(), "manuals", e.Name()))
		if err != nil {
			continue
		}
		mi := ManualInfo{Name: name, Description: manualDescription(string(b))}
		if fi, err := e.Info(); err == nil {
			mi.UpdatedAt = fi.ModTime().UnixMilli()
		}
		if withBody {
			mi.Body = string(b)
		}
		out = append(out, mi)
	}
	return out
}

// ListManuals is GET /knowledge/manuals.
func (m *Manager) ListManuals() []ManualInfo { return m.readManuals(false) }

// normManual returns the canonical manual name and the file name; README is the only upper-case name.
func normManual(name string) (string, error) {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".md")
	if strings.EqualFold(name, "README") {
		return "README", nil
	}
	name = strings.ToLower(name)
	if !manualNameRE.MatchString(name) {
		return "", badf("manual name must match [a-z0-9][a-z0-9-]{0,63}")
	}
	return name, nil
}

// GetManual reads one manual (with body); store.ErrNotFound when missing.
func (m *Manager) GetManual(name string) (ManualInfo, error) {
	n, err := normManual(name)
	if err != nil {
		return ManualInfo{}, store.ErrNotFound
	}
	p := filepath.Join(m.memoryDir(), "manuals", n+".md")
	b, err := os.ReadFile(p)
	if err != nil {
		return ManualInfo{}, store.ErrNotFound
	}
	mi := ManualInfo{Name: n, Description: manualDescription(string(b)), Body: string(b)}
	if fi, err := os.Stat(p); err == nil {
		mi.UpdatedAt = fi.ModTime().UnixMilli()
	}
	return mi, nil
}

// PutManual creates or replaces a manual; created says which.
func (m *Manager) PutManual(ctx context.Context, name, body string) (ManualInfo, bool, error) {
	n, err := normManual(name)
	if err != nil {
		return ManualInfo{}, false, err
	}
	if strings.TrimSpace(body) == "" {
		return ManualInfo{}, false, badf("body is empty")
	}
	if len(body) > MaxManualBytes {
		return ManualInfo{}, false, fmt.Errorf("%w: body is over %d KB", ErrTooLarge, MaxManualBytes>>10)
	}
	p := filepath.Join(m.memoryDir(), "manuals", n+".md")
	m.kn.mu.Lock()
	_, statErr := os.Stat(p)
	created := statErr != nil
	err = os.MkdirAll(filepath.Dir(p), 0o755)
	if err == nil {
		err = writeFileAtomic(p, []byte(body))
	}
	if err == nil && n != "README" {
		err = m.DB.KnowledgeIndexManual(ctx, store.KnowledgeManual{Name: n, Description: manualDescription(body), Body: body})
	}
	m.kn.mu.Unlock()
	if err != nil {
		return ManualInfo{}, false, err
	}
	m.kScheduleCommit("manual: " + n)
	m.Bus.Publish("knowledge.updated", "", "", events.KnowledgeUpdated{Kind: "manual", Project: ""})
	mi, err := m.GetManual(n)
	return mi, created, err
}

// DeleteManual removes a manual; README cannot be deleted.
func (m *Manager) DeleteManual(ctx context.Context, name string) error {
	n, err := normManual(name)
	if err != nil {
		return store.ErrNotFound
	}
	if n == "README" {
		return badf("the README index cannot be deleted")
	}
	m.kn.mu.Lock()
	err = os.Remove(filepath.Join(m.memoryDir(), "manuals", n+".md"))
	if err == nil {
		err = m.DB.KnowledgeDropManual(ctx, n)
	}
	m.kn.mu.Unlock()
	if os.IsNotExist(err) {
		return store.ErrNotFound
	}
	if err != nil {
		return err
	}
	m.kScheduleCommit("manual: " + n)
	m.Bus.Publish("knowledge.updated", "", "", events.KnowledgeUpdated{Kind: "manual", Project: ""})
	return nil
}

// ReadManual is the read_manual tool: no name = the index, a name = that manual.
func (m *Manager) ReadManual(name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		var sb strings.Builder
		if r, err := m.GetManual("README"); err == nil {
			sb.WriteString(strings.TrimSpace(r.Body) + "\n\n")
		}
		sb.WriteString("Manuals (read_manual name):\n")
		for _, mi := range m.ListManuals() {
			sb.WriteString("- " + mi.Name + ": " + mi.Description + "\n")
		}
		return sb.String(), nil
	}
	mi, err := m.GetManual(name)
	if err != nil {
		var names []string
		for _, x := range m.ListManuals() {
			names = append(names, x.Name)
		}
		return "", badf("no manual %q; known: %s", name, strings.Join(names, ", "))
	}
	return mi.Body, nil
}

func writeFileAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---------- git ----------

func (m *Manager) memGit(args ...string) (string, error) {
	full := append([]string{"-C", m.memoryDir(), "-c", "user.name=Meowstro", "-c", "user.email=meowstro@localhost",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)
	out, err := exec.Command("git", full...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// kScheduleCommit batches writes: one commit, authored by the node, two seconds after the first write of a batch.
func (m *Manager) kScheduleCommit(label string) {
	m.kn.gitMu.Lock()
	defer m.kn.gitMu.Unlock()
	if m.kn.labels == nil {
		m.kn.labels = map[string]bool{}
	}
	m.kn.labels[label] = true
	if m.kn.timer == nil {
		m.kn.timer = m.clk.AfterFunc(commitDelay, m.kFlush)
	}
}

// kFlush commits what is pending now (also called when the node closes).
func (m *Manager) kFlush() {
	m.kn.gitMu.Lock()
	if m.kn.timer != nil {
		m.kn.timer.Stop()
		m.kn.timer = nil
	}
	var labels []string
	for l := range m.kn.labels {
		labels = append(labels, l)
	}
	m.kn.labels = nil
	if len(labels) == 0 {
		m.kn.gitMu.Unlock()
		return
	}
	sort.Strings(labels)
	msg := strings.Join(labels, "; ")
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	// committed under the same lock that took the labels: a concurrent kFlush (Close's) finds nothing to do only
	// after this commit is done, so no commit writes the repo once Close has returned
	committed := m.commitLocked(msg)
	m.kn.gitMu.Unlock()
	if committed {
		go m.nudgePeers()
	}
}

func (m *Manager) kCommitNow(msg string) {
	m.kn.gitMu.Lock()
	committed := m.commitLocked(msg)
	m.kn.gitMu.Unlock()
	if committed {
		go m.nudgePeers()
	}
}

// commitLocked commits every pending change (gitMu held) and reports whether a commit was made.
func (m *Manager) commitLocked(msg string) bool {
	if _, err := os.Stat(m.memoryDir()); err != nil {
		return false
	}
	if out, err := m.memGit("add", "-A"); err != nil {
		slog.Warn("memory repo add", "err", err, "out", out)
		return false
	}
	if out, _ := m.memGit("status", "--porcelain"); out == "" {
		return false
	}
	if out, err := m.memGit("commit", "-q", "-m", msg); err != nil {
		slog.Warn("memory repo commit", "err", err, "out", out)
		return false
	}
	return true
}

// InitKnowledgeForTest re-runs the start-up scan (tests).
func (m *Manager) InitKnowledgeForTest() { m.initKnowledge() }

// FlushMemoryForTest commits pending memory changes now (tests; it also nudges the peers).
func (m *Manager) FlushMemoryForTest() { m.kCommitNow("test flush") }
