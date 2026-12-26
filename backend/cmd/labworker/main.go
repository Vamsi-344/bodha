// labworker performs cleanup and only provisions when the runner advertises readiness.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"bodha/backend/internal/lab"
	"github.com/jackc/pgx/v5/pgxpool"
)

type cleanupClient struct{ client *http.Client }

func newCleanupClient(socket string) cleanupClient {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	return cleanupClient{client: &http.Client{Transport: transport, Timeout: 95 * time.Second}}
}

func (r cleanupClient) Destroy(ctx context.Context, id string, generation int) error {
	body, err := json.Marshal(struct {
		SessionID  string `json:"sessionId"`
		Generation int    `json:"generation"`
	}{id, generation})
	if err != nil {
		return err
	}
	return r.post(ctx, "/v1/destroy", body)
}

func (r cleanupClient) Provision(ctx context.Context, id string, generation int, expiresAt time.Time) error {
	body, err := json.Marshal(struct {
		SessionID  string    `json:"sessionId"`
		Generation int       `json:"generation"`
		ExpiresAt  time.Time `json:"expiresAt"`
	}{id, generation, expiresAt})
	if err != nil {
		return err
	}
	return r.post(ctx, "/v1/provision", body)
}

func (r cleanupClient) Running(ctx context.Context, id string, generation int) (bool, error) {
	body, err := json.Marshal(struct {
		SessionID  string `json:"sessionId"`
		Generation int    `json:"generation"`
	}{id, generation})
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://runner/v1/status", bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := r.client.Do(req)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return false, errors.New("runner status unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 1025))
	if err != nil || len(data) > 1024 {
		return false, errors.New("invalid runner status")
	}
	var result struct {
		Running *bool `json:"running"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result) != nil || result.Running == nil {
		return false, errors.New("invalid runner status")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return false, errors.New("invalid runner status")
	}
	return *result.Running, nil
}

func (r cleanupClient) ready(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://runner/readyz", nil)
	if err != nil {
		return false
	}
	response, err := r.client.Do(req)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 1025))
	if err != nil || len(data) > 1024 {
		return false
	}
	var readiness struct {
		Status string `json:"status"`
		Labs   string `json:"labs"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&readiness) != nil || readiness.Status != "ready" || readiness.Labs != "ready" {
		return false
	}
	var extra any
	return decoder.Decode(&extra) == io.EOF
}

func (r cleanupClient) post(ctx context.Context, path string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://runner"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("runner cleanup failed")
	}
	var result struct {
		OK bool `json:"ok"`
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 1025))
	if err != nil || len(data) > 1024 {
		return errors.New("invalid runner cleanup response")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil || !result.OK {
		return errors.New("invalid runner cleanup response")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return errors.New("invalid runner cleanup response")
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	databaseURL, socket := os.Getenv("DATABASE_URL"), os.Getenv("BODHA_RUNNER_SOCKET")
	if databaseURL == "" || !filepath.IsAbs(socket) {
		return errors.New("DATABASE_URL and an absolute BODHA_RUNNER_SOCKET are required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	runtime := newCleanupClient(socket)
	defer runtime.client.CloseIdleConnections()
	store := lab.Store{DB: db}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		operation, cancel := context.WithTimeout(ctx, 100*time.Second)
		err = store.CleanupOnce(operation, runtime)
		if err == nil {
			err = store.ReconcileReady(operation, runtime)
		}
		if err == nil && runtime.ready(operation) {
			err = store.ProvisionOnce(operation, runtime)
		}
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("lab cleanup failed: %v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
