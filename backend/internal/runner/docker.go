// Package runner contains the restricted, server-side sandbox adapter.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const Image = "python@sha256:2dafa4c95926379dcc636436837cce19e084c7c42cf65f141e011529febca06e"

var idPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var ErrUnsafe = errors.New("required sandbox security controls are unavailable")
var ErrFenced = errors.New("sandbox generation is fenced")

type Docker struct {
	socket           string
	home             string
	fenceDir         string
	healthDir        string
	run              func(context.Context, ...string) ([]byte, error)
	termMu           sync.Mutex
	workspaceMu      sync.Mutex
	terminals        map[string]*Terminal
	terminalFailures map[string]bool
}

func New(socket, home string) (*Docker, error) {
	if runtime.GOOS != "linux" || os.Geteuid() == 0 || home == "" {
		return nil, ErrUnsafe
	}
	account, err := user.LookupId(strconv.Itoa(os.Geteuid()))
	if err != nil || filepath.Clean(home) != filepath.Clean(account.HomeDir) {
		return nil, ErrUnsafe
	}
	expected := fmt.Sprintf("/run/user/%d/docker.sock", os.Geteuid())
	if socket != expected {
		return nil, ErrUnsafe
	}
	runtimeDir, err := os.Lstat(fmt.Sprintf("/run/user/%d", os.Geteuid()))
	if err != nil || !runtimeDir.IsDir() || runtimeDir.Mode().Perm()&0077 != 0 {
		return nil, ErrUnsafe
	}
	dirStat, ok := runtimeDir.Sys().(*syscall.Stat_t)
	if !ok || int(dirStat.Uid) != os.Geteuid() {
		return nil, ErrUnsafe
	}
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return nil, ErrUnsafe
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() {
		return nil, ErrUnsafe
	}
	if syscall.Access("/var/run/docker.sock", 2) == nil {
		return nil, ErrUnsafe
	}
	legacy, err := filepath.Glob(fmt.Sprintf("/run/user/%d/bodha-*.stopped", os.Geteuid()))
	if err != nil || len(legacy) != 0 {
		return nil, errors.New("legacy runtime fences require offline migration")
	}
	fenceDir, err := stateDir(home)
	if err != nil {
		return nil, ErrUnsafe
	}
	r := &Docker{socket: socket, home: home, fenceDir: fenceDir, healthDir: fmt.Sprintf("/run/user/%d", os.Geteuid())}
	r.run = func(ctx context.Context, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "/usr/bin/docker", args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "XDG_RUNTIME_DIR=" + fmt.Sprintf("/run/user/%d", os.Geteuid()), "DOCKER_HOST=unix://" + socket}
		return cmd.Output()
	}
	return r, nil
}

// stateDir must be private, owned by the runner, and not reached via symlinks.
func stateDir(home string) (string, error) {
	if !filepath.IsAbs(home) {
		return "", ErrUnsafe
	}
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil || resolved != filepath.Clean(home) {
		return "", ErrUnsafe
	}
	info, err := os.Lstat(home)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return "", ErrUnsafe
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return "", ErrUnsafe
	}
	dir := filepath.Join(home, ".bodha-runner")
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err = os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return "", ErrUnsafe
	}
	st, ok = info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return "", ErrUnsafe
	}
	parent, err := os.Open(home)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	if err = parent.Sync(); err != nil {
		return "", err
	}
	return dir, nil
}
func name(id string, generation int) (string, error) {
	if !idPattern.MatchString(id) || generation < 1 || generation > 1000000 {
		return "", errors.New("invalid session identity")
	}
	return "bodha-" + id + "-" + strconv.Itoa(generation), nil
}

func (d *Docker) managedRunning(ctx context.Context, id string, generation int) (bool, error) {
	n, err := name(id, generation)
	if err != nil {
		return false, err
	}
	raw, err := d.run(ctx, "ps", "--filter", "label=bodha.managed=1", "--filter", "label=bodha.session="+id, "--filter", "label=bodha.generation="+strconv.Itoa(generation), "--format", "{{.Names}}")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == n {
			return true, nil
		}
	}
	return false, nil
}

// Running excludes fenced generations even if the engine reports them as live.
func (d *Docker) Running(ctx context.Context, id string, generation int) (bool, error) {
	n, err := name(id, generation)
	if err != nil {
		return false, err
	}
	if _, err = os.Lstat(d.fenceDir + "/" + n + ".stopped"); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return d.managedRunning(ctx, id, generation)
}
func sandboxArgs() []string {
	return []string{"--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=64", "--cpus=0.5", "--memory=384m", "--memory-swap=384m", "--user=10002:10002", "--tmpfs=/tmp:rw,nosuid,nodev,noexec,size=32m", "--tmpfs=/workspace:rw,nosuid,nodev,noexec,size=128m,uid=10002,gid=10002,mode=0755", "--workdir=/workspace", "--pull=never"}
}

