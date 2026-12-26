// labreaper performs one independent, host-side expiry sweep.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"bodha/backend/internal/runner"
)

func main() {
	runtime, err := runner.New(fmt.Sprintf("/run/user/%d/docker.sock", os.Geteuid()), os.Getenv("HOME"))
	if err != nil {
		log.Fatal("reaper configuration rejected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := runtime.ReapExpired(ctx, time.Now()); err != nil {
		log.Fatalf("expiry sweep failed: %v", err)
	}
}
