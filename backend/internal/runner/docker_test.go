package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func setHealthyWatchdog(t *testing.T, d *Docker) {
	t.Helper()
	d.healthDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(d.healthDir, watchdogFile), []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestFixedSandboxAndManagedCleanup(t *testing.T) {
	var calls [][]string
	d := &Docker{fenceDir: t.TempDir(), run: func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		if args[0] == "info" {
			return []byte(`{"SecurityOptions":["name=seccomp","name=rootless"],"CgroupVersion":"2","CgroupDriver":"systemd"}`), nil
		}
		if args[0] == "ps" {
			return []byte("bodha-123e4567-e89b-12d3-a456-426614174000-1\n"), nil
		}
		return []byte("ok"), nil
	}}
	setHealthyWatchdog(t, d)
	id := "123e4567-e89b-12d3-a456-426614174000"
	expiresAt := time.Now().Add(29 * time.Minute)
	if err := d.Provision(context.Background(), id, 1, expiresAt); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(calls[2], " ")
	for _, required := range []string{"--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=64", "--memory=384m", "--pull=never", Image} {
		if !strings.Contains(joined, required) {
			t.Fatalf("missing %s", required)
		}
	}
	deadline := strconv.FormatInt(expiresAt.Unix(), 10)
	if !strings.Contains(joined, "bodha.expires="+deadline) || !strings.Contains(joined, "BODHA_DEADLINE="+deadline) {
		t.Fatal("sandbox did not receive the authoritative deadline")
	}
	if err := d.Destroy(context.Background(), id, 1); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 6 || calls[5][0] != "rm" {
		t.Fatal("managed container was not removed")
	}
	if err := d.Provision(context.Background(), "../../escape", 1, time.Now().Add(time.Minute)); err == nil {
		t.Fatal("invalid id accepted")
	}
	for _, deadline := range []time.Time{time.Now().Add(-time.Minute), time.Now().Add(31 * time.Minute)} {
		if err := d.Provision(context.Background(), id, 1, deadline); err == nil {
			t.Fatal("invalid deadline accepted")
		}
	}
}

func TestStateDirRejectsSymlink(t *testing.T) {
	home, err := os.MkdirTemp("", "bodha-home-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(home, filepath.Join(home, ".bodha-runner")); err != nil {
		t.Fatal(err)
	}
	if _, err = stateDir(home); err == nil {
		t.Fatal("symlinked state directory accepted")
	}
}

func TestReaperRemovesLateFencedContainer(t *testing.T) {
	id := "123e4567-e89b-12d3-a456-426614174000"
	resource := "bodha-" + id + "-1"
	running := false
	d := &Docker{fenceDir: t.TempDir(), run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "rm" {
			running = false
			return nil, nil
		}
		if args[0] == "ps" && running {
			if strings.Contains(strings.Join(args, " "), "bodha.expires") {
				return []byte(resource + " " + id + " 1 9999999999\n"), nil
			}
			return []byte(resource + "\n"), nil
		}
		return nil, nil
	}}
	if err := d.Destroy(context.Background(), id, 1); err != nil {
		t.Fatal(err)
	}
	running = true // Simulate the engine materializing a timed-out create later.
	if err := d.ReapExpired(context.Background(), time.Now()); err != nil || running {
		t.Fatalf("late fenced container was not removed: %v", err)
	}
}

