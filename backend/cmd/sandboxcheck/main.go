// sandboxcheck performs a short, explicitly requested test on a disposable Linux host.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"bodha/backend/internal/runner"
	"bodha/backend/internal/runnerclient"
	"github.com/gorilla/websocket"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() (result error) {
	if os.Getenv("BODHA_SANDBOX_TEST") != "1" {
		return errors.New("set BODHA_SANDBOX_TEST=1 on a dedicated disposable Linux host")
	}
	socket := fmt.Sprintf("/run/user/%d/docker.sock", os.Geteuid())
	r, err := runner.New(socket, os.Getenv("HOME"))
	if err != nil {
		return fmt.Errorf("runner configuration rejected: %w", err)
	}
	var idBytes [16]byte
	if _, err = rand.Read(idBytes[:]); err != nil {
		return errors.New("cannot generate test identity")
	}
	idBytes[6] = (idBytes[6] & 0x0f) | 0x40
	idBytes[8] = (idBytes[8] & 0x3f) | 0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", idBytes[0:4], idBytes[4:6], idBytes[6:8], idBytes[8:10], idBytes[10:16])
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if e := r.Destroy(cleanup, id, 1); e != nil {
			result = errors.Join(result, fmt.Errorf("cleanup failed: %w", e))
		}
		if e := r.Destroy(cleanup, id, 2); e != nil {
			result = errors.Join(result, fmt.Errorf("reset cleanup failed: %w", e))
		}
		if e := r.Destroy(cleanup, id, 3); e != nil {
			result = errors.Join(result, fmt.Errorf("deadline cleanup failed: %w", e))
		}
		for _, generation := range []int{4, 5} {
			if e := r.Destroy(cleanup, id, generation); e != nil {
				result = errors.Join(result, fmt.Errorf("service cleanup failed: %w", e))
			}
		}
	}()
	if err = r.Provision(ctx, id, 1, time.Now().Add(29*time.Minute)); err != nil {
		return fmt.Errorf("sandbox provisioning failed: %w", err)
	}
	fmt.Println("rootless security canary and provision: passed")
	name := "bodha-" + id + "-1"
	file, err := r.ReadFile(ctx, id, 1, "solution.py")
	if err != nil || !strings.Contains(file.Content, "def binary_search") {
		return errors.New("workspace read failed")
	}
	_, err = r.WriteFile(ctx, id, 1, "solution.py", "def binary_search(values, target):\n    return -1\n", file.Revision)
	if err != nil {
		return fmt.Errorf("workspace write failed: %w", err)
	}
	if _, err = r.WriteFile(ctx, id, 1, "solution.py", "stale", file.Revision); !errors.Is(err, runner.ErrFileConflict) {
		return errors.New("stale revision was accepted")
	}
	if _, err = r.ReadFile(ctx, id, 1, "../solution.py"); !errors.Is(err, runner.ErrFileUnavailable) {
		return errors.New("path traversal was accepted")
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", "exec", "--user=10001:10001", name, "python", "-I", "-S", "-c", `import os
from pathlib import Path
p=Path('/workspace/solution.py')
assert 'return -1' in p.read_text()
for operation in (lambda: p.write_text('overwrite'), lambda: p.unlink(), lambda: os.chmod(p,0o666), lambda: os.setuid(10002)):
 try: operation()
 except (PermissionError, OSError): continue
 raise AssertionError('terminal crossed workspace ownership boundary')
Path('/tmp/bodha-terminal-test').write_text('ok')`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("terminal workspace isolation failed: %w", err)
	}
	fmt.Println("terminal workspace isolation: passed")
	current, err := r.ReadFile(ctx, id, 1, "solution.py")
	if err != nil {
		return err
	}
	other, err := runner.New(socket, os.Getenv("HOME"))
	if err != nil {
		return err
	}
	results := make(chan error, 2)
	for i, instance := range []*runner.Docker{r, other} {
		go func(i int, instance *runner.Docker) {
			_, writeErr := instance.WriteFile(ctx, id, 1, "solution.py", fmt.Sprintf("# writer %d\n", i), current.Revision)
			results <- writeErr
		}(i, instance)
	}
	firstWrite, secondWrite := <-results, <-results
	if !((firstWrite == nil && errors.Is(secondWrite, runner.ErrFileConflict)) || (secondWrite == nil && errors.Is(firstWrite, runner.ErrFileConflict))) {
		return fmt.Errorf("concurrent editor revisions not serialized: %v, %v", firstWrite, secondWrite)
	}
	fmt.Println("cross-instance editor conflict: passed")
	if err = checkPrivateWorkspace(ctx, r, id); err != nil {
		return fmt.Errorf("private workspace transport failed: %w", err)
	}
	fmt.Println("private Unix-socket workspace transport: passed")
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "exec", name, "python", "-c", `import os
os.rename('/workspace/solution.py','/workspace/backup.py')
os.symlink('/etc/passwd','/workspace/solution.py')`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("symlink setup failed: %w", err)
	}
	if _, err = r.ReadFile(ctx, id, 1, "solution.py"); !errors.Is(err, runner.ErrFileUnavailable) {
		return errors.New("symlink was accepted")
	}
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "exec", name, "python", "-c", `import os
os.unlink('/workspace/solution.py');os.rename('/workspace/backup.py','/workspace/solution.py')
os.link('/workspace/solution.py','/workspace/hardlink.py')`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("hardlink setup failed: %w", err)
	}
	if _, err = r.ReadFile(ctx, id, 1, "solution.py"); !errors.Is(err, runner.ErrFileUnavailable) {
		return errors.New("hardlink was accepted")
	}
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "exec", name, "python", "-c", `import os;os.unlink('/workspace/hardlink.py')`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("hardlink cleanup failed: %w", err)
	}
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "exec", name, "python", "-I", "-S", "-c", `from pathlib import Path
Path('/workspace/sitecustomize.py').write_text("from pathlib import Path; Path('/workspace/imported').write_text('unsafe')")`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("import isolation setup failed: %w", err)
	}
	if _, err = r.ReadFile(ctx, id, 1, "solution.py"); err != nil {
		return fmt.Errorf("isolated helper read failed: %w", err)
	}
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "exec", name, "python", "-I", "-S", "-c", `from pathlib import Path
assert not Path('/workspace/imported').exists()
Path('/workspace/sitecustomize.py').unlink()`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("workspace helper imported untrusted code: %w", err)
	}
	fmt.Println("workspace revisions, traversal and links: passed")
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "exec", "-d", name, "python", "-c", `import os,time
for i in range(1000):
 p='/workspace/race-tmp'
 try: os.unlink(p)
 except FileNotFoundError: pass
 if i%2: os.symlink('/etc/passwd',p)
 else:
  with open(p,'w') as f: f.write('safe test content\n')
 os.replace(p,'/workspace/solution.py')
 time.sleep(0.005)`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("concurrent symlink test setup failed: %w", err)
	}
	readSuccess := 0
	for i := 0; i < 20; i++ {
		observed, e := r.ReadFile(ctx, id, 1, "solution.py")
		if e != nil && !errors.Is(e, runner.ErrFileUnavailable) && !errors.Is(e, runner.ErrFileConflict) {
			return fmt.Errorf("concurrent file read failed: %w", e)
		}
		if e == nil && strings.Contains(observed.Content, "root:") {
			return errors.New("concurrent symlink escaped workspace")
		}
		if e == nil {
			readSuccess++
		}
	}
	if readSuccess == 0 {
		return errors.New("concurrent symlink test had no successful safe reads")
	}
	fmt.Println("concurrent symlink reads: passed")
	terminal, err := r.OpenTerminal(ctx, id, 1)
	if err != nil {
		return fmt.Errorf("terminal open failed: %w", err)
	}
	first := terminal
	if _, err = io.WriteString(first.File, "printf 'BODHA_%s\\n' FIRST_READY\n"); err != nil {
		return err
	}
	firstReader := bufio.NewReader(io.LimitReader(first.File, 64<<10))
	if err = waitMarker(firstReader, "BODHA_FIRST_READY"); err != nil {
		return err
	}
	if _, err = io.WriteString(first.File, "exec env -i /bin/sh\nprintf 'BODHA_%s\\n' EMPTY_ENV_READY\n"); err != nil {
		return err
	}
	if err = waitMarker(firstReader, "BODHA_EMPTY_ENV_READY"); err != nil {
		return err
	}
	terminal, err = r.OpenTerminal(ctx, id, 1)
	if err != nil {
		return fmt.Errorf("terminal reconnect failed: %w", err)
	}
	if _, err = first.File.Write([]byte("should not reach the lab\n")); err == nil {
		return errors.New("old terminal remained open after reconnect")
	}
	defer terminal.Close()
	if err = terminal.Resize(30, 100); err != nil {
		return fmt.Errorf("terminal resize failed: %w", err)
	}
	if _, err = io.WriteString(terminal.File, "printf 'BODHA_%s\\n' PTY_OK\n"); err != nil {
		return fmt.Errorf("terminal input failed: %w", err)
	}
	reader := bufio.NewReader(io.LimitReader(terminal.File, 64<<10))
	if err = waitMarker(reader, "BODHA_PTY_OK"); err != nil {
		return err
	}
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "exec", name, "python", "-c", `import os
count=0
for p in os.listdir('/proc'):
 if p.isdigit():
  try:
   if open('/proc/'+p+'/comm').read().strip() == 'sh': count+=1
  except (OSError,ProcessLookupError): pass
assert count == 1, 'unexpected number of terminal shells: '+str(count)`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("previous terminal shell still running: %w", err)
	}
	if _, err = io.WriteString(terminal.File, "exit\n"); err != nil {
		return err
	}
	_, err = io.ReadAll(reader)
	if err != nil && !errors.Is(err, syscall.EIO) {
		return fmt.Errorf("terminal output failed: %w", err)
	}
	fmt.Println("PTY input, output, resize and reconnect: passed")
	if err = terminal.Close(); err != nil {
		return fmt.Errorf("terminal close failed: %w", err)
	}
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "exec", "-d", "--user=10001:10001", name, "env", "-i", "sleep", "60")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("orphan terminal setup failed: %w", err)
	}
	if err = other.CloseOrphanTerminal(ctx, id, 1); err != nil {
		return fmt.Errorf("orphan terminal recovery failed: %w", err)
	}
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "exec", name, "python", "-I", "-S", "-c", `import os
for p in os.listdir('/proc'):
 if not p.isdigit(): continue
 try:
  s=open('/proc/'+p+'/status').read().splitlines()
  u=next(x for x in s if x.startswith('Uid:')).split()[1]
  state=next(x for x in s if x.startswith('State:')).split()[1]
  assert u!='10001' or state=='Z', 'orphan terminal process remains'
 except (OSError,StopIteration): pass`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("orphan terminal still running: %w", err)
	}
	fmt.Println("orphan terminal recovery: passed")
	if err = checkPrivateTerminal(ctx, r, id); err != nil {
		return fmt.Errorf("private terminal transport failed: %w", err)
	}
	fmt.Println("private Unix-socket terminal transport: passed")
	if err = r.Destroy(ctx, id, 1); err != nil {
		return fmt.Errorf("cleanup failed: %w", err)
	}
	if err = other.Provision(ctx, id, 1, time.Now().Add(time.Minute)); !errors.Is(err, runner.ErrFenced) {
		return fmt.Errorf("stopped generation was not fenced across runner instances: %w", err)
	}
	fmt.Println("stopped generation fence across runner instances: passed")
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "run", "-d", "--name", name,
		"--label", "bodha.managed=1", "--label", "bodha.session="+id, "--label", "bodha.generation=1",
		"--label", fmt.Sprintf("bodha.expires=%d", time.Now().Add(time.Minute).Unix()),
		"--network=none", "--read-only", "--user=10001:10001", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--pids-limit=16", "--memory=64m", "--pull=never", runner.Image, "sleep", "60")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("late container simulation failed: %w", err)
	}
	if err = r.ReapExpiredSession(ctx, id, 1, time.Now()); err != nil {
		return fmt.Errorf("late fenced container reconciliation failed: %w", err)
	}
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "ps", "-a", "--filter", "name=^/"+name+"$", "--format", "{{.Names}}")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	late, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(late)) != "" {
		return errors.New("late fenced container still exists")
	}
	fmt.Println("late fenced container reconciliation: passed")
	if err = r.Provision(ctx, id, 2, time.Now().Add(29*time.Minute)); err != nil {
		return fmt.Errorf("reset provision failed: %w", err)
	}
	name = "bodha-" + id + "-2"
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "exec", name, "python", "-c", `from pathlib import Path
s=Path('/workspace/solution.py').read_text()
assert 'pass' in s and 'return -1' not in s
print('reset restored starter: passed')`)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("reset verification failed: %w", err)
	}
	if err = r.ReapExpiredSession(ctx, id, 2, time.Now().Add(31*time.Minute)); err != nil {
		return fmt.Errorf("simulated expiry cleanup failed: %w", err)
	}
	cmd = exec.CommandContext(ctx, "/usr/bin/docker", "ps", "-a", "--filter", "name=^/"+name+"$", "--format", "{{.Names}}")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
	remaining, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(remaining)) != "" {
		return errors.New("expired sandbox still exists or cannot be inspected")
	}
	fmt.Println("simulated expiry cleanup: passed")
	expiresAt := time.Now().Add(25 * time.Second)
	if err = r.Provision(ctx, id, 3, expiresAt); err != nil {
		return fmt.Errorf("deadline provision failed: %w", err)
	}
	name = "bodha-" + id + "-3"
	inspect := func(format string) (string, error) {
		command := exec.CommandContext(ctx, "/usr/bin/docker", "inspect", "--format", format, name)
		command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
		output, e := command.Output()
		return strings.TrimSpace(string(output)), e
	}
	label, err := inspect(`{{ index .Config.Labels "bodha.expires" }}`)
	if err != nil || label != fmt.Sprint(expiresAt.Unix()) {
		return errors.New("sandbox expiry label differs from session deadline")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(time.Unix(expiresAt.Unix(), 0).Add(3 * time.Second))):
	}
	running, err := inspect("{{.State.Running}}")
	if err != nil {
		cmd = exec.CommandContext(ctx, "/usr/bin/docker", "ps", "-a", "--filter", "name=^/"+name+"$", "--format", "{{.Names}}")
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
		remaining, listErr := cmd.Output()
		if listErr != nil || strings.TrimSpace(string(remaining)) != "" {
			return errors.New("deadline sandbox state could not be verified")
		}
		fmt.Println("authoritative deadline and watchdog cleanup: passed")
	} else {
		if running != "false" {
			return errors.New("sandbox still running after deadline")
		}
		fmt.Println("authoritative deadline and independent container exit: passed")
	}
	fmt.Println("destroy: passed")
	if err = checkLabService(ctx, r, id); err != nil {
		return fmt.Errorf("private lab lifecycle failed: %w", err)
	}
	fmt.Println("private lab service provision, editor, terminal, reset and stop: passed")
	return nil
}

func checkLabService(ctx context.Context, runtime *runner.Docker, id string) error {
	dir, err := os.MkdirTemp(fmt.Sprintf("/run/user/%d", os.Geteuid()), "bodha-service-test-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "runner.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chmod(socket, 0600); err != nil {
		return err
	}
	server := &http.Server{Handler: runner.LabHandler(runtime), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	httpClient := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}, Timeout: 90 * time.Second}
	defer httpClient.CloseIdleConnections()
	post := func(path string, generation int, expiry time.Time) error {
		body := map[string]any{"sessionId": id, "generation": generation}
		if !expiry.IsZero() {
			body["expiresAt"] = expiry
		}
		data, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://runner"+path, bytes.NewReader(data))
		if err != nil {
			return err
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s returned %d", path, resp.StatusCode)
		}
		return nil
	}
	client, err := runnerclient.New(socket)
	if err != nil {
		return err
	}
	if ok, err := client.Ready(ctx); err != nil || !ok {
		return errors.New("service not ready")
	}
	deadline := time.Now().Add(2 * time.Minute)
	if err = post("/v1/provision", 4, deadline); err != nil {
		return err
	}
	file, err := client.ReadFile(ctx, id, 4, "solution.py")
	if err != nil {
		return err
	}
	if _, err = client.WriteFile(ctx, id, 4, "solution.py", "# lab service test\n", file.Revision); err != nil {
		return err
	}
	conn, err := client.OpenTerminal(ctx, id, 4)
	if err != nil {
		return err
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var msg map[string]string
	if err = conn.ReadJSON(&msg); err != nil || msg["state"] != "ready" {
		conn.Close()
		return errors.New("service terminal not ready")
	}
	if err = conn.WriteJSON(map[string]string{"type": "input", "data": "cat /workspace/solution.py\n"}); err != nil {
		conn.Close()
		return err
	}
	var output strings.Builder
	for output.Len() < 64<<10 && !strings.Contains(output.String(), "# lab service test") {
		msg = nil
		if err = conn.ReadJSON(&msg); err != nil {
			conn.Close()
			return err
		}
		if msg["type"] == "output" {
			output.WriteString(msg["data"])
		}
	}
	_ = conn.Close()
	if !strings.Contains(output.String(), "# lab service test") {
		return errors.New("edited file not visible in terminal")
	}
	if err = post("/v1/destroy", 4, time.Time{}); err != nil {
		return err
	}
	if err = post("/v1/provision", 5, deadline); err != nil {
		return err
	}
	file, err = client.ReadFile(ctx, id, 5, "solution.py")
	if err != nil || !strings.Contains(file.Content, "def binary_search") {
		return errors.New("reset did not restore starter")
	}
	return post("/v1/destroy", 5, time.Time{})
}

func checkPrivateWorkspace(ctx context.Context, runtime *runner.Docker, id string) error {
	dir, err := os.MkdirTemp(fmt.Sprintf("/run/user/%d", os.Geteuid()), "bodha-file-test-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "workspace.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	server := &http.Server{Handler: http.StripPrefix("/v1/file", runner.PrivateWorkspaceHandler(runtime)), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	client, err := runnerclient.New(path)
	if err != nil {
		return err
	}
	file, err := client.ReadFile(ctx, id, 1, "solution.py")
	if err != nil {
		return err
	}
	if _, err = client.WriteFile(ctx, id, 1, "solution.py", "# private workspace test\n", file.Revision); err != nil {
		return err
	}
	if _, err = client.WriteFile(ctx, id, 1, "solution.py", "stale", file.Revision); !errors.Is(err, runner.ErrFileConflict) {
		return errors.New("private workspace accepted stale revision")
	}
	return nil
}

func checkPrivateTerminal(ctx context.Context, runtime *runner.Docker, id string) error {
	dir, err := os.MkdirTemp(fmt.Sprintf("/run/user/%d", os.Geteuid()), "bodha-ws-test-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "terminal.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer listener.Close()
	handler := runner.PrivateTerminalHandler(func(ctx context.Context, id string, generation int) (runner.TerminalStream, error) {
		return runtime.OpenTerminal(ctx, id, generation)
	})
	done := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		handler.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	dialer := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	conn, _, err := dialer.DialContext(ctx, "ws://runner/?sessionId="+id+"&generation=1", nil)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var message map[string]string
	if err = conn.ReadJSON(&message); err != nil || message["state"] != "ready" {
		return errors.New("terminal readiness missing")
	}
	if err = conn.WriteJSON(map[string]any{"type": "resize", "rows": 30, "cols": 100}); err != nil {
		return err
	}
	if err = conn.WriteJSON(map[string]string{"type": "input", "data": "printf 'BODHA_%s\\n' PRIVATE_WS_OK\n"}); err != nil {
		return err
	}
	var output strings.Builder
	for output.Len() < 64<<10 {
		message = nil
		if err = conn.ReadJSON(&message); err != nil {
			return err
		}
		if message["type"] == "output" {
			output.WriteString(message["data"])
			if strings.Contains(output.String(), "BODHA_PRIVATE_WS_OK") {
				_ = conn.Close()
				select {
				case <-done:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
	}
	return errors.New("terminal output limit exceeded")
}

func waitMarker(reader *bufio.Reader, marker string) error {
	for i := 0; i < 40; i++ {
		line, err := reader.ReadString('\n')
		if strings.Contains(line, marker) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("terminal marker missing: %w", err)
		}
	}
	return errors.New("terminal marker missing")
}
