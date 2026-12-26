package runner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeRuntime struct{ calls int }

func (f *fakeRuntime) Provision(context.Context, string, int) error { f.calls++; return nil }
func (f *fakeRuntime) Destroy(context.Context, string, int) error   { f.calls++; return nil }
func (f *fakeRuntime) Running(context.Context, string, int) (bool, error) {
	f.calls++
	return false, nil
}
func TestPrivateProtocolValidation(t *testing.T) {
	f := &fakeRuntime{}
	h := Handler(f)
	tests := []struct {
		body string
		code int
	}{
		{`{"sessionId":"123e4567-e89b-12d3-a456-426614174000","generation":1}`, 503},
		{`{"sessionId":"../../host","generation":1}`, 400},
		{`{"sessionId":"123e4567-e89b-12d3-a456-426614174000","generation":1,"image":"untrusted"}`, 400},
		{`{"sessionId":"123e4567-e89b-12d3-a456-426614174000","generation":1} {}`, 400},
	}
	for _, tc := range tests {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/provision", strings.NewReader(tc.body)))
		if w.Code != tc.code {
			t.Fatalf("code=%d want=%d", w.Code, tc.code)
		}
	}
	if f.calls != 0 {
		t.Fatalf("unexpected runtime calls: %d", f.calls)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/destroy", strings.NewReader(`{"sessionId":"123e4567-e89b-12d3-a456-426614174000","generation":1}`)))
	if w.Code != 200 || f.calls != 1 {
		t.Fatal("managed cleanup must remain available")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/status", strings.NewReader(`{"sessionId":"123e4567-e89b-12d3-a456-426614174000","generation":1}`)))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"running":false`) || f.calls != 2 {
		t.Fatal("managed status was not returned")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	if w.Code != 503 {
		t.Fatal("runner advertised browser readiness")
	}
}
