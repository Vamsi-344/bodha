package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCleanupResponseMustConfirmSuccess(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		ok     bool
	}{
		{200, `{"ok":true}`, true},
		{200, `{"ok":false}`, false},
		{200, `{"ok":true} {}`, false},
		{200, `{"ok":true,"other":1}`, false},
		{200, `{"ok":true}` + strings.Repeat(" ", 1024), false},
		{503, `{"ok":true}`, false},
	} {
		client := cleanupClient{client: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodPost || req.URL.Path != "/v1/destroy" {
				t.Fatal("wrong cleanup request")
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
		})}}
		err := client.Destroy(context.Background(), "123e4567-e89b-12d3-a456-426614174000", 1)
		if (err == nil) != tc.ok {
			t.Fatalf("status %d body %q: %v", tc.status, tc.body, err)
		}
	}
}

func TestCleanupUsesPrivateUnixSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bodha-socket-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "runner.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/destroy" {
			t.Error("unexpected request")
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	client := newCleanupClient(socket)
	defer client.client.CloseIdleConnections()
	if err := client.Destroy(context.Background(), "123e4567-e89b-12d3-a456-426614174000", 1); err != nil {
		t.Fatal(err)
	}
}
