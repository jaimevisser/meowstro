package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"github.com/jaimevisser/meowstro/backend/internal/localmodel"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

type catBrief struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func catTools() []Tool {
	return []Tool{
		{Name: "local_llm", Description: "Ask the small local model (free, slow, 4B parameters): summarize, tag, extract, draft. Not for code or tool use.",
			Schema: `{"type":"object","properties":{"prompt":{"type":"string"},"system":{"type":"string"},"max_tokens":{"type":"integer","description":"default 512, max 2048"}},"required":["prompt"]}`, Run: toolLocalLLM},
		{Name: "send_message", Description: "Send a message to another cat (name or id). The recipient sees who wrote it and the user can read it in the Messages tab; a Purrvisor supervising a kitten gets a read-only copy of its messages with other cats. kind: note (default; FYI or a question between peers) or answer (to a question; pass reply_to). prompt is only for your own children (see message_agent). Reach: your Purrvisor and your children, your siblings, any Purrvisor (if you are one), cats on a project you share; otherwise ask your Purrvisor to relay. Find cats with find_cats. If two peers exchange 12 messages without outside input the conversation is paused and the user is asked.",
			Schema: `{"type":"object","properties":{"to":{"type":"string","description":"cat name or id"},"text":{"type":"string"},"kind":{"type":"string","enum":["note","answer","prompt"]},"reply_to":{"type":"string","description":"id of the cat message you are replying to"}},"required":["to","text"]}`, Run: toolSendMessage},
		{Name: "find_cats", Description: "Directory of the live cats on this node: id, name, kind, status, status_text, parent, projects, branch, files_changed, relation to you (parent | child | sibling | same_project | other) and can_message (whether send_message would reach them). Optional filters: project (name or id), name (substring).",
			Schema: `{"type":"object","properties":{"project":{"type":"string"},"name":{"type":"string"}}}`, Run: toolFindCats},
	}
}

