package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestProvisionIncludesDeadlineAndReadinessFailsClosed(t *testing.T) {
	expires := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	client := cleanupClient{client: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/readyz" {
			return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("unavailable")), Header: make(http.Header)}, nil
		}
		var body struct {
			SessionID  string    `json:"sessionId"`
			Generation int       `json:"generation"`
			ExpiresAt  time.Time `json:"expiresAt"`
		}
		if req.URL.Path != "/v1/provision" || json.NewDecoder(req.Body).Decode(&body) != nil || body.Generation != 2 || !body.ExpiresAt.Equal(expires) || body.SessionID != "123e4567-e89b-12d3-a456-426614174000" {
			t.Error("wrong provision request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: make(http.Header)}, nil
	})}}
	if client.ready(context.Background()) {
		t.Fatal("unavailable runner was marked ready")
	}
	if err := client.Provision(context.Background(), "123e4567-e89b-12d3-a456-426614174000", 2, expires); err != nil {
		t.Fatal(err)
	}
}

func TestReadinessRequiresExplicitLabReadiness(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"status":"ready","labs":"ready"}`, true},
		{`{"status":"ok"}`, false},
		{`{"status":"ready","labs":"unavailable"}`, false},
		{`{"status":"ready","labs":"ready"} {}`, false},
	} {
		client := cleanupClient{client: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
		})}}
		if got := client.ready(context.Background()); got != tc.want {
			t.Fatalf("body %q: ready=%v", tc.body, got)
		}
	}
}

func TestRunningRequiresExplicitStatus(t *testing.T) {
	for _, tc := range []struct {
		status  int
		body    string
		want    bool
		wantErr bool
	}{
		{200, `{"running":true}`, true, false},
		{200, `{"running":false}`, false, false},
		{200, `{}`, false, true},
		{200, `{"running":false} {}`, false, true},
		{503, `{"running":false}`, false, true},
	} {
		client := cleanupClient{client: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
		})}}
		got, err := client.Running(context.Background(), "123e4567-e89b-12d3-a456-426614174000", 1)
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Fatalf("status %d body %q: running=%v err=%v", tc.status, tc.body, got, err)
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
