package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

var ErrWatchdogUnavailable = errors.New("independent lab watchdog is unavailable")

const watchdogFile = "bodha-reaper.heartbeat"
const watchdogMaxAge = 45 * time.Second

// WatchdogHealthy permits admission only after a recent independent sweep.
// The runtime directory is cleared on reboot, so old heartbeats cannot survive it.
func (d *Docker) WatchdogHealthy(now time.Time) error {
	if d.healthDir == "" {
		return ErrWatchdogUnavailable
	}
	info, err := os.Lstat(filepath.Join(d.healthDir, watchdogFile))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 1 {
		return ErrWatchdogUnavailable
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	age := now.Sub(info.ModTime())
	if !ok || int(stat.Uid) != os.Geteuid() || stat.Nlink != 1 || age < 0 || age > watchdogMaxAge {
		return ErrWatchdogUnavailable
	}
	return nil
}

// ReapAndHeartbeat invalidates the old heartbeat before sweeping, and only
// publishes a fresh one after every eligible container has been reconciled.
func (d *Docker) ReapAndHeartbeat(ctx context.Context) error {
	return d.ReapAndHeartbeatAfter(ctx, nil)
}

// ReapAndHeartbeatAfter runs additional reconciliation while admission is closed.
func (d *Docker) ReapAndHeartbeatAfter(ctx context.Context, reconcile func(context.Context) error) error {
	if d.healthDir == "" {
		return ErrWatchdogUnavailable
	}
	unlock, err := lockRuntime(ctx, d.healthDir, "bodha-watchdog.lock")
	if err != nil {
		return err
	}
	defer unlock()
	fail := func(cause error) error {
		cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return errors.Join(cause, d.FenceAll(cleanup))
	}
	path := filepath.Join(d.healthDir, watchdogFile)
	if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}
	if reconcile != nil {
		if err = reconcile(ctx); err != nil {
			return fail(err)
		}
	}
	if err = d.ReapExpired(ctx, time.Now()); err != nil {
		return fail(err)
	}
	if err = ctx.Err(); err != nil {
		return fail(err)
	}
	file, err := os.CreateTemp(d.healthDir, ".bodha-heartbeat-")
	if err != nil {
		return fail(err)
	}
	defer os.Remove(file.Name())
	if _, err = file.Write([]byte("1")); err != nil {
		_ = file.Close()
		return fail(err)
	}
	if err = errors.Join(file.Sync(), file.Close()); err != nil {
		return fail(err)
	}
	if err = os.Rename(file.Name(), path); err != nil {
		return fail(err)
	}
	return nil
}
