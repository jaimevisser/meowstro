package mcp

import (
	"context"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/core"
)

func toolTerminalSend(ctx context.Context, c *Call) (any, error) {
	var a struct {
		Text     string
		Enter    *bool
		WaitSecs int    `json:"wait_secs"`
		ItemID   string `json:"item_id"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if a.WaitSecs <= 0 {
		a.WaitSecs = 3
	}
	if a.WaitSecs > 60 {
		a.WaitSecs = 60
	}
	item, p, err := c.M.AgentTerminal(ctx, c.Agent, a.ItemID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, bad("terminal is not running")
	}
	p.WaitReady(5 * time.Second)
	_, out, unsub := p.Subscribe()
	defer unsub()
	text := a.Text
	if a.Enter == nil || *a.Enter {
		text += "\r"
	}
	if _, err := p.Write([]byte(text)); err != nil {
		return nil, err
	}
	var got []byte
	deadline := time.After(time.Duration(a.WaitSecs) * time.Second)
	quiet := time.NewTimer(time.Duration(a.WaitSecs) * time.Second)
	defer quiet.Stop()
	idle := 800 * time.Millisecond
loop:
	for {
		select {
		case b, ok := <-out:
			if !ok {
				break loop
			}
			got = append(got, b...)
			quiet.Reset(idle)
		case <-quiet.C:
			break loop
		case <-deadline:
			break loop
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return map[string]string{"item_id": item, "output": tailLines(core.StripANSI(string(got)), 200)}, nil
}

func toolTerminalRead(ctx context.Context, c *Call) (any, error) {
	var a struct {
		Lines  int
		ItemID string `json:"item_id"`
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if a.Lines <= 0 {
		a.Lines = 60
	}
	item, p, err := c.M.AgentTerminal(ctx, c.Agent, a.ItemID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, bad("terminal is not running")
	}
	backlog, _, unsub := p.Subscribe()
	unsub()
	return map[string]string{"item_id": item, "output": tailLines(core.StripANSI(string(backlog)), a.Lines)}, nil
}
