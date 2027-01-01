package core

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/jaimevisser/meowstro/backend/internal/core/deploy"
	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// FeedSpec creates a feed item ("needs you").
type FeedSpec struct {
	AgentID     string
	Kind        string // question | approval | diff (Hairballs) | purr (progress update) | message
	Title       string
	Body        string
	Options     []string
	Attachments []string
	DiffRef     any
	// KeepStatus leaves the cat's status alone (a secret ask from a running command: the cat is still working, and
	// AnswerFeed only resets a "waiting" status).
	KeepStatus bool
}

// PostFeed creates a feed item and notifies the UI.
func (m *Manager) PostFeed(ctx context.Context, s FeedSpec) (store.FeedItem, error) {
	a, err := m.DB.GetAgent(ctx, s.AgentID)
	if err != nil {
		return store.FeedItem{}, err
	}
	if strings.TrimSpace(s.Title) == "" {
		return store.FeedItem{}, badf("title/question is required")
	}
	orig := strings.TrimSpace(s.Title)
	if clean := CleanTitle(s.Title); clean != "" {
		s.Title = clean
	} else {
		s.Title = truncate(orig, titleMax)
	}
	// a question is its own title: when the title was cut, keep the full text in the body
	if s.Kind == "question" && strings.HasSuffix(s.Title, "…") {
		s.Body = strings.TrimSpace(orig + "\n\n" + s.Body)
	}
	opts, _ := json.Marshal(s.Options)
	if s.Options == nil {
		opts = []byte("[]")
	}
	var diff json.RawMessage
	if s.DiffRef != nil {
		diff, _ = json.Marshal(s.DiffRef)
	}
	f, err := m.createFeed(ctx, a, store.FeedItem{AgentID: s.AgentID, Kind: s.Kind, Title: s.Title, Body: s.Body, Options: opts, DiffRef: diff, Attachments: s.Attachments})
	if err != nil {
		return f, err
	}
	if (s.Kind == "question" || s.Kind == "approval") && !s.KeepStatus {
		m.setStatus(a, "waiting", truncate(s.Title, 120))
	}
	m.Bus.Publish("feed.created", a.ID, a.ProjectID, f)
	if m.Notify != nil && s.Kind != "purr" {
		m.Notify(a.Name+": "+f.Title, truncate(f.Body, 200))
	}
	return f, nil
}

func (m *Manager) hasOpenQuestion(ctx context.Context, agentID string) bool {
	items, _ := m.DB.ListFeed(ctx, "open")
	for _, f := range items {
		if f.AgentID == agentID && (f.Kind == "question" || f.Kind == "approval") {
			return true
		}
	}
	return false
}

// AnswerFeed resolves a feed item; the agent is poked with the answer (or a waiting approval is released).
// attachments are images (ids from POST /attachments) that travel with the answer like a chat message's images;
// only a question's answer takes them, and the asking cat's provider must accept images.
func (m *Manager) AnswerFeed(ctx context.Context, id, answer string, attachments ...string) error {
	f, err := m.DB.GetFeedItem(ctx, id)
	if err != nil {
		return err
	}
	if len(attachments) > 0 {
		if f.Kind != "question" {
			return badf("only a question's answer takes images")
		}
		asker, err := m.DB.GetAgent(ctx, f.AgentID)
		if err != nil {
			return err
		}
		if err := m.validateImages(ctx, asker, attachments); err != nil {
			return err
		}
	}
	if err := m.DB.ResolveFeed(ctx, id, "answered", answer); err != nil {
		return err
	}
	f, _ = m.DB.GetFeedItem(ctx, id)
	a, _ := m.DB.GetAgent(ctx, f.AgentID)
	m.Bus.Publish("feed.updated", f.AgentID, a.ProjectID, f)
	if m.loopAnswered(ctx, id, answer) || m.Deploy.Answer(ctx, id, answer) {
		if a.Status == "waiting" && !m.hasOpenQuestion(ctx, a.ID) {
			m.setStatus(a, "idle", "")
		}
		return nil
	}
	m.mu.Lock()
	w := m.waiters[id]
	delete(m.waiters, id)
	m.mu.Unlock()
	if mr, ok := feedMergeRequest(f); ok && w == nil {
		m.finishMergeRequest(ctx, mr, f.Title, answer)
	} else if w != nil {
		w <- answer
	} else if f.Kind == "question" && len(attachments) > 0 {
		text := fmt.Sprintf("User answered %q: %s", truncate(f.Title, 120), answer)
		blocks := []map[string]any{{"type": "text", "text": text}}
		for _, aid := range attachments {
			blocks = append(blocks, map[string]any{"type": "image", "attachment_id": aid})
		}
		m.addMessage(ctx, a, "user", blocks)
		m.enqueueWith(a.ID, text, attachments, "")
	} else if f.Kind == "question" || f.Kind == "diff" || f.Kind == "message" {
		m.Poke(f.AgentID, fmt.Sprintf("User answered %q: %s", truncate(f.Title, 120), answer))
	}
	if a.Status == "waiting" && !m.hasOpenQuestion(ctx, a.ID) {
		m.setStatus(a, "idle", "")
	}
	return nil
}

