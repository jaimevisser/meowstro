package core

import (
	"regexp"
	"strconv"
	"strings"
)

// Model equivalence: which id of the same model a provider serves. Deterministic and never guessed: an id counts
// only when the target's own model list offers it.
//
//   - identical id → same model (every provider);
//   - Claude alias (opus|sonnet|haiku) or full id claude-<family>-<major>-<minor>[-date] → Copilot id
//     claude-<family>-<major>.<minor> when the account's list offers it (an alias means "latest": the highest version
//     the list offers);
//   - Copilot claude-<family>-<major>.<minor> → Claude claude-<family>-<major>-<minor> (a full id is valid for Claude);
//   - everything else (anything involving Agy) is left out: there are no verified ids to map.

var (
	claudeFullID = regexp.MustCompile(`^claude-(opus|sonnet|haiku)-(\d+)(?:-(\d{1,2}))?(?:-\d{8})?$`)
	copilotClaud = regexp.MustCompile(`^claude-(opus|sonnet|haiku)-(\d+)(?:\.(\d+))?$`)
)

type modelVer struct {
	family       string
	major, minor int
	known        bool // a version was given (false for a bare alias)
}

func parseClaudeModel(id string) (modelVer, bool) {
	id = strings.TrimSuffix(id, "[1m]")
	switch id {
	case "opus", "sonnet", "haiku":
		return modelVer{family: id}, true
	}
	m := claudeFullID.FindStringSubmatch(id)
	if m == nil {
		return modelVer{}, false
	}
	v := modelVer{family: m[1], known: true}
	v.major, _ = strconv.Atoi(m[2])
	v.minor, _ = strconv.Atoi(m[3])
	return v, true
}

// ClaudeServes reports whether a model id is valid for the Claude provider (an alias or a full claude-… id).
func claudeServes(id string) bool {
	return id == "opus" || id == "sonnet" || id == "haiku" || strings.HasPrefix(id, "claude-")
}

// EquivalentModel returns the id under which provider `to` (whose offered ids are targetModels) serves the model
// `model` of provider `from`. ok is false when it does not (or when that cannot be told). An empty model means "the
// provider's default": equivalent only inside the same provider, as "".
func EquivalentModel(from, model, to string, targetModels []string) (string, bool) {
	if model == "" {
		return "", from == to
	}
	if from == to {
		return model, true
	}
	for _, t := range targetModels {
		if t == model {
			return t, true
		}
	}
	if from == "claude" && to == "copilot" {
		want, ok := parseClaudeModel(model)
		if !ok {
			return "", false
		}
		best, found := "", false
		var bv modelVer
		for _, t := range targetModels {
			m := copilotClaud.FindStringSubmatch(t)
			if m == nil || m[1] != want.family {
				continue
			}
			v := modelVer{family: m[1]}
			v.major, _ = strconv.Atoi(m[2])
			v.minor, _ = strconv.Atoi(m[3])
			if want.known && (v.major != want.major || v.minor != want.minor) {
				continue
			}
			if !found || v.major > bv.major || (v.major == bv.major && v.minor > bv.minor) {
				best, bv, found = t, v, true
			}
		}
		return best, found
	}
	if from == "copilot" && to == "claude" {
		// Copilot claude-<family>-<major>.<minor> is the Claude CLI's claude-<family>-<major>-<minor> (full ids are
		// valid for Claude; the hyphenated form is what Claude usage records show).
		if m := copilotClaud.FindStringSubmatch(model); m != nil && m[3] != "" {
			return "claude-" + m[1] + "-" + m[2] + "-" + m[3], true
		}
	}
	return "", false
}
