package lab

import "context"

type StatusRuntime interface {
	Running(context.Context, string, int) (bool, error)
}

// ReconcileReady revokes READY when a trusted runner confirms the sandbox is gone.
func (s Store) ReconcileReady(ctx context.Context, runtime StatusRuntime) error {
	rows, err := s.DB.Query(ctx, `SELECT id::text,generation FROM lab_sessions WHERE state='READY'`)
	if err != nil {
		return err
	}
	type identity struct {
		id         string
		generation int
	}
	var labs []identity
	for rows.Next() {
		var lab identity
		if err = rows.Scan(&lab.id, &lab.generation); err != nil {
			rows.Close()
			return err
		}
		labs = append(labs, lab)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, lab := range labs {
		running, err := runtime.Running(ctx, lab.id, lab.generation)
		if err != nil {
			return err
		}
		if !running {
			if _, err = s.DB.Exec(ctx, `UPDATE lab_sessions SET state='FAILED',error_code='RUNTIME_MISSING',updated_at=clock_timestamp()
			 WHERE id=$1 AND generation=$2 AND state='READY'`, lab.id, lab.generation); err != nil {
				return err
			}
		}
	}
	return nil
}
