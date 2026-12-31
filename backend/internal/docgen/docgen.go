// Package docgen keeps generated sections of the reference docs in sync with the code. A section sits between
// `<!-- BEGIN GENERATED: <name> -->` and `<!-- END GENERATED -->`; the prose around it stays hand-written. The
// packages that own the data render the section bodies (mcp.ToolsDoc, api.RoutesDoc, store.SchemaDoc,
// store.SyncDoc), cmd/gendocs writes them and a staleness test in each package fails when the file differs.
package docgen

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Command regenerates every generated section (run from the repo root).
const Command = "cd backend && go run ./cmd/gendocs"

// End closes a generated section.
const End = "<!-- END GENERATED -->"

// Begin opens the generated section name.
func Begin(name string) string { return "<!-- BEGIN GENERATED: " + name + " -->" }

// Splice returns doc with the body of section name replaced. The markers must already be in doc, once each.
func Splice(doc, name, body string) (string, error) {
	begin := Begin(name)
	i := strings.Index(doc, begin)
	if i < 0 || strings.Count(doc, begin) != 1 {
		return "", fmt.Errorf("want exactly one %q marker", begin)
	}
	rest := doc[i+len(begin):]
	j := strings.Index(rest, End)
	if j < 0 {
		return "", fmt.Errorf("no %q after %q", End, begin)
	}
	note := "<!-- Generated from the code by `" + Command + "`: edit the code, not this section. -->"
	return doc[:i] + begin + "\n" + note + "\n\n" + strings.TrimRight(body, "\n") + "\n" + rest[j:], nil
}

// Root is the repository root: the nearest directory at or above the working directory holding docs/ and backend/.
func Root() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if isDir(filepath.Join(dir, "docs")) && isDir(filepath.Join(dir, "backend")) {
			return dir, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", errors.New("repo root (docs/ and backend/) not found above the working directory")
		}
		dir = up
	}
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// Write splices body into section name of the repo file rel (e.g. "docs/api.md"); changed says whether it differed.
func Write(rel, name, body string) (changed bool, err error) {
	path, doc, err := read(rel)
	if err != nil {
		return false, err
	}
	out, err := Splice(doc, name, body)
	if err != nil {
		return false, fmt.Errorf("%s: %w", rel, err)
	}
	if out == doc {
		return false, nil
	}
	return true, os.WriteFile(path, []byte(out), 0o644)
}

// Check returns an error naming the regenerate command when section name of rel differs from body.
func Check(rel, name, body string) error {
	_, doc, err := read(rel)
	if err != nil {
		return err
	}
	out, err := Splice(doc, name, body)
	if err != nil {
		return fmt.Errorf("%s: %w", rel, err)
	}
	if out != doc {
		return fmt.Errorf("%s: generated section %q is stale; run `%s` to regenerate", rel, name, Command)
	}
	return nil
}

func read(rel string) (path, doc string, err error) {
	root, err := Root()
	if err != nil {
		return "", "", err
	}
	path = filepath.Join(root, filepath.FromSlash(rel))
	b, err := os.ReadFile(path)
	return path, string(b), err
}

// Table renders a markdown table; | and newlines in cells are escaped so one row stays one line.
func Table(header []string, rows [][]string) string {
	var b strings.Builder
	line := func(cells []string) {
		b.WriteString("|")
		for _, c := range cells {
			c = strings.ReplaceAll(strings.ReplaceAll(c, "|", `\|`), "\n", " ")
			b.WriteString(" " + c + " |")
		}
		b.WriteString("\n")
	}
	line(header)
	sep := make([]string, len(header))
	for i := range sep {
		sep[i] = "---"
	}
	b.WriteString("|" + strings.Join(sep, "|") + "|\n")
	for _, r := range rows {
		line(r)
	}
	return b.String()
}

// Code wraps s in backticks.
func Code(s string) string { return "`" + s + "`" }

// WriteFile replaces the whole generated repo file rel with body; changed says whether it differed.
func WriteFile(rel string, body []byte) (changed bool, err error) {
	root, err := Root()
	if err != nil {
		return false, err
	}
	path := filepath.Join(root, filepath.FromSlash(rel))
	if old, err := os.ReadFile(path); err == nil && string(old) == string(body) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, os.WriteFile(path, body, 0o644)
}

// CheckFile returns an error naming the regenerate command when the generated repo file rel differs from body.
func CheckFile(rel string, body []byte) error {
	_, doc, err := read(rel)
	if err != nil {
		return fmt.Errorf("%s: %w; run `%s` to generate it", rel, err, Command)
	}
	if doc != string(body) {
		return fmt.Errorf("%s is stale; run `%s` to regenerate", rel, Command)
	}
	return nil
}
