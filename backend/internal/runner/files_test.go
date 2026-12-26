package runner

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestWorkspaceRejectsUnapprovedPathsAndRevisions(t *testing.T) {
	d := &Docker{}
	id := "123e4567-e89b-12d3-a456-426614174000"
	for _, path := range []string{"../solution.py", "/workspace/solution.py", "other.py", "solution.py/.."} {
		if _, err := d.ReadFile(context.Background(), id, 1, path); !errors.Is(err, ErrFileUnavailable) {
			t.Fatalf("read path %q: %v", path, err)
		}
	}
	if _, err := d.WriteFile(context.Background(), id, 1, "solution.py", "data", "invalid"); !errors.Is(err, ErrFileUnavailable) {
		t.Fatalf("invalid revision: %v", err)
	}
	if _, err := d.WriteFile(context.Background(), id, 1, "solution.py", strings.Repeat("a", 65537), strings.Repeat("a", 64)); !errors.Is(err, ErrFileUnavailable) {
		t.Fatalf("oversize: %v", err)
	}
}
