package runner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

type testWorkspace struct{ calls int }

func (w *testWorkspace) ReadFile(context.Context, string, int, string) (WorkspaceFile, error) {
	w.calls++
	return WorkspaceFile{Path: "solution.py", Content: "example", Revision: strings.Repeat("a", 64)}, nil
}
func (w *testWorkspace) WriteFile(context.Context, string, int, string, string, string) (WorkspaceFile, error) {
	w.calls++
	return WorkspaceFile{}, ErrFileConflict
}

func TestPrivateWorkspaceValidation(t *testing.T) {
	w := &testWorkspace{}
	h := PrivateWorkspaceHandler(w)
	for _, tc := range []struct {
		path, body string
		want       int
	}{
		{"/read", `{"sessionId":"123e4567-e89b-12d3-a456-426614174000","generation":1,"path":"solution.py"}`, 200},
		{"/read", `{"sessionId":"123e4567-e89b-12d3-a456-426614174000","generation":1,"path":"../secret"}`, 400},
		{"/read", `{"sessionId":"123e4567-e89b-12d3-a456-426614174000","generation":1,"path":"solution.py","unknown":1}`, 400},
		{"/write", `{"sessionId":"123e4567-e89b-12d3-a456-426614174000","generation":1,"path":"solution.py","content":"x","revision":"old"}`, 409},
	} {
		response := httptest.NewRecorder()
		h.ServeHTTP(response, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
		if response.Code != tc.want {
			t.Fatalf("%s: got %d want %d", tc.path, response.Code, tc.want)
		}
	}
	if w.calls != 2 {
		t.Fatalf("invalid requests reached runtime: %d calls", w.calls)
	}
}
