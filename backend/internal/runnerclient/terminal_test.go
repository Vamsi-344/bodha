package runnerclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bodha/backend/internal/runner"
	"github.com/gorilla/websocket"
)

func TestClientUsesPrivateUnixSocket(t *testing.T) {
	base, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(base, "bodha-client-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "runner.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ready","labs":"ready"}`))
	})
	mux.HandleFunc("POST /v1/status", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"running":true}`)) })
	mux.HandleFunc("POST /v1/file/read", func(w http.ResponseWriter, _ *http.Request) {
		hash := sha256.Sum256([]byte("example"))
		_ = json.NewEncoder(w).Encode(runner.WorkspaceFile{Path: "solution.py", Content: "example", Revision: hex.EncodeToString(hash[:])})
	})
	mux.HandleFunc("POST /v1/file/write", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "conflict", http.StatusConflict) })
	mux.HandleFunc("GET /v1/terminal", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("generation") != "2" || r.URL.Query().Get("sessionId") != "123e4567-e89b-12d3-a456-426614174000" {
			t.Error("wrong session identity")
		}
		upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" }}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			_ = conn.WriteJSON(map[string]string{"type": "status", "state": "ready"})
			_ = conn.Close()
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	client, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if _, err = New(path); err == nil {
		t.Fatal("world-accessible runner socket accepted")
	}
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if ready, err := client.Ready(ctx); err != nil || !ready {
		t.Fatalf("readiness: %v %v", ready, err)
	}
	id := "123e4567-e89b-12d3-a456-426614174000"
	if running, err := client.Running(ctx, id, 2); err != nil || !running {
		t.Fatalf("status: %v %v", running, err)
	}
	file, err := client.ReadFile(ctx, id, 2, "solution.py")
	if err != nil || file.Content != "example" {
		t.Fatalf("file read: %#v %v", file, err)
	}
	if _, err = client.WriteFile(ctx, id, 2, "solution.py", "new", file.Revision); !errors.Is(err, runner.ErrFileConflict) {
		t.Fatalf("file conflict: %v", err)
	}
	conn, err := client.OpenTerminal(ctx, id, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var message map[string]string
	if err = conn.ReadJSON(&message); err != nil || message["state"] != "ready" {
		t.Fatalf("terminal: %#v %v", message, err)
	}
}
