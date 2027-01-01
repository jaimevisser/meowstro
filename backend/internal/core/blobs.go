package core

import (
	"context"
	"errors"
	"fmt"
	"github.com/jaimevisser/meowstro/backend/internal/events"
	"io"
	"regexp"
	"sync"
	"time"

	"github.com/jaimevisser/meowstro/backend/internal/store"
)

// Blobs (docs/sync.md stage 3): attachment rows replicate as metadata; the bytes come from any peer by sha256.

const (
	blobBackgroundMax = 25 << 20 // larger blobs are fetched only when someone views them
	blobHardMax       = 64 << 20
	blobParallel      = 2
)

var shaHexRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ServeBlob is GET /mesh/blob/{sha256}.
func (m *Manager) ServeBlob(ctx context.Context, sha string) (data []byte, mime string, err error) {
	if !shaHexRE.MatchString(sha) {
		return nil, "", badf("bad sha256")
	}
	return m.DB.BlobBySHA(ctx, sha)
}

// fetchBlob asks the paired peers in turn for an attachment's bytes and stores them (verified by sha256).
func (m *Manager) fetchBlob(ctx context.Context, a store.Attachment) error {
	ns, err := m.DB.ListNodes(ctx)
	if err != nil {
		return err
	}
	last := errors.New("no peer to ask")
	for _, n := range ns {
		if n.IsSelf || n.URL == "" {
			continue
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		resp, err := m.peerReq(rctx, n.ID, "GET", "/mesh/blob/"+a.SHA256, nil)
		if err != nil {
			cancel()
			last = err
			continue
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			cancel()
			last = fmt.Errorf("%s answered %s", n.Name, resp.Status)
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, blobHardMax+1))
		resp.Body.Close()
		cancel()
		if err != nil || len(b) > blobHardMax {
			last = fmt.Errorf("%s: blob unreadable or too large", n.Name)
			continue
		}
		if err := m.DB.FillBlob(ctx, a.ID, b); err != nil {
			last = err // a wrong hash: try the next peer
			continue
		}
		return nil
	}
	return last
}

// EnsureBlob makes sure an attachment's bytes are here (GET /attachments/{id} of a replicated attachment).
func (m *Manager) EnsureBlob(ctx context.Context, id string) (store.Attachment, error) {
	a, err := m.DB.GetAttachment(ctx, id)
	if err != nil || !a.Remote {
		return a, err
	}
	if err := m.fetchBlob(ctx, a); err != nil {
		return a, fmt.Errorf("%w: image not available (its owner is offline?): %v", store.ErrNotFound, err)
	}
	return m.DB.GetAttachment(ctx, id)
}

// fetchBlobs is the background fetcher: up to blobParallel at a time, small blobs first, large ones only on demand.
func (m *Manager) fetchBlobs(ctx context.Context) {
	todo, err := m.DB.RemoteBlobs(ctx, blobBackgroundMax, 40)
	if err != nil || len(todo) == 0 {
		return
	}
	sem := make(chan struct{}, blobParallel)
	var wg sync.WaitGroup
	for _, a := range todo {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(a store.Attachment) {
			defer func() { <-sem; wg.Done() }()
			m.fetchBlob(ctx, a)
		}(a)
	}
	wg.Wait()
	m.Bus.Publish("sync.updated", "", "", events.SyncUpdated{Kind: "blobs"})
}
