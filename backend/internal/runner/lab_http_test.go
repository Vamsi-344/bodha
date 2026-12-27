package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type labHTTPRuntime struct {
	watchdogErr error
	provisions  int
}

func (*labHTTPRuntime) Destroy(context.Context, string, int) error         { return nil }
func (*labHTTPRuntime) Running(context.Context, string, int) (bool, error) { return true, nil }
func (*labHTTPRuntime) ReadFile(context.Context, string, int, string) (WorkspaceFile, error) {
	return WorkspaceFile{}, nil
}
func (*labHTTPRuntime) WriteFile(context.Context, string, int, string, string, string) (WorkspaceFile, error) {
	return WorkspaceFile{}, nil
}
func (*labHTTPRuntime) OpenTerminal(context.Context, string, int) (*Terminal, error) {
	return nil, errors.New("unavailable")
}
func (r *labHTTPRuntime) WatchdogHealthy(time.Time) error { return r.watchdogErr }
func (r *labHTTPRuntime) Provision(context.Context, string, int, time.Time) error {
	r.provisions++
	return nil
}

func TestLabProtocolRequiresHealthyWatchdogAndBoundedInput(t *testing.T) {
	runtime := &labHTTPRuntime{watchdogErr: ErrWatchdogUnavailable}
	h := LabHandler(runtime)
	id := "123e4567-e89b-12d3-a456-426614174000"
	valid := fmt.Sprintf(`{"sessionId":%q,"generation":1,"expiresAt":%q}`, id, time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano))
	request := func(method, path, body, origin string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		h.ServeHTTP(w, r)
		return w.Code
	}
	if request("GET", "/readyz", "", "") != 503 || request("POST", "/v1/provision", valid, "") != 503 {
		t.Fatal("unhealthy watchdog allowed admission")
	}
	runtime.watchdogErr = nil
	if request("GET", "/readyz", "", "") != 200 || request("POST", "/v1/provision", valid, "https://attacker.invalid") != 403 {
		t.Fatal("private protocol readiness or origin check failed")
	}
	if request("POST", "/v1/provision", strings.TrimSuffix(valid, "}")+`,"image":"untrusted"}`, "") != 400 ||
		request("POST", "/v1/provision", valid+` {}`, "") != 400 {
		t.Fatal("malformed provisioning request accepted")
	}
	if request("POST", "/v1/provision", valid, "") != 200 || runtime.provisions != 1 {
		t.Fatal("valid provisioning request rejected")
	}
}
