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

// CleanupOnce prioritizes expiry, then destroys one stopped or resetting generation.
// Failed work remains leased until it can be retried by another worker.
func (s Store) CleanupOnce(ctx context.Context, runtime CleanupRuntime) error {
	if _, err := s.QueueExpired(ctx); err != nil {
		return err
	}
	job, err := s.LeaseStop(ctx, 2*time.Minute)
	if errors.Is(err, pgx.ErrNoRows) {
		job, err = s.LeaseReset(ctx, 2*time.Minute)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
	}
	if err != nil {
		return err
	}
	if err = runtime.Destroy(ctx, job.SessionID, job.Generation); err != nil {
		return err
	}
	if job.Action == "RESET" {
		return s.FinishReset(ctx, job)
	}
	return s.FinishLease(ctx, job)
}
