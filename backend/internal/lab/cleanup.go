package lab

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type CleanupRuntime interface {
	Destroy(context.Context, string, int) error
}

// CleanupOnce queues expired sessions and completes one idempotent stop job.
// Failed work remains leased until it can be retried by another worker.
func (s Store) CleanupOnce(ctx context.Context, runtime CleanupRuntime) error {
	if _, err := s.QueueExpired(ctx); err != nil {
		return err
	}
	job, err := s.LeaseStop(ctx, 2*time.Minute)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = runtime.Destroy(ctx, job.SessionID, job.Generation); err != nil {
		return err
	}
	return s.FinishLease(ctx, job)
}
