package runner

import "testing"

func TestCompareSearch(t *testing.T) {
	for _, tt := range []struct {
		output string
		passes int
	}{
		{"2\n-1\n0\n0\n3\n-1", 6},
		{"2\n-1\nnull\n0\n3\n-1", 5},
		{"2\n-1\n0\n0\n3\n-1\n0", 0},
		{"PASS", 0},
	} {
		passes := 0
		for _, c := range compareSearch([]byte(tt.output)) {
			if c.Passed {
				passes++
			}
		}
		if passes != tt.passes {
			t.Errorf("%q: got %d passes, want %d", tt.output, passes, tt.passes)
		}
	}
}
