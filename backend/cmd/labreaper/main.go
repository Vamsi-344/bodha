// labreaper performs one independent, host-side expiry sweep.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"bodha/backend/internal/lab"
	"bodha/backend/internal/runner"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	runtime, err := runner.New(fmt.Sprintf("/run/user/%d/docker.sock", os.Geteuid()), os.Getenv("HOME"))
	if err != nil {
		log.Fatal("reaper configuration rejected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := sweep(ctx, runtime); err != nil {
		log.Fatalf("expiry sweep failed: %v", err)
	}
}

func sweep(ctx context.Context, runtime *runner.Docker) error {
	return runtime.ReapAndHeartbeatAfter(ctx, func(ctx context.Context) error {
		url := os.Getenv("DATABASE_URL")
		if url == "" {
			return fmt.Errorf("database configuration missing")
		}
		db, err := pgxpool.New(ctx, url)
		if err != nil {
			return fmt.Errorf("database unavailable")
		}
		defer db.Close()
		store := lab.Store{DB: db}
		if _, err = store.QueueExpired(ctx); err != nil {
			return fmt.Errorf("idle expiry queue unavailable")
		}
		if err = store.ReapStopping(ctx, runtime); err != nil {
			return fmt.Errorf("reserved cleanup failed")
		}
		return nil
	})
}
