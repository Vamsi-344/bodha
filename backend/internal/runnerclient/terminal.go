// Package runnerclient connects the API to the private runner Unix socket.
package runnerclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"bodha/backend/internal/runner"
	"github.com/gorilla/websocket"
)

type Client struct {
	http   *http.Client
	dialer websocket.Dialer
}

func New(socket string) (*Client, error) {
	if !filepath.IsAbs(socket) {
		return nil, errors.New("absolute runner socket path required")
	}
	dir := filepath.Dir(socket)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != filepath.Clean(dir) {
		return nil, errors.New("runner socket directory must not traverse symlinks")
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0700 {
		return nil, errors.New("runner socket directory is not private")
	}
	dirStat, ok := dirInfo.Sys().(*syscall.Stat_t)
	if !ok || int(dirStat.Uid) != os.Geteuid() {
		return nil, errors.New("runner socket directory has wrong owner")
	}
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("runner socket is not private")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() {
		return nil, errors.New("runner socket has wrong owner")
	}
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}
	return &Client{
		http:   &http.Client{Transport: &http.Transport{DialContext: dial}, Timeout: 10 * time.Second},
		dialer: websocket.Dialer{NetDialContext: dial, HandshakeTimeout: 10 * time.Second},
	}, nil
}

func (c *Client) request(ctx context.Context, method, path string, input any, out any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://runner"+path, body)
	if err != nil {
		return err
	}
	response, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusConflict {
		return runner.ErrFileConflict
	}
	if response.StatusCode != http.StatusOK {
		return errors.New("runner unavailable")
	}
	limit := int64(1024)
	if strings.HasPrefix(path, "/v1/file/") {
		limit = 512 << 10
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return errors.New("invalid runner response")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(out) != nil {
		return errors.New("invalid runner response")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return errors.New("invalid runner response")
	}
	return nil
}

func (c *Client) ReadFile(ctx context.Context, id string, generation int, path string) (runner.WorkspaceFile, error) {
	var result runner.WorkspaceFile
	input := struct {
		SessionID  string `json:"sessionId"`
		Generation int    `json:"generation"`
		Path       string `json:"path"`
	}{id, generation, path}
	err := c.request(ctx, http.MethodPost, "/v1/file/read", input, &result)
	if err == nil {
		err = validateFile(result, path)
	}
	return result, err
}

func (c *Client) WriteFile(ctx context.Context, id string, generation int, path, content, revision string) (runner.WorkspaceFile, error) {
	var result runner.WorkspaceFile
	input := struct {
		SessionID  string `json:"sessionId"`
		Generation int    `json:"generation"`
		Path       string `json:"path"`
		Content    string `json:"content"`
		Revision   string `json:"revision"`
	}{id, generation, path, content, revision}
	err := c.request(ctx, http.MethodPost, "/v1/file/write", input, &result)
	if err == nil {
		err = validateFile(result, path)
		if err == nil && result.Content != content {
			err = errors.New("runner returned unexpected file content")
		}
	}
	return result, err
}

func validateFile(file runner.WorkspaceFile, path string) error {
	if file.Path != path || !utf8.ValidString(file.Content) || len([]byte(file.Content)) > 64<<10 {
		return errors.New("invalid runner workspace response")
	}
	hash := sha256.Sum256([]byte(file.Content))
	if file.Revision != hex.EncodeToString(hash[:]) {
		return errors.New("invalid runner workspace revision")
	}
	return nil
}

func (c *Client) Ready(ctx context.Context) (bool, error) {
	var status struct {
		Status string `json:"status"`
		Labs   string `json:"labs"`
	}
	if err := c.request(ctx, http.MethodGet, "/readyz", nil, &status); err != nil {
		return false, err
	}
	return status.Status == "ready" && status.Labs == "ready", nil
}

func (c *Client) Running(ctx context.Context, id string, generation int) (bool, error) {
	var status struct {
		Running *bool `json:"running"`
	}
	input := struct {
		SessionID  string `json:"sessionId"`
		Generation int    `json:"generation"`
	}{id, generation}
	if err := c.request(ctx, http.MethodPost, "/v1/status", input, &status); err != nil {
		return false, err
	}
	if status.Running == nil {
		return false, errors.New("invalid runner response")
	}
	return *status.Running, nil
}

func (c *Client) OpenTerminal(ctx context.Context, id string, generation int) (*websocket.Conn, error) {
	query := url.Values{"sessionId": {id}, "generation": {strconv.Itoa(generation)}}
	conn, response, err := c.dialer.DialContext(ctx, "ws://runner/v1/terminal?"+query.Encode(), nil)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	return conn, err
}

func (c *Client) ValidateSearch(ctx context.Context, in runner.AssessmentInput) ([]runner.Check, error) {
	var checks []runner.Check
	err := c.request(ctx, http.MethodPost, "/v1/validate", in, &checks)
	return checks, err
}
