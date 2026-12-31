package core

import (
	"path"
	"strings"
)

// chooseCheck picks the check land_work runs when the caller names none, from the paths the merged diff changes
// (merge base..merge, repo-relative, slash-separated). It returns the check command and a one-line reason.
//
//	frontend/ (+ docs) only      scripts/gate.sh frontend
//	backend/ (+ docs) only       scripts/gate.sh backend
//	docs only                    scripts/gate.sh backend (gate.sh has no docs mode; the backend run holds the
//	                             gendocs staleness tests and gofmt)
//	both sides, scripts/, docs/contract/api.json, anything else, or no paths: the full scripts/gate.sh
func chooseCheck(paths []string) (check, reason string) {
	var fe, be, docs bool
	for _, p := range paths {
		p = path.Clean(strings.TrimSpace(p))
		switch {
		case p == "docs/contract/api.json":
			return DefaultLandCheck, "docs/contract/api.json changed (the contract spans both sides): full gate"
		case strings.HasPrefix(p, "frontend/"):
			fe = true
		case strings.HasPrefix(p, "backend/"):
			be = true
		case strings.HasPrefix(p, "docs/") || (!strings.Contains(p, "/") && strings.HasSuffix(p, ".md")):
			docs = true
		default:
			return DefaultLandCheck, "changes outside frontend/, backend/ and docs (" + p + "): full gate"
		}
	}
	switch {
	case fe && be:
		return DefaultLandCheck, "changes on both frontend/ and backend/: full gate"
	case fe:
		return DefaultLandCheck + " frontend", "only frontend/ and docs changed: frontend gate"
	case be:
		return DefaultLandCheck + " backend", "only backend/ and docs changed: backend gate"
	case docs:
		return DefaultLandCheck + " backend", "docs only (gate.sh has no docs mode): backend gate catches stale generated docs"
	}
	return DefaultLandCheck, "no changed paths found: full gate"
}
