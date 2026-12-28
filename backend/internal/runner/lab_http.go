package runner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// LabRuntime is the rootless sandbox boundary for the private lab protocol.
type LabRuntime interface {
	Runtime
	WorkspaceRuntime
	Provision(context.Context, string, int, time.Time) error
	OpenTerminal(context.Context, string, int) (*Terminal, error)
	WatchdogHealthy(time.Time) error
}

// LabHandler must only run on the runner-owned private Unix socket.
// The default operator Handler remains closed until dedicated-host tests pass.
func LabHandler(runtime LabRuntime) http.Handler {
	mux := http.NewServeMux()
	ready := func() bool { return runtime.WatchdogHealthy(time.Now()) == nil }
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !ready() {
			http.Error(w, "watchdog unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ready","labs":"ready"}`))
	})
	mux.HandleFunc("POST /v1/provision", func(w http.ResponseWriter, r *http.Request) {
		if !ready() {
			http.Error(w, "watchdog unavailable", http.StatusServiceUnavailable)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		defer r.Body.Close()
		var input struct {
			SessionID  string    `json:"sessionId"`
			Generation int       `json:"generation"`
			ExpiresAt  time.Time `json:"expiresAt"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var extra any
		if decoder.Decode(&input) != nil || decoder.Decode(&extra) != io.EOF {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if _, err := name(input.SessionID, input.Generation); err != nil || !input.ExpiresAt.After(time.Now()) || input.ExpiresAt.After(time.Now().Add(30*time.Minute)) {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		if err := runtime.Provision(ctx, input.SessionID, input.Generation, input.ExpiresAt); err != nil {
			http.Error(w, "runner unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	workspace := http.StripPrefix("/v1/file", PrivateWorkspaceHandler(runtime))
	terminal := PrivateTerminalHandler(func(ctx context.Context, id string, generation int) (TerminalStream, error) {
		return runtime.OpenTerminal(ctx, id, generation)
	})
	guard := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !ready() {
				http.Error(w, "watchdog unavailable", http.StatusServiceUnavailable)
				return
			}
			h.ServeHTTP(w, r)
		})
	}
	mux.Handle("/v1/file/", guard(workspace))
	mux.Handle("/v1/terminal", guard(terminal))
	mux.Handle("POST /v1/validate", guard(assessmentHandler(runtime)))
	mux.Handle("/", Handler(runtime))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" {
			http.Error(w, "invalid origin", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
