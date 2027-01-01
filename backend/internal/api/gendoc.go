package api

import (
	"net/http"
	"sort"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/contract"
	"github.com/jaimevisser/meowstro/backend/internal/docgen"
)

// Route is one registered HTTP route: its ServeMux pattern and the file that registers it.
type Route struct {
	Pattern string
	File    string
}

// Routes lists every route the API serves: the authenticated ones from routes() and the root ones outside the node
// auth. It builds the routes on a bare server (registration touches no manager state).
func Routes() []Route {
	s := &Server{mux: http.NewServeMux()}
	s.routes()
	out := append([]Route(nil), s.routeLog...)
	for _, r := range s.rootRoutes() {
		out = append(out, Route{Pattern: r.pattern, File: "api.go"})
	}
	return out
}

// RoutesDoc renders the generated route table of docs/api.md (section "api-routes"), sorted by path then method.
func RoutesDoc() string {
	type row struct{ method, path, file string }
	var rows []row
	for _, r := range Routes() {
		method, path, ok := strings.Cut(r.Pattern, " ")
		if !ok {
			method, path = "any", r.Pattern
		}
		rows = append(rows, row{method, path, r.File})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].path != rows[j].path {
			return rows[i].path < rows[j].path
		}
		return rows[i].method < rows[j].method
	})
	cells := make([][]string, len(rows))
	for i, r := range rows {
		cells[i] = []string{r.method, docgen.Code(r.path), r.file}
	}
	return docgen.Table([]string{"Method", "Path", "File"}, cells)
}

// ContractRoutes is every route with the JSON bodies routeIO declares for it, for docs/contract/api.json.
func ContractRoutes() []contract.Route {
	var out []contract.Route
	for _, r := range Routes() {
		method, path, ok := strings.Cut(r.Pattern, " ")
		if !ok {
			method, path = "any", r.Pattern
		}
		io := routeIO[r.Pattern]
		out = append(out, contract.Route{Method: method, Path: path, File: r.File, In: io.In, Out: io.Out, Alt: io.Alt, Note: io.Note,
			Owner: io.Owner, Settings: io.Settings})
	}
	return out
}

// ContractDoc renders docs/contract/api.json.
func ContractDoc() []byte {
	return contract.Document(ContractRoutes(), errorResponse{}, replicaErrorResponse{})
}
