package api_test

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// Layering rule (docs/architecture.md "Service pattern"): api and mcp do not write to the store; writes go through
// core (a Manager method or a service), where the outbound sink, events and invariants live. This test fails on a
// call to a store write method on a value of type store.DB (any variable, type-checked) in a non-test file of internal/api or
// internal/mcp that testdata/store_writes_allowlist.txt does not list. The allowlist holds the violations that
// existed when the rule was added; it may only shrink (an entry whose count went down must be lowered or removed).

// storeWritePrefixes are the store.DB method verbs that write. A name matches a prefix followed by an upper-case
// letter or the end (Set matches SetAgentStatus, not Settings).
var storeWritePrefixes = []string{"Insert", "Update", "Upsert", "Delete", "Set", "Put", "Create", "Add", "Append", "Save",
	"Remove", "Record", "Finish", "Claim", "Prune", "Resolve", "Drop", "Clear", "Cancel", "Apply", "Ack", "Start", "Release",
	"Pin", "End", "Fill", "Switch", "Sweep", "Transfer", "Advance", "Bump", "Edit", "Import", "Index", "Rename", "Reorder",
	"Reset", "Resume", "Revert", "Pause", "Mark", "Touch", "Exec", "Begin"}

// storeWriteNames are writes whose name does not start with a verb above.
var storeWriteNames = map[string]bool{"RetryParked": true, "KnowledgeRebuild": true, "KnowledgeAddEntry": true, "KnowledgeIndexManual": true,
	"KnowledgeDropManual": true, "KnowledgeReplaceFile": true, "SyncInstall": true, "SyncCompact": true, "WorkTransition": true,
	"ReviewAssignment": true}

func isStoreWrite(name string) bool {
	if storeWriteNames[name] {
		return true
	}
	for _, p := range storeWritePrefixes {
		if rest, ok := strings.CutPrefix(name, p); ok && (rest == "" || unicode.IsUpper(rune(rest[0]))) {
			return true
		}
	}
	return false
}

// isStoreDB: t is store.DB or *store.DB (whatever the variable is called, so `db := s.M.DB; db.X()` is caught too).
func isStoreDB(t types.Type) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj().Name() == "DB" && n.Obj().Pkg() != nil && strings.HasSuffix(n.Obj().Pkg().Path(), "/internal/store")
}

// typeCheck parses and type-checks the non-test files of dir (imports come from source).
func typeCheck(t *testing.T, fset *token.FileSet, imp types.Importer, dir string) ([]*ast.File, *types.Info) {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	var files []*ast.File
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	conf := types.Config{Importer: imp}
	if _, err := conf.Check(dir, fset, files, info); err != nil {
		t.Fatalf("type-check %s: %v", dir, err)
	}
	return files, info
}

const allowlistFile = "testdata/store_writes_allowlist.txt"

// storeWrites counts the store write calls per "file<TAB>func<TAB>method" (func: the enclosing declaration,
// Recv.Name for methods; closures count for the declaration they are in).
func storeWrites(t *testing.T) map[string]int {
	t.Helper()
	got := map[string]int{}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "source", nil)
	for _, dir := range []string{".", "../mcp"} {
		pkg := "api"
		if dir != "." {
			pkg = "mcp"
		}
		files, info := typeCheck(t, fset, imp, dir)
		for _, f := range files {
			base := filepath.Base(fset.File(f.Pos()).Name())
			for _, decl := range f.Decls {
				fn := "(file scope)"
				if fd, ok := decl.(*ast.FuncDecl); ok {
					fn = fd.Name.Name
					if fd.Recv != nil && len(fd.Recv.List) > 0 {
						rt := fd.Recv.List[0].Type
						if st, ok := rt.(*ast.StarExpr); ok {
							rt = st.X
						}
						if id, ok := rt.(*ast.Ident); ok {
							fn = id.Name + "." + fn
						}
					}
				}
				ast.Inspect(decl, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok && isStoreWrite(sel.Sel.Name) && isStoreDB(info.TypeOf(sel.X)) {
						got[pkg+"/"+base+"\t"+fn+"\t"+sel.Sel.Name]++
					}
					return true
				})
			}
		}
	}
	return got
}

func readAllowlist(t *testing.T) map[string]int {
	t.Helper()
	f, err := os.Open(allowlistFile)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	allow := map[string]int{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 4 {
			t.Fatalf("%s:%d: want file<TAB>func<TAB>method<TAB>count, got %q", allowlistFile, n, line)
		}
		c, err := strconv.Atoi(parts[3])
		if err != nil || c < 1 {
			t.Fatalf("%s:%d: bad count %q", allowlistFile, n, parts[3])
		}
		allow[strings.Join(parts[:3], "\t")] = c
	}
	return allow
}

func TestAPIAndMCPDoNotWriteTheStore(t *testing.T) {
	t.Parallel()
	got, allow := storeWrites(t), readAllowlist(t)
	var errs []string
	for k, n := range got {
		if n > allow[k] {
			errs = append(errs, fmt.Sprintf("new store write: %s (%d call(s), %d allowed): move the write into core (a Manager method or a service)",
				strings.ReplaceAll(k, "\t", " "), n, allow[k]))
		}
	}
	for k, n := range allow {
		if got[k] < n {
			errs = append(errs, fmt.Sprintf("allowlist entry is stale (the list may only shrink): %s is allowed %d, found %d; lower or remove it",
				strings.ReplaceAll(k, "\t", " "), n, got[k]))
		}
	}
	sort.Strings(errs)
	if len(errs) > 0 {
		t.Fatalf("%s\n%s", allowlistFile, strings.Join(errs, "\n"))
	}
}

// The rule itself: a write on the store handle is caught, a read and a non-store receiver are not.
func TestStoreWriteDetection(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{"SetAgentStatus": true, "Settings": false, "UpdateCanvasItem": true, "GetAgent": false,
		"ListAgents": false, "ExecContext": true, "Exec": true, "Index": true, "IndexOf": true, "Indexed": false, "PutAttachment": true,
		"KnowledgeAddEntry": true, "KnowledgeLogs": false, "EndAgent": true, "Endpoint": false, "Close": false} {
		if isStoreWrite(name) != want {
			t.Errorf("isStoreWrite(%s) = %v", name, !want)
		}
	}
	// the typed rule: an alias of the store handle is caught, a non-store receiver with the same method is not.
	dir := t.TempDir()
	src := `package x

import "github.com/jaimevisser/meowstro/backend/internal/store"

type bus struct{}

func (bus) SetX() {}

type m struct {
	DB  *store.DB
	Bus bus
}

func f(s m) {
	db := s.DB
	alias := db
	alias.SetSetting(nil, "", "")
	s.Bus.SetX()
	s.DB.GetSetting(nil, "")
	(*s.DB).DeleteNode(nil, "")
}
`
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	files, info := typeCheck(t, fset, importer.ForCompiler(fset, "source", nil), dir)
	var hits []string
	ast.Inspect(files[0], func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && isStoreWrite(sel.Sel.Name) && isStoreDB(info.TypeOf(sel.X)) {
				hits = append(hits, sel.Sel.Name)
			}
		}
		return true
	})
	if strings.Join(hits, ",") != "SetSetting,DeleteNode" {
		t.Fatalf("hits: %v", hits)
	}
}