// DismissFeed closes a feed item without answering.
func (m *Manager) DismissFeed(ctx context.Context, id string) error {
	f, err := m.DB.GetFeedItem(ctx, id)
	if err != nil {
		return err
	}
	if err := m.DB.ResolveFeed(ctx, id, "dismissed", ""); err != nil {
		return err
	}
	f, _ = m.DB.GetFeedItem(ctx, id)
	a, _ := m.DB.GetAgent(ctx, f.AgentID)
	m.Bus.Publish("feed.updated", f.AgentID, a.ProjectID, f)
	m.Deploy.Answer(ctx, id, deploy.AnswerLater) // a dismissed "Restart now?" is a Later
	m.mu.Lock()
	w := m.waiters[id]
	delete(m.waiters, id)
	m.mu.Unlock()
	if w != nil {
		w <- "Deny"
	}
	if a.Status == "waiting" && !m.hasOpenQuestion(ctx, a.ID) {
		m.setStatus(a, "idle", "")
	}
	return nil
}

// RequestApproval blocks until the user allows or denies a tool call (used as Claude's permission prompt tool).
func (m *Manager) RequestApproval(ctx context.Context, agentID, tool string, input json.RawMessage) (bool, string, error) {
	body := "```json\n" + truncate(string(input), 1500) + "\n```"
	f, err := m.PostFeed(ctx, FeedSpec{AgentID: agentID, Kind: "approval", Title: "Allow " + strings.TrimPrefix(tool, "mcp__") + "?", Body: body, Options: []string{"Allow", "Deny"}})
	if err != nil {
		return false, "", err
	}
	ch := make(chan string, 1)
	m.mu.Lock()
	m.waiters[f.ID] = ch
	m.mu.Unlock()
	select {
	case ans := <-ch:
		return strings.EqualFold(ans, "allow") || strings.EqualFold(ans, "approve") || strings.EqualFold(ans, "yes"), ans, nil
	case <-ctx.Done():
		m.mu.Lock()
		delete(m.waiters, f.ID)
		m.mu.Unlock()
		m.DB.ResolveFeed(context.Background(), f.ID, "dismissed", "")
		return false, "", ctx.Err()
	}
}

var (
	reImage     = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	reLink      = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	reCode      = regexp.MustCompile("`+([^`]*)`+")
	reBlock     = regexp.MustCompile(`^(?:#{1,6}\s+|>+\s*|[-*+]\s+|\d+[.)]\s+)+`)
	reStrike    = regexp.MustCompile(`~~(\S(?:.*?\S)?)~~`)
	reBoldStar  = regexp.MustCompile(`\*\*(\S(?:.*?\S)?)\*\*`)
	reItalStar  = regexp.MustCompile(`\*([^\s*](?:[^*]*[^\s*])?)\*`)
	reBoldUnder = regexp.MustCompile(`(^|\W)__(\S(?:.*?\S)?)__($|\W)`)
	reItalUnder = regexp.MustCompile(`(^|\W)_([^\s_](?:[^_]*[^\s_])?)_($|\W)`)
	reSpaces    = regexp.MustCompile(`\s+`)
)

const titleMax = 80

// CleanTitle turns a feed title into one plain line: block markers (#, >, -, 1.), links, code spans and
// emphasis markers are stripped (underscores inside identifiers like snake_case_name stay), whitespace is collapsed
// and the result is cut to about titleMax characters on a word boundary with an ellipsis.
func CleanTitle(s string) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		l = reBlock.ReplaceAllString(strings.TrimSpace(l), "")
		if l != "" {
			lines = append(lines, l)
		}
	}
	t := strings.Join(lines, " ")
	t = reImage.ReplaceAllString(t, "$1")
	t = reLink.ReplaceAllString(t, "$1")
	t = reCode.ReplaceAllString(t, "$1")
	for i := 0; i < 3; i++ { // nested emphasis like ***x*** or **_x_**
		before := t
		t = reStrike.ReplaceAllString(t, "$1")
		t = reBoldStar.ReplaceAllString(t, "$1")
		t = reBoldUnder.ReplaceAllString(t, "$1$2$3")
		t = reItalStar.ReplaceAllString(t, "$1")
		t = reItalUnder.ReplaceAllString(t, "$1$2$3")
		if t == before {
			break
		}
	}
	t = strings.TrimSpace(reSpaces.ReplaceAllString(t, " "))
	if r := []rune(t); len(r) > titleMax {
		cut := string(r[:titleMax])
		if i := strings.LastIndex(cut, " "); i > titleMax/2 {
			cut = cut[:i]
		}
		t = strings.TrimRight(cut, " ,;:.-") + "…"
	}
	return t
}
