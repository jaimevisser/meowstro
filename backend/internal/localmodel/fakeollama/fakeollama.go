// Package fakeollama is a tiny Ollama stand-in for tests: it serves /api/version and /api/chat, and /_env to
// show the environment the server was started with. Tests run it by re-executing their own test binary.
package fakeollama

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
)

// EnvVar makes a test binary act as the fake server (see Main).
const EnvVar = "GO_WANT_FAKE_OLLAMA"

// Main serves until killed; call it from TestMain when EnvVar is set. It listens on OLLAMA_HOST.
func Main() {
	mux := http.NewServeMux()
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
