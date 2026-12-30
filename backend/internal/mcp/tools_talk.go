package mcp

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

// talkTools is the registry area for talking to the user: questions, purrs, review requests, attachments.
func talkTools() []Tool {
	return []Tool{
		{Name: "ask_user", Description: "Ask for a decision you cannot make; it goes to your Purrvisor if you have one, else the user. Returns at once; the answer arrives as a notification.", Schema: `{"type":"object","properties":{"question":{"type":"string","description":"Plain text."},"body":{"type":"string","description":"Markdown details."},"options":{"type":"array","items":{"type":"string"}},"attachments":{"type":"array","items":{"type":"string"},"description":"Attachment ids."}},"required":["question"]}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Question, Body       string
				Options, Attachments []string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if sup, ok := supervisor(ctx, c); ok {
				text := fmt.Sprintf("%s (agent id %s) asks you: %s", c.Agent.Name, c.Agent.ID, a.Question)
				if a.Body != "" {
					text += "\n\n" + a.Body
				}
				if len(a.Options) > 0 {
					text += "\nOptions: " + strings.Join(a.Options, " | ")
				}
				record := strings.TrimPrefix(text, fmt.Sprintf("%s (agent id %s) asks you: ", c.Agent.Name, c.Agent.ID))
				text += "\n\nAnswer with message_agent. If you cannot decide this yourself, escalate with ask_user (it goes to the user as a Hairball) and relay the answer."
				if _, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: sup, Kind: "question", Text: record, Deliver: text}); err != nil {
					return nil, err
				}
				return map[string]string{"note": "Question sent to your Purrvisor " + sup.Name + ". Continue other work or end your turn: the answer is attached to the result of your next Meowstro tool call, or starts a new turn once this one has ended."}, nil
			}
			f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "question", Title: a.Question, Body: a.Body, Options: a.Options, Attachments: a.Attachments})
			if err != nil {
				return nil, err
			}
			return map[string]string{"feed_id": f.ID, "note": "Question posted for the user. End your turn or continue other work; the answer will arrive as a notification."}, nil
		}},
		{Name: "post_to_feed", Hidden: true, Description: "Alias of post_purr.", Schema: `{"type":"object","properties":{"markdown":{"type":"string","description":"The update text, in markdown. Required; the argument is named markdown, not text or message."},"title":{"type":"string","description":"Plain text, no markdown."},"attachments":{"type":"array","items":{"type":"string"},"description":"attachment_ids from attach_file or screenshot."}},"required":["markdown"],"additionalProperties":false}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Markdown, Title     string
				Text, Body, Message string // common mistakes for markdown: accepted
				Attachments         []string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Markdown) == "" {
				a.Markdown = ifEmpty(a.Text, a.Body, a.Message)
				if a.Markdown != "" {
					slog.Warn("post_purr: used an alias argument for markdown", "agent", c.Agent.ID, "args", truncate(string(c.Args), 200))
				}
			}
			if strings.TrimSpace(a.Markdown) == "" {
				slog.Warn("post_purr rejected: empty markdown", "agent", c.Agent.ID, "args", truncate(string(c.Args), 200))
				return nil, fmt.Errorf("markdown is required: post_purr(markdown, title?, attachments?); got arguments %s", truncate(string(c.Args), 200))
			}
			f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "purr", Title: ifEmpty(a.Title, firstLine(a.Markdown), "Message"), Body: a.Markdown, Attachments: a.Attachments})
			if err != nil {
				return nil, err
			}
			return map[string]string{"feed_id": f.ID}, nil
		}},
		{Name: "post_purr", Description: "Post a progress update to the user's Purrs feed (never blocks; use ask_user for answers).", Schema: `{"type":"object","properties":{"markdown":{"type":"string","description":"Update text in markdown (required)."},"title":{"type":"string","description":"Plain text."},"attachments":{"type":"array","items":{"type":"string"},"description":"Attachment ids."}},"required":["markdown"],"additionalProperties":false}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct {
				Markdown, Title     string
				Text, Body, Message string // common mistakes for markdown: accepted
				Attachments         []string
			}
			if err := c.Bind(&a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Markdown) == "" {
				a.Markdown = ifEmpty(a.Text, a.Body, a.Message)
				if a.Markdown != "" {
					slog.Warn("post_purr: used an alias argument for markdown", "agent", c.Agent.ID, "args", truncate(string(c.Args), 200))
				}
			}
			if strings.TrimSpace(a.Markdown) == "" {
				slog.Warn("post_purr rejected: empty markdown", "agent", c.Agent.ID, "args", truncate(string(c.Args), 200))
				return nil, fmt.Errorf("markdown is required: post_purr(markdown, title?, attachments?); got arguments %s", truncate(string(c.Args), 200))
			}
			f, err := c.M.PostFeed(ctx, core.FeedSpec{AgentID: c.Agent.ID, Kind: "purr", Title: ifEmpty(a.Title, firstLine(a.Markdown), "Message"), Body: a.Markdown, Attachments: a.Attachments})
			if err != nil {
				return nil, err
			}
			return map[string]string{"feed_id": f.ID}, nil
		}},
		{Name: "request_review", Description: "Ask for your worktree changes to be reviewed (your Purrvisor, else the user's feed).", Schema: `{"type":"object","properties":{"message":{"type":"string"}}}`, Run: func(ctx context.Context, c *Call) (any, error) {
			var a struct{ Message string }
			c.Bind(&a)
			if sup, ok := supervisor(ctx, c); ok {
				ch := c.M.AgentViewFresh(ctx, c.Agent).Changes
				summary := changeSummary(ch)
				if ch.Files == 0 {
					summary = nothingUnmergedText(ctx, c, c.Agent)
				}
				text := fmt.Sprintf("%s (agent id %s) asks for a review of its changes (%s). Look at them with get_diff; forward to the user only what needs the user (post_purr / ask_user / request_review).", c.Agent.Name, c.Agent.ID, summary)
				if a.Message != "" {
					text += "\n\n" + a.Message
				}
				record := a.Message
				if record == "" {
					record = "Please review my changes (" + summary + ")."
				}
				if _, err := c.M.SendCatMessage(ctx, core.CatSpec{From: c.Agent, To: sup, Kind: "review", Text: record, Deliver: text}); err != nil {
					return nil, err
				}
				return map[string]string{"note": "Review request sent to your Purrvisor " + sup.Name + "."}, nil
			}
			if files, err := c.M.AgentChanges(ctx, c.Agent.ID); err == nil && len(files) == 0 {
				return nothingUnmerged(ctx, c, c.Agent), nil
			}
			f, err := c.M.RequestReview(ctx, c.Agent.ID, a.Message)
			if err != nil {
				return nil, err
			}
			return map[string]string{"feed_id": f.ID}, nil
		}},
		{Name: "attach_file", Description: "Store a worktree image or file as an attachment; returns attachment_id.", Schema: `{"type":"object","properties":{"path":{"type":"string"},"mime":{"type":"string"}},"required":["path"]}`, Run: toolAttach},
		{Name: "screenshot", Description: "Screenshot a URL (needs a headless browser on this node); returns attachment_id.", Schema: `{"type":"object","properties":{"url":{"type":"string"},"width":{"type":"integer"},"height":{"type":"integer"}},"required":["url"]}`, Run: toolScreenshot},
	}
}

func toolAttach(ctx context.Context, c *Call) (any, error) {
	var a struct{ Path, Mime string }
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	root := c.Agent.WorktreePath
	if root == "" {
		return nil, bad("no worktree")
	}
	p := filepath.Join(root, a.Path)
	if r, err := filepath.Rel(root, p); err != nil || strings.HasPrefix(r, "..") {
		return nil, bad("path escapes the worktree")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, bad("cannot read file: %v", err)
	}
	if len(b) > 10<<20 {
		return nil, bad("file larger than 10 MiB")
	}
	mime := a.Mime
	if mime == "" {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".png":
			mime = "image/png"
		case ".jpg", ".jpeg":
			mime = "image/jpeg"
		case ".gif":
			mime = "image/gif"
		case ".svg":
			mime = "image/svg+xml"
		default:
			mime = "application/octet-stream"
		}
	}
	id, err := c.M.DB.PutAttachment(ctx, mime, b)
	return map[string]string{"attachment_id": id}, err
}

func toolScreenshot(ctx context.Context, c *Call) (any, error) {
	var a struct {
		URL           string `json:"url"`
		Width, Height int
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	browser := ""
	for _, b := range []string{"chromium", "chromium-browser", "google-chrome", "chrome", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"} {
		if strings.HasPrefix(b, "/") {
			if _, err := os.Stat(b); err == nil {
				browser = b
				break
			}
		} else if p, err := exec.LookPath(b); err == nil {
			browser = p
			break
		}
	}
	if browser == "" {
		return nil, bad("no headless browser available on this node (capability browser=false)")
	}
	if a.Width == 0 {
		a.Width = 1280
	}
	if a.Height == 0 {
		a.Height = 800
	}
	dir, err := os.MkdirTemp("", "meowstro-shot-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "s.png")
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, browser, "--headless=new", "--disable-gpu", "--no-sandbox", "--hide-scrollbars",
		fmt.Sprintf("--window-size=%d,%d", a.Width, a.Height), "--screenshot="+out, "--user-data-dir="+filepath.Join(dir, "profile"), a.URL)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("screenshot failed: %v: %s", err, truncate(stderr.String(), 300))
	}
	b, err := os.ReadFile(out)
	if err != nil {
		return nil, fmt.Errorf("screenshot produced no file")
	}
	id, err := c.M.DB.PutAttachment(ctx, "image/png", b)
	return map[string]string{"attachment_id": id}, err
}
