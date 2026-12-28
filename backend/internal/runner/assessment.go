package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"time"
)

type Check struct {
	ID     string `json:"id"`
	Passed bool   `json:"passed"`
}

var ErrAssessment = errors.New("assessment runtime unavailable")

// The sandbox returns candidate values. The runner owns all comparisons.
var searchCases = []struct {
	ID     string
	Values []int
	Target int
	Want   int
}{
	{"middle", []int{-7, -2, 3, 14, 29}, 3, 2},
	{"empty", []int{}, 8, -1},
	{"single", []int{11}, 11, 0},
	{"first", []int{-9, 2, 44, 53}, -9, 0},
	{"last", []int{-12, 8, 17, 41}, 41, 3},
	{"absent", []int{-12, 8, 17, 41}, 14, -1},
}

const searchDriver = `import contextlib,json,sys
request=json.load(sys.stdin)
scope={}
try:
    with contextlib.redirect_stdout(sys.stderr):
        exec(compile(request["source"],"solution.py","exec"),scope)
except Exception:
    scope={}
for values,target in request["cases"]:
    answer=None
    try:
        with contextlib.redirect_stdout(sys.stderr):
            candidate=scope["binary_search"](values,target)
        if type(candidate) is int and -1 <= candidate < len(values):
            answer=candidate
    except Exception:
        pass
    print(json.dumps(answer),flush=True)
`

func (d *Docker) ValidateSearch(ctx context.Context, id string, generation int, revision string) ([]Check, error) {
	name, err := name(id, generation)
	if err != nil || !revisionPattern.MatchString(revision) {
		return nil, ErrAssessment
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	file, err := d.ReadFile(ctx, id, generation, "solution.py")
	if err != nil {
		return nil, ErrAssessment
	}
	hash := sha256.Sum256([]byte(file.Content))
	if file.Revision != revision || hex.EncodeToString(hash[:]) != revision {
		return nil, ErrFileConflict
	}
	cases := make([][2]any, 0, len(searchCases))
	for _, c := range searchCases {
		cases = append(cases, [2]any{c.Values, c.Target})
	}
	input, err := json.Marshal(struct {
		Source string   `json:"source"`
		Cases  [][2]any `json:"cases"`
	}{file.Content, cases})
	if err != nil {
		return nil, ErrAssessment
	}
	// Use the already limited lab sandbox and a separate unprivileged UID.
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", "exec", "-i", "--user", "10003:10003",
		name, "/usr/bin/timeout", "-k", "1s", "3s", "python", "-I", "-S", "-c", searchDriver)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + d.home, "XDG_RUNTIME_DIR=" + runtimeDir(), "DOCKER_HOST=unix://" + d.socket}
	cmd.Stdin = bytes.NewReader(input)
	output := limitedBuffer{limit: 1024}
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 124 {
		return compareSearch(nil), nil
	}
	if err != nil {
		return nil, ErrAssessment
	}
	return compareSearch(output.Bytes()), nil
}

func compareSearch(output []byte) []Check {
	decoder := json.NewDecoder(bytes.NewReader(output))
	checks := make([]Check, len(searchCases))
	valid := true
	for i, c := range searchCases {
		var answer *int
		if valid && decoder.Decode(&answer) != nil {
			valid = false
		}
		checks[i] = Check{ID: c.ID, Passed: valid && answer != nil && *answer == c.Want}
	}
	var extra any
	if !valid || decoder.Decode(&extra) != io.EOF {
		for i := range checks {
			checks[i].Passed = false
		}
	}
	return checks
}