func toolSendMessage(ctx context.Context, c *Call) (any, error) {
	var a struct {
		To, Text, Kind string
		ReplyTo        string `json:"reply_to"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if a.Kind == "" {
		a.Kind = "note"
	}
	if a.Kind != "note" && a.Kind != "answer" && a.Kind != "prompt" {
		return nil, bad("kind must be note, answer or prompt")
	}
	to, err := findCat(ctx, c, a.To)
	if err != nil {
		return nil, err
	}
	if a.Kind == "prompt" && to.ParentID != c.Agent.ID {
		return nil, bad("prompt is only for your own children; use note, or ask your Purrvisor to relay an instruction")
	}
	if ok, why := c.M.CanMessage(ctx, c.Agent, to); !ok {
		switch why {
		case core.ReachSelf:
			return nil, bad("you cannot message yourself")
		case core.ReachEnded:
			return nil, bad("%s has ended", to.Name)
		}
		if sup, ok := supervisor(ctx, c); ok {
			return nil, bad("you cannot message %s directly (no shared project); ask your Purrvisor %s to relay", to.Name, sup.Name)
		}
		return nil, bad("you cannot message %s directly (no shared project)", to.Name)
	}
	cm, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: to, Kind: a.Kind, Text: a.Text, ReplyTo: a.ReplyTo})
	if err != nil {
		return nil, err
	}
	return map[string]string{"status": "sent", "message_id": cm.ID}, nil
}

// findCat resolves a live cat by id or (case-insensitive) name; an ambiguous name lists the matches.
func findCat(ctx context.Context, c *Call, ref string) (store.Agent, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return store.Agent{}, bad("to is required")
	}
	if x, err := c.M.DB.GetAgent(ctx, ref); err == nil {
		return x, nil
	}
	all, _ := c.M.DB.ListAgents(ctx, "", "", false)
	var hits []store.Agent
	for _, x := range all {
		if strings.EqualFold(x.Name, ref) {
			hits = append(hits, x)
		}
	}
	switch len(hits) {
	case 0:
		return store.Agent{}, bad("unknown cat %q (see find_cats)", ref)
	case 1:
		return hits[0], nil
	}
	var parts []string
	for _, h := range hits {
		parts = append(parts, fmt.Sprintf("%s (id %s, %s)", h.Name, h.ID, h.Kind))
	}
	return store.Agent{}, bad("%q is ambiguous, use the id: %s", ref, strings.Join(parts, "; "))
}

func projectNames(ctx context.Context, c *Call) map[string]string {
	out := map[string]string{}
	ps, _ := c.M.DB.ListProjects(ctx)
	for _, p := range ps {
		out[p.ID] = p.Name
	}
	return out
}

func toolFindCats(ctx context.Context, c *Call) (any, error) {
	var a struct{ Project, Name string }
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	pn := projectNames(ctx, c)
	projectID := ""
	if a.Project != "" {
		for id, n := range pn {
			if id == a.Project || strings.EqualFold(n, a.Project) {
				projectID = id
			}
		}
		if projectID == "" {
			return nil, bad("unknown project %q", a.Project)
		}
	}
	all, err := c.M.DB.ListAgents(ctx, "", projectID, false)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, x := range all {
		names[x.ID] = x.Name
	}
	type row struct {
		ID           string    `json:"id"`
		Name         string    `json:"name"`
		Kind         string    `json:"kind"`
		Status       string    `json:"status"`
		StatusText   string    `json:"status_text"`
		Parent       *catBrief `json:"parent"`
		Projects     []string  `json:"projects"`
		Branch       string    `json:"branch"`
		FilesChanged int       `json:"files_changed"`
		Relation     string    `json:"relation"`
		CanMessage   bool      `json:"can_message"`
	}
	out := []row{}
	for _, x := range all {
		if x.ID == c.Agent.ID || (a.Name != "" && !strings.Contains(strings.ToLower(x.Name), strings.ToLower(a.Name))) {
			continue
		}
		r := row{ID: x.ID, Name: x.Name, Kind: x.Kind, Status: x.Status, StatusText: x.StatusText, Projects: []string{}, Relation: core.Relation(c.Agent, x)}
		if x.ParentID != "" {
			n := names[x.ParentID]
			if n == "" {
				n = x.ParentName
			}
			r.Parent = &catBrief{ID: x.ParentID, Name: n}
		}
		ids := append([]string{}, x.ProjectIDs...)
		if x.ProjectID != "" {
			ids = append([]string{x.ProjectID}, ids...)
		}
		seen := map[string]bool{}
		for _, id := range ids {
			if n := pn[id]; n != "" && !seen[id] {
				seen[id] = true
				r.Projects = append(r.Projects, n)
			}
		}
		v := c.M.AgentView(ctx, x)
		r.Branch, r.FilesChanged = v.Branch, v.Changes.Files
		r.CanMessage, _ = c.M.CanMessage(ctx, c.Agent, x)
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// catRelations is whoami's "relations": parent, children, siblings and projects of the caller.
func catRelations(ctx context.Context, c *Call) map[string]any {
	rel := map[string]any{"parent": nil, "children": []catBrief{}, "siblings": []catBrief{}, "projects": []catBrief{}}
	if c.Agent.ParentID != "" {
		if p, err := c.M.DB.GetAgent(ctx, c.Agent.ParentID); err == nil {
			rel["parent"] = catBrief{p.ID, p.Name}
		}
	}
	children, siblings := []catBrief{}, []catBrief{}
	all, _ := c.M.DB.ListAgents(ctx, "", "", false)
	for _, x := range all {
		switch {
		case x.ParentID == c.Agent.ID:
			children = append(children, catBrief{x.ID, x.Name})
		case c.Agent.ParentID != "" && x.ParentID == c.Agent.ParentID && x.ID != c.Agent.ID:
			siblings = append(siblings, catBrief{x.ID, x.Name})
		}
	}
	rel["children"], rel["siblings"] = children, siblings
	pn := projectNames(ctx, c)
	projects := []catBrief{}
	ids := append([]string{}, c.Agent.ProjectIDs...)
	if c.Agent.ProjectID != "" {
		ids = append([]string{c.Agent.ProjectID}, ids...)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !seen[id] && pn[id] != "" {
			seen[id] = true
			projects = append(projects, catBrief{id, pn[id]})
		}
	}
	rel["projects"] = projects
	return rel
}

func toolLocalLLM(ctx context.Context, c *Call) (any, error) {
	var a struct {
		Prompt, System string
		MaxTokens      int `json:"max_tokens"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	res, err := c.M.Local.Chat(ctx, localmodel.ChatRequest{Prompt: a.Prompt, System: a.System, MaxTokens: a.MaxTokens})
	if err != nil {
		return nil, err // one sentence, never a fallback to a cloud model
	}
	return res, nil
}
