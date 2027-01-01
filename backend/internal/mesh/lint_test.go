package mesh

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// rawHTTPAllowed are the files (or directories, ending in "/") outside internal/mesh that may make HTTP calls of their
// own, because they never call a peer node. Paths are relative to backend/. The list may only shrink: an entry that no
// longer matches anything fails the test, so remove it.
var rawHTTPAllowed = map[string]string{
	"internal/core/gitcreds.go":     "upstream git host API (GitHub, Gitea, GitLab)",
	"internal/core/claudeusage.go":  "provider usage API",
	"internal/core/copilotusage.go": "provider usage API",
	"internal/core/login.go":        "provider login (GitHub user lookup)",
	"internal/provider/":            "provider clients (the fake provider calls this node's MCP endpoint)",
	"internal/localmodel/":          "the local model server on this machine",
	"internal/secretcli/":           "the cats' secret helper calls the node it runs under, never a peer",
	"internal/eval/":                "opt-in evaluation harness (eval build tag)",
}

// rawHTTPSelectors are the net/http package members that send a request without going through a Client we own.
var rawHTTPSelectors = map[string]bool{"DefaultClient": true, "DefaultTransport": true, "Get": true, "Head": true,
	"Post": true, "PostForm": true}

// TestPeerHTTPOnlyThroughMesh: every call to a paired node goes through mesh.Client (design/mesh-one-workspace.md §1),
// so routes, signatures and retries live in one place. Outside internal/mesh and the allowlist above, the backend may
// not use http.DefaultClient / DefaultTransport / Get / Post / ..., build its own http.Client or http.Transport, or
// build a request whose URL is a node's URL (a `.URL` field) or an absolute Meowstro API URL.
func TestPeerHTTPOnlyThroughMesh(t *testing.T) {
	root := filepath.Join("..", "..") // backend/
	used := map[string]bool{}
	var bad []string
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if rel == "internal/mesh" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			allowed := ""
			for k := range rawHTTPAllowed {
				if rel == k || strings.HasSuffix(k, "/") && strings.HasPrefix(rel, k) {
					allowed = k
				}
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			httpName := ""
			for _, im := range f.Imports {
				if im.Path.Value == `"net/http"` {
					httpName = "http"
					if im.Name != nil {
						httpName = im.Name.Name
					}
				}
			}
			if httpName == "" {
				return nil
			}
			isHTTP := func(e ast.Expr, names map[string]bool) (string, bool) {
				sel, ok := e.(*ast.SelectorExpr)
				if !ok {
					return "", false
				}
				x, ok := sel.X.(*ast.Ident)
				return sel.Sel.Name, ok && x.Name == httpName && names[sel.Sel.Name]
			}
			report := func(n ast.Node, what string) {
				if allowed != "" {
					used[allowed] = true
					return
				}
				bad = append(bad, fset.Position(n.Pos()).String()+": "+what)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					if name, ok := isHTTP(n, rawHTTPSelectors); ok {
						report(n, "http."+name)
					}
				case *ast.CompositeLit:
					if name, ok := isHTTP(n.Type, map[string]bool{"Client": true, "Transport": true}); ok {
						report(n, "own http."+name)
					}
				case *ast.CallExpr:
					name, ok := isHTTP(n.Fun, map[string]bool{"NewRequest": true, "NewRequestWithContext": true})
					if !ok {
						return true
					}
					urlArg := 1
					if name == "NewRequestWithContext" {
						urlArg = 2
					}
					if len(n.Args) > urlArg && peerURL(n.Args[urlArg]) {
						report(n, "http."+name+" to a peer URL")
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Errorf("raw peer HTTP outside internal/mesh (use mesh.Client.Do with the node id): %s", b)
	}
	for k := range rawHTTPAllowed {
		if !used[k] {
			t.Errorf("rawHTTPAllowed entry %q matches no raw HTTP call any more: remove it", k)
		}
	}
}

// peerURL reports whether a request URL expression looks like a node's address: it reads a `.URL` field (store.Node's)
// or contains an absolute URL string with the Meowstro API path.
func peerURL(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			found = found || n.Sel.Name == "URL"
		case *ast.BasicLit:
			found = found || n.Kind == token.STRING && strings.Contains(n.Value, "://") && strings.Contains(n.Value, "/api/v1")
		}
		return !found
	})
	return found
}
