package runner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

type Runtime interface {
	Destroy(context.Context, string, int) error
	Running(context.Context, string, int) (bool, error)
}

// Handler exposes a private operator-only protocol. Browser admission remains disabled.
func Handler(runtime Runtime) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "browser integration and lifecycle reconciliation are not ready", http.StatusServiceUnavailable)
	})
	handle := func(provision bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			defer r.Body.Close()
			var input struct {
				SessionID  string `json:"sessionId"`
				Generation int    `json:"generation"`
			}
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			if decoder.Decode(&input) != nil {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			var trailing any
			if decoder.Decode(&trailing) != io.EOF {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			if _, err := name(input.SessionID, input.Generation); err != nil {
				http.Error(w, "invalid session", http.StatusBadRequest)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
			defer cancel()
			// Provisioning is withheld until host-side TTL and reconciliation are enforced.
			if provision {
				http.Error(w, "runner lifecycle is not ready", http.StatusServiceUnavailable)
				return
			}
			err := runtime.Destroy(ctx, input.SessionID, input.Generation)
			if err != nil {
				http.Error(w, "runner operation failed", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}
	mux.HandleFunc("POST /v1/provision", handle(true))
	mux.HandleFunc("POST /v1/destroy", handle(false))
	mux.HandleFunc("POST /v1/status", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		defer r.Body.Close()
		var input struct {
			SessionID  string `json:"sessionId"`
			Generation int    `json:"generation"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		var trailing any
		if decoder.Decode(&trailing) != io.EOF {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if _, err := name(input.SessionID, input.Generation); err != nil {
			http.Error(w, "invalid session", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		running, err := runtime.Running(ctx, input.SessionID, input.Generation)
		if err != nil {
			http.Error(w, "runner operation failed", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Running bool `json:"running"`
		}{running})
	})
	return mux
}