func TestDestroyFencesConcurrentProvision(t *testing.T) {
	dir := t.TempDir()
	started, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	running := false
	id := "123e4567-e89b-12d3-a456-426614174000"
	resource := "bodha-" + id + "-1"
	run := func(_ context.Context, args ...string) ([]byte, error) {
		switch {
		case args[0] == "info":
			return []byte(`{"SecurityOptions":["name=seccomp","name=rootless"],"CgroupVersion":"2","CgroupDriver":"systemd"}`), nil
		case args[0] == "run" && args[1] == "-d":
			close(started)
			<-release
			mu.Lock()
			running = true
			mu.Unlock()
		case args[0] == "ps":
			mu.Lock()
			defer mu.Unlock()
			if running {
				return []byte(resource + "\n"), nil
			}
		case args[0] == "rm":
			mu.Lock()
			running = false
			mu.Unlock()
		}
		return nil, nil
	}
	first := &Docker{fenceDir: dir, run: run}
	second := &Docker{fenceDir: dir, run: run}
	setHealthyWatchdog(t, first)
	setHealthyWatchdog(t, second)
	provisioned := make(chan error, 1)
	go func() { provisioned <- first.Provision(context.Background(), id, 1, time.Now().Add(time.Minute)) }()
	<-started
	destroyed := make(chan error, 1)
	go func() { destroyed <- second.Destroy(context.Background(), id, 1) }()
	select {
	case err := <-destroyed:
		t.Fatalf("destroy completed while provision was in flight: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-provisioned; err != nil {
		t.Fatal(err)
	}
	if err := <-destroyed; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	stillRunning := running
	mu.Unlock()
	if stillRunning {
		t.Fatal("sandbox survived destruction")
	}
	if err := first.Provision(context.Background(), id, 1, time.Now().Add(time.Minute)); err == nil {
		t.Fatal("stopped generation was provisioned again")
	}
}

func TestFailedProvisionFencesAndCleansCreatedContainer(t *testing.T) {
	id := "123e4567-e89b-12d3-a456-426614174000"
	resource := "bodha-" + id + "-1"
	running := false
	d := &Docker{fenceDir: t.TempDir(), run: func(_ context.Context, args ...string) ([]byte, error) {
		switch {
		case args[0] == "info":
			return []byte(`{"SecurityOptions":["name=seccomp","name=rootless"],"CgroupVersion":"2","CgroupDriver":"systemd"}`), nil
		case args[0] == "run" && args[1] == "-d":
			running = true
			return nil, errors.New("connection lost after creation")
		case args[0] == "ps" && running:
			return []byte(resource + "\n"), nil
		case args[0] == "rm":
			running = false
		}
		return nil, nil
	}}
	setHealthyWatchdog(t, d)
	if err := d.Provision(context.Background(), id, 1, time.Now().Add(time.Minute)); err == nil || running {
		t.Fatalf("ambiguous creation was not cleaned: %v", err)
	}
	if err := d.Provision(context.Background(), id, 1, time.Now().Add(time.Minute)); !errors.Is(err, ErrFenced) {
		t.Fatalf("failed generation was not fenced: %v", err)
	}
}

func TestRunningRejectsFencedGeneration(t *testing.T) {
	id := "123e4567-e89b-12d3-a456-426614174000"
	dir := t.TempDir()
	resource := "bodha-" + id + "-1"
	if err := os.WriteFile(filepath.Join(dir, resource+".stopped"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	d := &Docker{fenceDir: dir, run: func(context.Context, ...string) ([]byte, error) {
		t.Fatal("engine called for fenced generation")
		return nil, nil
	}}
	if running, err := d.Running(context.Background(), id, 1); err != nil || running {
		t.Fatalf("fenced generation reported running: %v %v", running, err)
	}
}
func TestCheckRejectsUnsafeEngine(t *testing.T) {
	d := &Docker{run: func(context.Context, ...string) ([]byte, error) {
		return []byte(`{"SecurityOptions":["name=seccomp"],"CgroupVersion":"2","CgroupDriver":"systemd"}`), nil
	}}
	if !errors.Is(d.Check(context.Background()), ErrUnsafe) {
		t.Fatal("rootful engine accepted")
	}
}

func TestTerminalRejectsUnmanagedSessionAndInvalidSize(t *testing.T) {
	d := &Docker{run: func(context.Context, ...string) ([]byte, error) { return nil, nil }}
	if _, err := d.OpenTerminal(context.Background(), "123e4567-e89b-12d3-a456-426614174000", 1); err == nil {
		t.Fatal("terminal opened for an unmanaged session")
	}
	if err := (&Terminal{}).Resize(0, 80); !errors.Is(err, ErrInvalidTerminalSize) {
		t.Fatalf("invalid terminal dimensions: %v", err)
	}
}

func TestRunnerSingletonLock(t *testing.T) {
	dir := t.TempDir()
	first, second := &Docker{healthDir: dir}, &Docker{healthDir: dir}
	unlock, err := first.AcquireRunnerLock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Millisecond)
	defer cancel()
	if release, err := second.AcquireRunnerLock(ctx); err == nil {
		release()
		t.Fatal("second runner acquired lock")
	}
	unlock()
	release, err := second.AcquireRunnerLock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestStartupTerminalRecoveryChecksIdentity(t *testing.T) {
	id := "123e4567-e89b-12d3-a456-426614174000"
	resource := "bodha-" + id + "-1"
	cleaned := false
	d := &Docker{run: func(_ context.Context, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case args[0] == "exec":
			cleaned = true
			return nil, nil
		case strings.Contains(joined, `{{.Label "bodha.generation"}}`):
			return []byte(resource + " " + id + " 1\n"), nil
		default:
			return []byte(resource + "\n"), nil
		}
	}}
	if err := d.CloseOrphanTerminals(context.Background()); err != nil || !cleaned {
		t.Fatalf("managed terminal not cleaned: %v", err)
	}
	cleaned = false
	d.run = func(context.Context, ...string) ([]byte, error) { return []byte("other " + id + " 1\n"), nil }
	if err := d.CloseOrphanTerminals(context.Background()); err == nil || cleaned {
		t.Fatal("invalid resource identity accepted")
	}
}

func TestReaperOnlyRemovesExpiredManagedResources(t *testing.T) {
	id := "123e4567-e89b-12d3-a456-426614174000"
	resource := "bodha-" + id + "-1"
	removed := false
	d := &Docker{fenceDir: t.TempDir(), run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "rm" {
			removed = true
			return nil, nil
		}
		if strings.Contains(strings.Join(args, " "), "bodha.expires") {
			return []byte(resource + " " + id + " 1 99\n"), nil
		}
		return []byte(resource + "\n"), nil
	}}
	if err := d.ReapExpired(context.Background(), time.Unix(98, 0)); err != nil || removed {
		t.Fatal("live resource removed", err)
	}
	if err := d.ReapExpired(context.Background(), time.Unix(99, 0)); err != nil || !removed {
		t.Fatal("expired resource not removed", err)
	}
	removed = false
	d.run = func(context.Context, ...string) ([]byte, error) { return []byte("other " + id + " 1 99\n"), nil }
	if err := d.ReapExpired(context.Background(), time.Unix(100, 0)); err == nil || removed {
		t.Fatal("invalid label accepted")
	}
}

func TestReaperContinuesPastInvalidLabels(t *testing.T) {
	id := "123e4567-e89b-12d3-a456-426614174000"
	resource := "bodha-" + id + "-1"
	removed := false
	d := &Docker{fenceDir: t.TempDir(), run: func(_ context.Context, args ...string) ([]byte, error) {
		switch {
		case args[0] == "rm":
			removed = true
			return nil, nil
		case strings.Contains(strings.Join(args, " "), "bodha.expires"):
			return []byte("bad-label\n" + resource + " " + id + " 1 99\n"), nil
		default:
			return []byte(resource + "\n"), nil
		}
	}}
	if err := d.ReapExpired(context.Background(), time.Unix(100, 0)); err == nil || !removed {
		t.Fatalf("expected invalid-label error and removal of valid expired lab: %v, removed=%v", err, removed)
	}
}

func TestFenceAllOnlyRemovesValidatedManagedContainers(t *testing.T) {
	id := "123e4567-e89b-12d3-a456-426614174000"
	resource := "bodha-" + id + "-1"
	removed := false
	d := &Docker{fenceDir: t.TempDir(), run: func(_ context.Context, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case args[0] == "rm":
			if args[len(args)-1] != resource {
				t.Fatal("removed unexpected container")
			}
			removed = true
			return nil, nil
		case strings.Contains(joined, `{{.Label "bodha.generation"}}`):
			return []byte("unrelated " + id + " 1\n" + resource + " " + id + " 1\n"), nil
		default:
			return []byte(resource + "\n"), nil
		}
	}}
	if err := d.FenceAll(context.Background()); err == nil || !removed {
		t.Fatalf("expected invalid-identity error and valid lab removal: %v, removed=%v", err, removed)
	}
}
