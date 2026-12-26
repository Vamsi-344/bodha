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
	if !uuid.MatchString(owner) || !uuid.MatchString(key) || !uuid.MatchString(in.PathID) || in.ChallengeVersion != 1 || (in.ChallengeID != "dsa-binary-search" && in.ChallengeID != "dsa-boundary-search") {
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

// Job leases expire so a crashed worker cannot permanently hold a job.
type Job struct {
	ID         string
	SessionID  string
	Generation int
	Action     string
	LeaseToken string
}

func (s Store) Lease(ctx context.Context, duration time.Duration) (Job, error) {
	var job Job
	if duration < time.Second || duration > 5*time.Minute {
		return job, ErrInvalid
	}
	err := s.DB.QueryRow(ctx, `UPDATE lab_jobs SET state='LEASED', lease_token=gen_random_uuid(), lease_until=now()+($1 * interval '1 millisecond'), attempt_count=attempt_count+1
	 WHERE id=(SELECT j.id FROM lab_jobs j JOIN lab_sessions s ON s.id=j.lab_session_id
	 WHERE j.generation=s.generation
	 AND ((j.state='PENDING' AND j.run_after<=now()) OR (j.state='LEASED' AND j.lease_until<now()))
	 AND ((j.action='PROVISION' AND s.state IN ('QUEUED','PROVISIONING') AND s.expires_at>now())
	   OR (j.action='RESET' AND s.state='RESETTING' AND s.expires_at>now())
	   OR (j.action='STOP' AND s.state='STOPPING'))
	 ORDER BY j.run_after,j.created_at FOR UPDATE OF j SKIP LOCKED LIMIT 1)
 RETURNING id::text,lab_session_id::text,generation,action,lease_token::text`, duration.Milliseconds()).Scan(&job.ID, &job.SessionID, &job.Generation, &job.Action, &job.LeaseToken)
	return job, err
}

// FinishLease rejects an expired or replaced lease; it does not imply runtime success.
func (s Store) FinishLease(ctx context.Context, job Job) error {
	if !uuid.MatchString(job.ID) || !uuid.MatchString(job.LeaseToken) {
		return ErrInvalid
	}
	result, err := s.DB.Exec(ctx, `UPDATE lab_jobs j SET state='DONE',lease_token=NULL,lease_until=NULL
	 FROM lab_sessions s WHERE j.lab_session_id=s.id AND j.generation=s.generation
	 AND j.id=$1 AND j.state='LEASED' AND j.lease_token=$2 AND j.lease_until>now()
	 AND ((j.action='PROVISION' AND s.state IN ('QUEUED','PROVISIONING') AND s.expires_at>now())
	   OR (j.action='RESET' AND s.state='RESETTING' AND s.expires_at>now())
	   OR (j.action='STOP' AND s.state='STOPPING'))`, job.ID, job.LeaseToken)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}
