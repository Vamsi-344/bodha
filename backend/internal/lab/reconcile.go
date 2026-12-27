package lab

import "context"

// ReapStopping fences each cleanup-reserved generation independently of job leases.
func (s Store) ReapStopping(ctx context.Context, runtime CleanupRuntime) error {
	rows, err := s.DB.Query(ctx, `SELECT id::text,generation FROM lab_sessions WHERE state='STOPPING'`)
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
		if err = runtime.Destroy(ctx, lab.id, lab.generation); err != nil {
			return err
		}
	}
	return nil
}

type StatusRuntime interface {
	Running(context.Context, string, int) (bool, error)
}

// ReconcileReady reserves cleanup when a trusted runner confirms a sandbox is gone.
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
			if _, err = s.DB.Exec(ctx, `WITH missing AS (
			 UPDATE lab_sessions SET state='STOPPING',error_code='RUNTIME_MISSING',updated_at=clock_timestamp()
			 WHERE id=$1 AND generation=$2 AND state='READY' RETURNING id,generation
			) INSERT INTO lab_jobs(lab_session_id,generation,action)
			 SELECT id,generation,'STOP' FROM missing
			 ON CONFLICT (lab_session_id,generation,action) DO UPDATE SET state='PENDING',run_after=now(),lease_token=NULL,lease_until=NULL
			 WHERE lab_jobs.state IN ('DONE','CANCELED')`, lab.id, lab.generation); err != nil {
				return err
			}
		}
	}
	return nil
}
