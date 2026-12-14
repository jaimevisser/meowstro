// Package fakeollama is a tiny Ollama stand-in for tests: it serves /api/version and /api/chat, and /_env to
// show the environment the server was started with. Tests run it by re-executing their own test binary.
package fakeollama

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// EnvVar makes a test binary act as the fake server (see Main).
const EnvVar = "GO_WANT_FAKE_OLLAMA"

// Main serves until killed; call it from TestMain when EnvVar is set. It listens on OLLAMA_HOST.
func Main() {
	mux := http.NewServeMux()
	var mu sync.Mutex
	installed := []string{"qwen3:4b-instruct"}
	if v, ok := os.LookupEnv("FAKE_OLLAMA_MODELS"); ok {
		installed = nil
		for _, m := range strings.Split(v, ",") {
			if m != "" {
				installed = append(installed, m)
			}
		}
	}
	mux.HandleFunc("/api/tags", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var ms []map[string]any
		for _, m := range installed {
			ms = append(ms, map[string]any{"name": m, "size": 2500000000})
		}
		json.NewEncoder(w).Encode(map[string]any{"models": ms})
	})
	// /api/pull streams NDJSON progress. "slow:model" never finishes (until the client goes away), "fail:model" errors.
	mux.HandleFunc("/api/pull", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model  string
			Stream *bool
		}
		json.NewDecoder(r.Body).Decode(&req)
		fl, _ := w.(http.Flusher)
		line := func(v any) {
			json.NewEncoder(w).Encode(v)
			if fl != nil {
				fl.Flush()
			}
		}
		line(map[string]any{"status": "pulling manifest"})
		switch req.Model {
		case "fail:model":
			line(map[string]any{"error": "pull model manifest: file does not exist"})
			return
		case "slow:model":
			for i := 1; ; i++ {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(60 * time.Millisecond):
				}
				line(map[string]any{"status": "pulling abc", "digest": "sha256:abc", "total": 1000, "completed": i})
			}
		}
		for _, c := range []int{250, 500, 1000} {
			time.Sleep(300 * time.Millisecond)
			line(map[string]any{"status": "pulling abc", "digest": "sha256:abc", "total": 1000, "completed": c})
		}
		mu.Lock()
		installed = append(installed, req.Model)
		mu.Unlock()
		line(map[string]any{"status": "success"})
	})
	mux.HandleFunc("/api/version", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"version":"0.0.0-fake"}`)) })
	mux.HandleFunc("/_env", func(w http.ResponseWriter, r *http.Request) {
		env := map[string]string{}
		for _, kv := range os.Environ() {
			if k, v, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "OLLAMA_") {
				env[k] = v
			}
		}
		json.NewEncoder(w).Encode(env)
	})
	mux.HandleFunc("/api/chat", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string
			Messages []struct{ Role, Content string }
			Stream   *bool
			Think    *bool
			Options  struct {
				NumPredict int `json:"num_predict"`
			}
		}
		json.NewDecoder(r.Body).Decode(&req)
		if req.Model == "missing:model" {
			w.WriteHeader(404)
			w.Write([]byte(`{"error":"model 'missing:model' not found"}`))
			return
		}
		if req.Stream == nil || *req.Stream || req.Think == nil || *req.Think || req.Options.NumPredict == 0 {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"fake: stream/think/num_predict not set as expected"}`))
			return
		}
		last := req.Messages[len(req.Messages)-1].Content
		switch req.Model {
		case "tags:model": // reasons out loud in the content, then closes with </think>
			json.NewEncoder(w).Encode(map[string]any{"model": req.Model, "done": true,
				"message": map[string]string{"role": "assistant", "content": "We are given a task. Steps: 1. think\n</think>\n\nthe final answer \n"}})
			return
		case "reasoning:model": // reasoning goes to message.thinking and the budget runs out before any content
			json.NewEncoder(w).Encode(map[string]any{"model": req.Model, "done": true,
				"message": map[string]string{"role": "assistant", "content": "", "thinking": "hmm, let me think about " + last}})
			return
		case "stray:model": // a stray </think> and nothing after it
			json.NewEncoder(w).Encode(map[string]any{"model": req.Model, "done": true,
				"message": map[string]string{"role": "assistant", "content": "still reasoning...</think>"}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"model": req.Model, "done": true, "prompt_eval_count": len(last) / 4,
			"message": map[string]string{"role": "assistant", "content": "fake reply to: " + last + " (num_predict " + itoa(req.Options.NumPredict) + ")"}})
	})
	addr := os.Getenv("OLLAMA_HOST")
	if addr == "" {
		addr = "127.0.0.1:11434"
	}
	http.ListenAndServe(addr, mux)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