const probe = `import errno,glob,os,socket
s=open('/proc/self/status').read()
assert os.getuid()!=0 and 'NoNewPrivs:\t1' in s and 'Seccomp:\t2' in s and 'CapEff:\t0000000000000000' in s
assert not os.path.exists('/var/run/docker.sock') and not glob.glob('/run/user/*/docker.sock')
assert os.statvfs('/').f_flag & os.ST_RDONLY
assert open('/sys/fs/cgroup/memory.max').read().strip()=='402653184'
assert open('/sys/fs/cgroup/pids.max').read().strip()=='64'
assert open('/sys/fs/cgroup/cpu.max').read().strip()=='50000 100000'
sock=socket.socket();sock.settimeout(1)
try:
 sock.connect(('1.1.1.1',443));raise AssertionError('network available')
except OSError: pass
finally: sock.close()
f=os.open('/workspace/quota-test',os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
try:
 try:
  for i in range(140): os.write(f,bytes(1048576))
  raise AssertionError('quota missing')
 except OSError as e: assert e.errno==errno.ENOSPC
finally: os.close(f);os.unlink('/workspace/quota-test')`

// Check runs an actual constrained canary and refuses unsupported configurations.
func (d *Docker) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	raw, err := d.run(ctx, "info", "--format", "{{json .}}")
	if err != nil {
		return ErrUnsafe
	}
	var info struct {
		SecurityOptions []string
		CgroupVersion   string
		CgroupDriver    string
	}
	if json.Unmarshal(raw, &info) != nil || info.CgroupVersion != "2" || info.CgroupDriver != "systemd" {
		return ErrUnsafe
	}
	rootless, seccomp := false, false
	for _, option := range info.SecurityOptions {
		rootless = rootless || option == "name=rootless"
		seccomp = seccomp || strings.HasPrefix(option, "name=seccomp")
	}
	if !rootless || !seccomp {
		return ErrUnsafe
	}
	args := append([]string{"run", "--rm"}, sandboxArgs()...)
	args = append(args, Image, "python", "-c", probe)
	if _, err = d.run(ctx, args...); err != nil {
		return ErrUnsafe
	}
	return nil
}

const starter = `import os,time
from pathlib import Path
Path('/workspace/solution.py').write_text('def binary_search(values, target):\n    # Return the index of target, or -1 if it is absent.\n    pass\n')
time.sleep(max(0, min(1800, int(os.environ['BODHA_DEADLINE'])-time.time())))`

