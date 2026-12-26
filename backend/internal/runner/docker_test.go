package runner

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFixedSandboxAndManagedCleanup(t *testing.T) {
	var calls [][]string
	d := &Docker{run: func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		if args[0] == "info" {
			return []byte(`{"SecurityOptions":["name=seccomp","name=rootless"],"CgroupVersion":"2","CgroupDriver":"systemd"}`), nil
		}
		if args[0] == "ps" {
			return []byte("bodha-123e4567-e89b-12d3-a456-426614174000-1\n"), nil
		}
		return []byte("ok"), nil
	}}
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

func TestReaperOnlyRemovesExpiredManagedResources(t *testing.T) {
	id := "123e4567-e89b-12d3-a456-426614174000"
	resource := "bodha-" + id + "-1"
	removed := false
	d := &Docker{run: func(_ context.Context, args ...string) ([]byte, error) {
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
	d := &Docker{run: func(_ context.Context, args ...string) ([]byte, error) {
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
