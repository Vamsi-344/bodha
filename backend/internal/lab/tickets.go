package lab

import (
	"context"
	"errors"

	"bodha/backend/internal/auth"
	"github.com/jackc/pgx/v5"
)

// IssueTicket returns an opaque 30-second ticket only for the owner's ready lab.
func (s Store) IssueTicket(ctx context.Context, owner, sessionID string) (string, error) {
	if !uuid.MatchString(owner) || !uuid.MatchString(sessionID) {
		return "", ErrNotFound
	}
	token, err := auth.Token()
	if err != nil {
		return "", err
	}
	var id string
	err = s.DB.QueryRow(ctx, `INSERT INTO terminal_tickets(token_hash,lab_session_id,user_id,generation,expires_at)
 SELECT $1,id,user_id,generation,LEAST(expires_at,now()+interval '30 seconds') FROM lab_sessions
 WHERE id=$2 AND user_id=$3 AND state='READY' AND expires_at>clock_timestamp()
 AND last_active_at>clock_timestamp()-interval '10 minutes' RETURNING lab_session_id::text`, auth.HashToken(token), sessionID, owner).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return token, nil
}

// ConsumeTicket atomically consumes a ticket only for its owner and current generation.
func (s Store) ConsumeTicket(ctx context.Context, owner, sessionID, token string) (bool, error) {
	if !uuid.MatchString(owner) || !uuid.MatchString(sessionID) || len(token) != 43 {
		return false, nil
	}
	result, err := s.DB.Exec(ctx, `UPDATE terminal_tickets t SET consumed_at=now() FROM lab_sessions s
 WHERE t.token_hash=$1 AND t.lab_session_id=s.id AND t.user_id=s.user_id AND t.user_id=$2 AND s.id=$3
 AND t.generation=s.generation AND t.expires_at>now() AND t.consumed_at IS NULL AND s.state='READY' AND s.expires_at>clock_timestamp()
 AND s.last_active_at>clock_timestamp()-interval '10 minutes'`, auth.HashToken(token), owner, sessionID)
	if err != nil {
		return false, err
	}
	return result.RowsAffected() == 1, nil
}
