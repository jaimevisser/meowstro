package mcp

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// toolResultMax caps tool result text in read_agent_transcript unless full is set.
const toolResultMax = 500

// clip shortens s to at most n bytes, on a rune boundary, and marks the cut.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

type canvasRow struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Title     string          `json:"title,omitempty"`
	Text      string          `json:"text,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	ProjectID string          `json:"project_id,omitempty"`
	X         float64         `json:"x,omitempty"`
	Y         float64         `json:"y,omitempty"`
	W         float64         `json:"w,omitempty"`
	H         float64         `json:"h,omitempty"`
	Z         int             `json:"z,omitempty"`
}

// canvasRows compacts canvas items: notes carry title and text, other types keep their data.
// Geometry is included only with layout.
func canvasRows(items []store.CanvasItem, layout bool) []canvasRow {
	out := make([]canvasRow, 0, len(items))
	for _, it := range items {
		r := canvasRow{ID: it.ID, Type: it.Type}
		if it.Type == "note" {
			var d struct{ Title, Text string }
			json.Unmarshal(it.Data, &d)
			r.Title, r.Text = d.Title, d.Text
		} else {
			r.Data = it.Data
		}
		if layout {
			r.ProjectID, r.X, r.Y, r.W, r.H, r.Z = it.ProjectID, it.X, it.Y, it.W, it.H, it.Z
		}
		out = append(out, r)
	}
	return out
}

type transcriptRow struct {
	ID        string          `json:"id"`
	Seq       int             `json:"seq"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	CreatedAt int64           `json:"created_at"`
	From      *store.CatRef   `json:"from,omitempty"`
}

// compactContent clips the text of tool result blocks to toolResultMax unless full is set.
func compactContent(role string, content json.RawMessage, full bool) json.RawMessage {
	if full {
		return content
	}
	var blocks []map[string]any
	if json.Unmarshal(content, &blocks) != nil {
		return content
	}
	changed := false
	for _, b := range blocks {
		if role != "tool_result" && b["type"] != "tool_result" {
			continue
		}
		if s, ok := b["text"].(string); ok && len(s) > toolResultMax {
			b["text"] = clip(s, toolResultMax)
			changed = true
		}
	}
	if !changed {
		return content
	}
	out, err := json.Marshal(blocks)
	if err != nil {
		return content
	}
	return out
}

// pathMatch reports whether p is the filter path or lies under it as a directory. An empty filter matches all.
func pathMatch(p, filter string) bool {
	filter = strings.Trim(strings.TrimPrefix(filter, "./"), "/")
	return filter == "" || p == filter || strings.HasPrefix(p, filter+"/")
}

// keepDiffFiles keeps the sections of a unified diff for the given file paths.
func keepDiffFiles(diff string, paths []string) string {
	want := map[string]bool{}
	for _, p := range paths {
		want["diff --git a/"+p+" b/"+p] = true
	}
	var out []string
	keep := false
	for _, l := range strings.Split(diff, "\n") {
		if strings.HasPrefix(l, "diff --git ") {
			keep = want[l]
		}
		if keep {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// isSlashCommand reports whether text is a slash command known to a cat of this kind. Unknown "/x" is a message.
func isSlashCommand(kind, text string) bool {
	if !strings.HasPrefix(text, "/") {
		return false
	}
	fields := strings.Fields(text[1:])
	if len(fields) == 0 {
		return false
	}
	name := strings.ToLower(fields[0])
	for _, c := range core.Commands(kind) {
		if c.Name == name {
			return true
		}
	}
	return false
}

type canvasIndexRow struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
	Bytes int    `json:"bytes"`
}

// canvasLabel is a short title for an item: its title, else the first line of a note, a file's or image's name, or the type.
func canvasLabel(it store.CanvasItem) string {
	var d struct{ Title, Text, Path, Name, Filename, Mermaid string }
	json.Unmarshal(it.Data, &d)
	for _, v := range []string{d.Title, firstLine(d.Text), filepath.Base(d.Path), d.Name, d.Filename, firstLine(d.Mermaid)} {
		if v = strings.TrimSpace(v); v != "" && v != "." {
			return clip(v, 60)
		}
	}
	return it.Type
}

// canvasIndex lists items as id, type, title and content size, without geometry or content.
func canvasIndex(items []store.CanvasItem, typ, q string) []canvasIndexRow {
	out := make([]canvasIndexRow, 0, len(items))
	q = strings.ToLower(q)
	for _, it := range items {
		if typ != "" && it.Type != typ {
			continue
		}
		r := canvasIndexRow{ID: it.ID, Type: it.Type, Title: canvasLabel(it), Bytes: len(it.Data)}
		if it.Type == "note" {
			var d struct{ Text string }
			json.Unmarshal(it.Data, &d)
			r.Bytes = len(d.Text)
		}
		if q != "" && !strings.Contains(strings.ToLower(r.Title), q) {
			continue
		}
		out = append(out, r)
	}
	return out
}
