// runner is an experimental private Unix-socket service; browser admission stays disabled.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"bodha/backend/internal/runner"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

type watchdogMonitor struct{ failures int }

func (m *watchdogMonitor) observe(healthy bool) bool {
	if healthy {
		m.failures = 0
	} else {
		m.failures++
	}
	return m.failures >= 2
}

func run() error {
	socket := flag.String("socket", "", "private Unix socket path in a runner-owned 0700 directory")
	flag.Parse()
	if *socket == "" || !filepath.IsAbs(*socket) {
		return errors.New("absolute -socket path is required")
	}
	dir := filepath.Dir(*socket)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("socket directory must exist and have mode 0700")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() {
		return errors.New("socket directory must be owned by the runner")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != filepath.Clean(dir) {
		return errors.New("socket directory must not traverse symlinks")
	}
	if _, err = os.Lstat(*socket); !errors.Is(err, os.ErrNotExist) {
		return errors.New("socket path must not already exist")
	}
	runtime, err := runner.New(fmt.Sprintf("/run/user/%d/docker.sock", os.Geteuid()), os.Getenv("HOME"))
	if err != nil {
		return err
	}
	lockCtx, lockCancel := context.WithTimeout(context.Background(), time.Second)
	unlock, err := runtime.AcquireRunnerLock(lockCtx)
	lockCancel()
	if err != nil {
		return errors.New("another runner is active or runner lock is unavailable")
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	err = runtime.Check(ctx)
	cancel()
	if err != nil {
		return errors.New("runner security check failed")
	}
	reapCtx, reapCancel := context.WithTimeout(context.Background(), 20*time.Second)
	err = runtime.ReapExpired(reapCtx, time.Now())
	reapCancel()
	if err != nil {
		return errors.New("runner startup cleanup failed")
	}
	orphanCtx, orphanCancel := context.WithTimeout(context.Background(), 20*time.Second)
	err = runtime.CloseOrphanTerminals(orphanCtx)
	orphanCancel()
	if err != nil {
		return errors.New("runner terminal recovery failed")
	}
	listener, err := net.Listen("unix", *socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	defer os.Remove(*socket)
	if err = os.Chmod(*socket, 0600); err != nil {
		return err
	}
	server := &http.Server{Handler: runner.Handler(runtime), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 100 * time.Second, IdleTimeout: 30 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		var watchdog watchdogMonitor
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				cleanup, done := context.WithTimeout(ctx, 20*time.Second)
				if err := runtime.ReapExpired(cleanup, now); err != nil {
					log.Println("runner expiry cleanup failed")
				}
				done()
				if watchdog.observe(runtime.WatchdogHealthy(time.Now()) == nil) {
					stopLabs, finish := context.WithTimeout(ctx, 20*time.Second)
					if err := runtime.FenceAll(stopLabs); err != nil {
						log.Println("runner watchdog-failure cleanup failed")
					}
					finish()
				}
			}
		}
	}()
	go func() {
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
	}()
	log.Println("private experimental runner listening; browser access disabled")
	if err = server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
