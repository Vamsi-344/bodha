package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

type WorkspaceRuntime interface {
	ReadFile(context.Context, string, int, string) (WorkspaceFile, error)
	WriteFile(context.Context, string, int, string, string, string) (WorkspaceFile, error)
}

// PrivateWorkspaceHandler is for the protected runner Unix socket. It is not
// mounted by Handler while browser admission remains disabled.
func PrivateWorkspaceHandler(runtime WorkspaceRuntime) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || (r.URL.Path != "/read" && r.URL.Path != "/write") {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
		defer r.Body.Close()
		var input struct {
			SessionID  string `json:"sessionId"`
			Generation int    `json:"generation"`
			Path       string `json:"path"`
			Content    string `json:"content"`
			Revision   string `json:"revision"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var extra any
		if decoder.Decode(&input) != nil || decoder.Decode(&extra) != io.EOF {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if _, err := name(input.SessionID, input.Generation); err != nil || input.Path != "solution.py" || len([]byte(input.Content)) > 64<<10 {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		var result WorkspaceFile
		var err error
		if r.URL.Path == "/read" {
			if input.Content != "" || input.Revision != "" {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			result, err = runtime.ReadFile(ctx, input.SessionID, input.Generation, input.Path)
		} else {
			result, err = runtime.WriteFile(ctx, input.SessionID, input.Generation, input.Path, input.Content, input.Revision)
		}
		if errors.Is(err, ErrFileConflict) {
			http.Error(w, "revision conflict", http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, "workspace unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
}
