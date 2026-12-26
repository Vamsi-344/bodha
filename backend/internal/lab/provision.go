package lab

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type ProvisionRuntime interface {
	Destroy(context.Context, string, int) error
	Provision(context.Context, string, int, time.Time) error
}

// ProvisionOnce reserves one job. Retried jobs first fence the old generation.
func (s Store) ProvisionOnce(ctx context.Context, runtime ProvisionRuntime) error {
	job, err := s.LeaseProvision(ctx, 2*time.Minute)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if job.Attempt > 1 {
		if err = runtime.Destroy(ctx, job.SessionID, job.Generation); err != nil {
			return err
		}
		return s.RetryProvision(ctx, job)
	}
	if err = runtime.Provision(ctx, job.SessionID, job.Generation, job.ExpiresAt); err != nil {
		return err
	}
	return s.FinishLease(ctx, job)
}
