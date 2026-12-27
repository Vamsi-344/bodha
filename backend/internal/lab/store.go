// Package lab stores lab lifecycle state. It never executes learner code.
package lab

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalid  = errors.New("invalid lab request")
	ErrNotFound = errors.New("path or challenge not found")
	ErrCapacity = errors.New("lab capacity unavailable")
	ErrConflict = errors.New("idempotency key reused with different input")
)
var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type Store struct {
	DB        *pgxpool.Pool
	MaxActive int
}
type CreateInput struct {
	PathID           string `json:"pathId"`
	ChallengeID      string `json:"challengeId"`
	ChallengeVersion int    `json:"challengeVersion"`
}
type Session struct {
	ID               string    `json:"id"`
	PathID           string    `json:"pathId"`
	ChallengeID      string    `json:"challengeId"`
	ChallengeVersion int       `json:"challengeVersion"`
	State            string    `json:"state"`
	Generation       int       `json:"generation"`
	ExpiresAt        time.Time `json:"expiresAt"`
}

func validate(owner, key string, in CreateInput) error {
	if !uuid.MatchString(owner) || !uuid.MatchString(key) || !uuid.MatchString(in.PathID) || in.ChallengeVersion != 1 || in.ChallengeID != "dsa-binary-search" {
		return ErrInvalid
	}
	return nil
}
func (s Store) Create(ctx context.Context, owner, key string, in CreateInput) (Session, bool, error) {
	var out Session
	if err := validate(owner, key, in); err != nil {
		return out, false, err
	}
	if s.DB == nil || s.MaxActive < 1 {
		return out, false, ErrCapacity
	}
	data, _ := json.Marshal(in)
	hash := sha256.Sum256(data)
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return out, false, err
	}
	defer tx.Rollback(ctx)
	// A transaction-scoped lock makes capacity and idempotency checks atomic across API processes.
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(498327066)"); err != nil {
		return out, false, err
	}
	var existingHash []byte
	err = tx.QueryRow(ctx, `SELECT r.request_hash,s.id::text,s.path_id::text,s.challenge_slug,s.challenge_version,s.state,s.generation,s.expires_at FROM lab_requests r JOIN lab_sessions s ON s.id=r.lab_session_id WHERE r.user_id=$1 AND r.request_key=$2`, owner, key).Scan(&existingHash, &out.ID, &out.PathID, &out.ChallengeID, &out.ChallengeVersion, &out.State, &out.Generation, &out.ExpiresAt)
	if err == nil {
		if subtle.ConstantTimeCompare(existingHash, hash[:]) != 1 {
			return Session{}, false, ErrConflict
		}
		return out, true, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return out, false, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM path_items i JOIN learning_paths p ON p.id=i.path_id WHERE p.user_id=$1 AND p.id=$2 AND i.challenge_slug=$3 AND i.challenge_version=$4)`, owner, in.PathID, in.ChallengeID, in.ChallengeVersion).Scan(&exists); err != nil {
		return out, false, err
	}
	if !exists {
		return out, false, ErrNotFound
	}
	var count int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM lab_sessions WHERE state IN ('QUEUED','PROVISIONING','READY','RESETTING','STOPPING')`).Scan(&count); err != nil {
		return out, false, err
	}
	if count >= s.MaxActive {
		return out, false, ErrCapacity
	}
	err = tx.QueryRow(ctx, `INSERT INTO lab_sessions(user_id,path_id,challenge_slug,challenge_version,template_slug,template_version,state,expires_at) VALUES($1,$2,$3,$4,'python-dsa',1,'QUEUED',now()+interval '30 minutes') ON CONFLICT DO NOTHING RETURNING id::text,path_id::text,challenge_slug,challenge_version,state,generation,expires_at`, owner, in.PathID, in.ChallengeID, in.ChallengeVersion).Scan(&out.ID, &out.PathID, &out.ChallengeID, &out.ChallengeVersion, &out.State, &out.Generation, &out.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, false, ErrCapacity
	}
	if err != nil {
		return Session{}, false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO lab_jobs(lab_session_id,generation,action) VALUES($1,$2,'PROVISION')`, out.ID, out.Generation); err != nil {
		return Session{}, false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO lab_requests(user_id,request_key,request_hash,lab_session_id) VALUES($1,$2,$3,$4)`, owner, key, hash[:], out.ID); err != nil {
		return Session{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Session{}, false, err
	}
	return out, false, nil
}
func (s Store) Get(ctx context.Context, owner, id string) (Session, error) {
	var out Session
	if !uuid.MatchString(owner) || !uuid.MatchString(id) {
		return out, ErrNotFound
	}
	err := s.DB.QueryRow(ctx, `SELECT id::text,path_id::text,challenge_slug,challenge_version,state,generation,expires_at FROM lab_sessions WHERE user_id=$1 AND id=$2`, owner, id).Scan(&out.ID, &out.PathID, &out.ChallengeID, &out.ChallengeVersion, &out.State, &out.Generation, &out.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

// RequestReset fences the current generation before queuing its destruction.
func (s Store) RequestReset(ctx context.Context, owner, id string) error {
	if !uuid.MatchString(owner) || !uuid.MatchString(id) {
		return ErrNotFound
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var generation int
	err = tx.QueryRow(ctx, `UPDATE lab_sessions SET state='RESETTING',last_active_at=clock_timestamp(),updated_at=clock_timestamp()
	 WHERE id=$1 AND user_id=$2 AND state='READY' AND expires_at>clock_timestamp()
	 AND last_active_at>clock_timestamp()-interval '10 minutes'
	 RETURNING generation`, id, owner).Scan(&generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO lab_jobs(lab_session_id,generation,action) VALUES($1,$2,'RESET')`, id, generation); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RequestStop reserves durable cleanup without requiring a live runner.
func (s Store) RequestStop(ctx context.Context, owner, id string) error {
	if !uuid.MatchString(owner) || !uuid.MatchString(id) {
		return ErrNotFound
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state string
	var generation int
	err = tx.QueryRow(ctx, `SELECT state,generation FROM lab_sessions WHERE id=$1 AND user_id=$2 FOR UPDATE`, id, owner).Scan(&state, &generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if state == "STOPPED" || state == "EXPIRED" || state == "STOPPING" {
		return tx.Commit(ctx)
	}
	if _, err = tx.Exec(ctx, `UPDATE lab_sessions SET state='STOPPING',error_code=NULL,updated_at=clock_timestamp() WHERE id=$1`, id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO lab_jobs(lab_session_id,generation,action) VALUES($1,$2,'STOP')
	 ON CONFLICT (lab_session_id,generation,action) DO UPDATE SET state='PENDING',run_after=now(),lease_token=NULL,lease_until=NULL
	 WHERE lab_jobs.state IN ('DONE','CANCELED')`, id, generation); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FinishReset is called only after confirmed destruction of the old generation.
// The replacement generation and its provisioning job are created atomically.
func (s Store) FinishReset(ctx context.Context, job Job) error {
	if !uuid.MatchString(job.ID) || !uuid.MatchString(job.SessionID) || !uuid.MatchString(job.LeaseToken) || job.Generation < 1 || job.Action != "RESET" {
		return ErrInvalid
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var generation int
	err = tx.QueryRow(ctx, `SELECT s.generation FROM lab_sessions s JOIN lab_jobs j ON j.lab_session_id=s.id
	 WHERE s.id=$1 AND s.generation=$2 AND s.state='RESETTING' AND s.expires_at>clock_timestamp()
	 AND j.id=$3 AND j.generation=s.generation AND j.action='RESET' AND j.state='LEASED'
	 AND j.lease_token=$4 AND j.lease_until>clock_timestamp() FOR UPDATE OF s,j`, job.SessionID, job.Generation, job.ID, job.LeaseToken).Scan(&generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `UPDATE lab_jobs SET state='DONE',lease_token=NULL,lease_until=NULL
	 WHERE id=$1 AND state='LEASED' AND lease_token=$2 AND lease_until>clock_timestamp()`, job.ID, job.LeaseToken)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	err = tx.QueryRow(ctx, `UPDATE lab_sessions SET generation=generation+1,state='PROVISIONING',updated_at=clock_timestamp()
	 WHERE id=$1 AND generation=$2 AND state='RESETTING' AND expires_at>clock_timestamp() RETURNING generation`, job.SessionID, generation).Scan(&generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO lab_jobs(lab_session_id,generation,action) VALUES($1,$2,'PROVISION')`, job.SessionID, generation); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Job leases expire so a crashed worker cannot permanently hold a job.
type Job struct {
	ID         string
	SessionID  string
	Generation int
	Action     string
	LeaseToken string
	Attempt    int
	ExpiresAt  time.Time
}

func (s Store) Lease(ctx context.Context, duration time.Duration) (Job, error) {
	return s.lease(ctx, duration, "")
}

// LeaseStop reserves only cleanup work, leaving provisioning disabled.
func (s Store) LeaseStop(ctx context.Context, duration time.Duration) (Job, error) {
	return s.lease(ctx, duration, "STOP")
}

// LeaseReset reserves the old-generation destruction stage of a reset.
func (s Store) LeaseReset(ctx context.Context, duration time.Duration) (Job, error) {
	return s.lease(ctx, duration, "RESET")
}

func (s Store) LeaseProvision(ctx context.Context, duration time.Duration) (Job, error) {
	return s.lease(ctx, duration, "PROVISION")
}

func (s Store) lease(ctx context.Context, duration time.Duration, action string) (Job, error) {
	var job Job
	if duration < time.Second || duration > 5*time.Minute {
		return job, ErrInvalid
	}
	err := s.DB.QueryRow(ctx, `UPDATE lab_jobs SET state='LEASED', lease_token=gen_random_uuid(), lease_until=now()+($1 * interval '1 millisecond'), attempt_count=attempt_count+1
	 WHERE id=(SELECT j.id FROM lab_jobs j JOIN lab_sessions s ON s.id=j.lab_session_id
	 WHERE j.generation=s.generation
	 AND ($2='' OR j.action=$2)
	 AND ((j.state='PENDING' AND j.run_after<=now()) OR (j.state='LEASED' AND j.lease_until<now()))
	 AND ((j.action='PROVISION' AND s.state IN ('QUEUED','PROVISIONING') AND s.expires_at>now())
	   OR (j.action='RESET' AND s.state='RESETTING' AND s.expires_at>now())
	   OR (j.action='STOP' AND s.state='STOPPING'))
	 ORDER BY j.run_after,j.created_at FOR UPDATE OF j SKIP LOCKED LIMIT 1)
 RETURNING id::text,lab_session_id::text,generation,action,lease_token::text,attempt_count,
 (SELECT s.expires_at FROM lab_sessions s WHERE s.id=lab_jobs.lab_session_id)`, duration.Milliseconds(), action).Scan(&job.ID, &job.SessionID, &job.Generation, &job.Action, &job.LeaseToken, &job.Attempt, &job.ExpiresAt)
	return job, err
}

// RetryProvision is called only after the old generation has been destroyed.
// A new generation avoids reusing a possibly fenced or partially created one.
func (s Store) RetryProvision(ctx context.Context, job Job) error {
	if !uuid.MatchString(job.ID) || !uuid.MatchString(job.SessionID) || !uuid.MatchString(job.LeaseToken) || job.Generation < 1 || job.Action != "PROVISION" || job.Attempt < 2 {
		return ErrInvalid
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var generation int
	err = tx.QueryRow(ctx, `SELECT s.generation FROM lab_sessions s JOIN lab_jobs j ON j.lab_session_id=s.id
	 WHERE s.id=$1 AND s.generation=$2 AND s.state IN ('QUEUED','PROVISIONING') AND s.expires_at>clock_timestamp()
	 AND j.id=$3 AND j.generation=s.generation AND j.action='PROVISION' AND j.state='LEASED'
	 AND j.lease_token=$4 AND j.lease_until>clock_timestamp() AND j.attempt_count>=2 FOR UPDATE OF s,j`, job.SessionID, job.Generation, job.ID, job.LeaseToken).Scan(&generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `UPDATE lab_jobs SET state='CANCELED',lease_token=NULL,lease_until=NULL
	 WHERE id=$1 AND state='LEASED' AND lease_token=$2 AND lease_until>clock_timestamp()`, job.ID, job.LeaseToken)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	err = tx.QueryRow(ctx, `UPDATE lab_sessions SET generation=generation+1,state='PROVISIONING',updated_at=clock_timestamp()
	 WHERE id=$1 AND generation=$2 AND state IN ('QUEUED','PROVISIONING') AND expires_at>clock_timestamp() RETURNING generation`, job.SessionID, generation).Scan(&generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO lab_jobs(lab_session_id,generation,action) VALUES($1,$2,'PROVISION')`, job.SessionID, generation); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// QueueExpired atomically reserves cleanup before a session can be marked expired.
func (s Store) QueueExpired(ctx context.Context) (int64, error) {
	result, err := s.DB.Exec(ctx, `WITH expired AS (
	 UPDATE lab_sessions SET state='STOPPING',error_code=CASE WHEN expires_at<=clock_timestamp() THEN 'EXPIRED' ELSE 'IDLE_EXPIRED' END,updated_at=clock_timestamp()
	 WHERE state IN ('QUEUED','PROVISIONING','READY','RESETTING')
	 AND (expires_at<=clock_timestamp() OR (state='READY' AND last_active_at<=clock_timestamp()-interval '10 minutes'))
	 RETURNING id,generation
	) INSERT INTO lab_jobs(lab_session_id,generation,action)
	 SELECT id,generation,'STOP' FROM expired ON CONFLICT (lab_session_id,generation,action) DO NOTHING`)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected(), nil
}

// FinishLease records a successful runtime operation and its state transition atomically.
func (s Store) FinishLease(ctx context.Context, job Job) error {
	if !uuid.MatchString(job.ID) || !uuid.MatchString(job.SessionID) || !uuid.MatchString(job.LeaseToken) || job.Generation < 1 || (job.Action != "PROVISION" && job.Action != "STOP") {
		return ErrInvalid
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state string
	err = tx.QueryRow(ctx, `SELECT s.state FROM lab_jobs j JOIN lab_sessions s ON s.id=j.lab_session_id
	 WHERE j.id=$1 AND j.lab_session_id=$2 AND j.generation=$3 AND j.action=$4
	 AND j.state='LEASED' AND j.lease_token=$5 AND j.lease_until>clock_timestamp()
	 AND s.generation=j.generation
	 AND ((j.action='PROVISION' AND s.state IN ('QUEUED','PROVISIONING') AND s.expires_at>clock_timestamp())
	   OR (j.action='STOP' AND s.state='STOPPING')) FOR UPDATE OF s,j`, job.ID, job.SessionID, job.Generation, job.Action, job.LeaseToken).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `UPDATE lab_sessions SET state=CASE WHEN $1='STOP' THEN
	 CASE WHEN expires_at<=clock_timestamp() OR error_code IN ('EXPIRED','IDLE_EXPIRED') THEN 'EXPIRED' WHEN error_code='RUNTIME_MISSING' THEN 'FAILED' ELSE 'STOPPED' END ELSE 'READY' END,
	 last_active_at=CASE WHEN $1='PROVISION' THEN clock_timestamp() ELSE last_active_at END,
	 updated_at=clock_timestamp() WHERE id=$2 AND generation=$3 AND state=$4
	 AND ($1='STOP' OR expires_at>clock_timestamp())`, job.Action, job.SessionID, job.Generation, state)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	result, err = tx.Exec(ctx, `UPDATE lab_jobs SET state='DONE',lease_token=NULL,lease_until=NULL
	 WHERE id=$1 AND state='LEASED' AND lease_token=$2 AND lease_until>clock_timestamp()`, job.ID, job.LeaseToken)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	return tx.Commit(ctx)
}