// Provision uses the authoritative session deadline, never a fresh runtime TTL.
func (d *Docker) Provision(ctx context.Context, id string, generation int, expiresAt time.Time) error {
	n, err := name(id, generation)
	if err != nil {
		return err
	}
	now := time.Now()
	if expiresAt.Unix() <= now.Unix() || expiresAt.After(now.Add(30*time.Minute)) {
		return errors.New("invalid sandbox deadline")
	}
	if err = d.WatchdogHealthy(time.Now()); err != nil {
		return err
	}
	if err = d.Check(ctx); err != nil {
		return err
	}
	unlock, err := lockRuntime(ctx, d.fenceDir, "bodha-lifecycle.lock")
	if err != nil {
		return err
	}
	defer unlock()
	if err = d.WatchdogHealthy(time.Now()); err != nil {
		return err
	}
	if _, err = os.Lstat(d.fenceDir + "/" + n + ".stopped"); err == nil {
		return ErrFenced
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if expiresAt.Unix() <= time.Now().Unix() {
		return errors.New("sandbox deadline elapsed")
	}
	expires := strconv.FormatInt(expiresAt.Unix(), 10)
	args := append([]string{"run", "-d", "--name", n, "--label", "bodha.managed=1", "--label", "bodha.session=" + id, "--label", "bodha.generation=" + strconv.Itoa(generation), "--label", "bodha.expires=" + expires, "--env", "BODHA_DEADLINE=" + expires}, sandboxArgs()...)
	args = append(args, Image, "python", "-c", starter)
	if _, err = d.run(ctx, args...); err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return errors.Join(err, d.destroyLocked(cleanup, id, generation, n))
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		if _, err = d.run(ctx, "exec", n, "python", "-I", "-S", "-c", "from pathlib import Path; assert Path('/workspace/solution.py').is_file()"); err == nil {
			if expiresAt.Unix() > time.Now().Unix() {
				return nil
			}
			err = errors.New("sandbox deadline elapsed")
			cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			return errors.Join(err, d.destroyLocked(cleanup, id, generation, n))
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-deadline.C:
			err = errors.New("sandbox workspace did not become ready")
		case <-time.After(100 * time.Millisecond):
			continue
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return errors.Join(err, d.destroyLocked(cleanup, id, generation, n))
	}
}

// ReapExpired removes only correctly labelled resources after their hard deadline.
func (d *Docker) ReapExpired(ctx context.Context, now time.Time) error {
	return d.reapExpired(ctx, now, "", 0)
}

// ReapExpiredSession scopes an operator test to one session only.
func (d *Docker) ReapExpiredSession(ctx context.Context, id string, generation int, now time.Time) error {
	if _, err := name(id, generation); err != nil {
		return err
	}
	return d.reapExpired(ctx, now, id, generation)
}

// FenceAll removes only managed, identity-validated sandboxes when the
// independent watchdog has been unavailable beyond the monitor grace period.
func (d *Docker) FenceAll(ctx context.Context) error {
	raw, err := d.run(ctx, "ps", "-a", "--filter", "label=bodha.managed=1", "--format", `{{.Names}} {{.Label "bodha.session"}} {{.Label "bodha.generation"}}`)
	if err != nil {
		return err
	}
	var failures error
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			failures = errors.Join(failures, errors.New("invalid managed resource labels"))
			continue
		}
		generation, parseErr := strconv.Atoi(fields[2])
		want, identityErr := name(fields[1], generation)
		if parseErr != nil || identityErr != nil || want != fields[0] {
			failures = errors.Join(failures, errors.New("invalid managed resource identity"))
			continue
		}
		if err := d.Destroy(ctx, fields[1], generation); err != nil {
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

func (d *Docker) reapExpired(ctx context.Context, now time.Time, sessionID string, sessionGeneration int) error {
	args := []string{"ps", "-a", "--filter", "label=bodha.managed=1"}
	if sessionID != "" {
		args = append(args, "--filter", "label=bodha.session="+sessionID, "--filter", "label=bodha.generation="+strconv.Itoa(sessionGeneration))
	}
	args = append(args, "--format", `{{.Names}} {{.Label "bodha.session"}} {{.Label "bodha.generation"}} {{.Label "bodha.expires"}}`)
	raw, err := d.run(ctx, args...)
	if err != nil {
		return err
	}
	var failures error
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 4 {
			failures = errors.Join(failures, errors.New("invalid managed resource labels"))
			continue
		}
		generation, err := strconv.Atoi(fields[2])
		if err != nil {
			failures = errors.Join(failures, errors.New("invalid managed resource generation"))
			continue
		}
		if sessionID != "" && (fields[1] != sessionID || generation != sessionGeneration) {
			failures = errors.Join(failures, errors.New("unexpected managed resource"))
			continue
		}
		expires, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil || expires <= 0 {
			failures = errors.Join(failures, errors.New("invalid managed resource expiry"))
			continue
		}
		want, err := name(fields[1], generation)
		if err != nil || fields[0] != want {
			failures = errors.Join(failures, errors.New("invalid managed resource identity"))
			continue
		}
		_, fenceErr := os.Lstat(d.fenceDir + "/" + want + ".stopped")
		if fenceErr != nil && !errors.Is(fenceErr, os.ErrNotExist) {
			failures = errors.Join(failures, fenceErr)
			continue
		}
		if now.Unix() >= expires || fenceErr == nil {
			if err = d.Destroy(ctx, fields[1], generation); err != nil {
				failures = errors.Join(failures, err)
			}
		}
	}
	return failures
}

// Destroy removes only the exact managed resource for this session generation.
func (d *Docker) Destroy(ctx context.Context, id string, generation int) error {
	n, err := name(id, generation)
	if err != nil {
		return err
	}
	unlock, err := lockRuntime(ctx, d.fenceDir, "bodha-lifecycle.lock")
	if err != nil {
		return err
	}
	defer unlock()
	return d.destroyLocked(ctx, id, generation, n)
}

func (d *Docker) destroyLocked(ctx context.Context, id string, generation int, n string) error {
	marker := d.fenceDir + "/" + n + ".stopped"
	file, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err == nil {
		err = errors.Join(file.Sync(), file.Close())
	} else if errors.Is(err, os.ErrExist) {
		info, statErr := os.Lstat(marker)
		if statErr != nil || !info.Mode().IsRegular() {
			return errors.New("invalid sandbox fence")
		}
		err = nil
	}
	if err != nil {
		return err
	}
	dir, err := os.Open(d.fenceDir)
	if err != nil {
		return err
	}
	err = errors.Join(dir.Sync(), dir.Close())
	if err != nil {
		return err
	}
	d.termMu.Lock()
	if terminal := d.terminals[n]; terminal != nil {
		_ = terminal.Close()
		delete(d.terminals, n)
	}
	d.termMu.Unlock()
	raw, err := d.run(ctx, "ps", "-a", "--filter", "label=bodha.managed=1", "--filter", "label=bodha.session="+id, "--filter", "label=bodha.generation="+strconv.Itoa(generation), "--format", "{{.Names}}")
	if err != nil {
		return err
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == n {
			found = true
		}
	}
	if !found {
		d.clearTerminalFailure(n)
		return nil
	}
	_, err = d.run(ctx, "rm", "-f", n)
	if err == nil {
		d.clearTerminalFailure(n)
	}
	return err
}

func (d *Docker) clearTerminalFailure(name string) {
	d.termMu.Lock()
	delete(d.terminalFailures, name)
	d.termMu.Unlock()
}
