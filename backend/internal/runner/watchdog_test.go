package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchdogRequiresSuccessfulRecentSweep(t *testing.T) {
	healthDir := t.TempDir()
	fail := false
	d := &Docker{healthDir: healthDir, fenceDir: t.TempDir(), run: func(context.Context, ...string) ([]byte, error) {
		if fail {
			return nil, errors.New("engine unavailable")
		}
		return nil, nil
	}}
	if !errors.Is(d.WatchdogHealthy(time.Now()), ErrWatchdogUnavailable) {
		t.Fatal("missing heartbeat accepted")
	}
	if err := d.ReapAndHeartbeat(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := d.WatchdogHealthy(time.Now()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(healthDir, watchdogFile)
	stale := time.Now().Add(-watchdogMaxAge - time.Second)
	if err := os.Chtimes(path, stale, stale); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(d.WatchdogHealthy(time.Now()), ErrWatchdogUnavailable) {
		t.Fatal("stale heartbeat accepted")
	}
	if err := d.ReapAndHeartbeat(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := d.ReapAndHeartbeatAfter(context.Background(), func(context.Context) error {
		if !errors.Is(d.WatchdogHealthy(time.Now()), ErrWatchdogUnavailable) {
			t.Error("admission stayed open during reconciliation")
		}
		return errors.New("database unavailable")
	}); err == nil || !errors.Is(d.WatchdogHealthy(time.Now()), ErrWatchdogUnavailable) {
		t.Fatal("failed database reconciliation left admission open")
	}
	if err := d.ReapAndHeartbeat(context.Background()); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := d.ReapAndHeartbeat(context.Background()); err == nil {
		t.Fatal("failed sweep accepted")
	}
	if !errors.Is(d.WatchdogHealthy(time.Now()), ErrWatchdogUnavailable) {
		t.Fatal("heartbeat survived a failed sweep")
	}
}

func TestProvisionFailsClosedWithoutWatchdog(t *testing.T) {
	calls := 0
	d := &Docker{healthDir: t.TempDir(), run: func(context.Context, ...string) ([]byte, error) { calls++; return nil, nil }}
	err := d.Provision(context.Background(), "123e4567-e89b-12d3-a456-426614174000", 1, time.Now().Add(time.Minute))
	if !errors.Is(err, ErrWatchdogUnavailable) || calls != 0 {
		t.Fatalf("watchdog gate failed: err=%v calls=%d", err, calls)
	}
}
