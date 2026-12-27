package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"

	"bodha/backend/internal/runner"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

// editorActivity extends a live lab only for an authenticated user edit.
func (s *Server) editorActivity(c *gin.Context) {
	a, _, ok := s.session(c, true)
	if !ok {
		return
	}
	session, ok := s.readyTerminal(c, a.ID, c.Param("id"))
	if !ok {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	token, err := c.Cookie("bodha_session")
	if err != nil || !s.recordTerminalActivity(c, a.ID, session.ID, session.Generation, token) {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

var workspaceRevision = regexp.MustCompile(`^[0-9a-f]{64}$`)

type WorkspaceGateway interface {
	ReadFile(context.Context, string, int, string) (runner.WorkspaceFile, error)
	WriteFile(context.Context, string, int, string, string, string) (runner.WorkspaceFile, error)
}

func (s *Server) lockWorkspace(ctx context.Context, owner, id string, generation int) (pgx.Tx, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	var found int
	err = tx.QueryRow(ctx, `SELECT generation FROM lab_sessions WHERE id=$1 AND user_id=$2 AND generation=$3
	 AND state='READY' AND expires_at>clock_timestamp() AND last_active_at>clock_timestamp()-interval '10 minutes' FOR UPDATE`, id, owner, generation).Scan(&found)
	if err != nil {
		_ = tx.Rollback(context.Background())
		return nil, err
	}
	return tx, nil
}

func (s *Server) readLabFile(c *gin.Context) {
	a, _, ok := s.session(c, false)
	if !ok {
		return
	}
	if c.Param("path") != "solution.py" {
		fail(c, http.StatusNotFound, "NOT_FOUND", "File not found")
		return
	}
	session, ok := s.readyTerminal(c, a.ID, c.Param("id"))
	if !ok || s.Workspace == nil {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	tx, err := s.lockWorkspace(c, a.ID, session.ID, session.Generation)
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	file, err := s.Workspace.ReadFile(c, session.ID, session.Generation, "solution.py")
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	var stillActive bool
	if err = tx.QueryRow(c, `SELECT expires_at>clock_timestamp() AND last_active_at>clock_timestamp()-interval '10 minutes' FROM lab_sessions WHERE id=$1`, session.ID).Scan(&stillActive); err != nil || !stillActive {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	if err = tx.Commit(c); err != nil {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	c.JSON(http.StatusOK, file)
}

func (s *Server) writeLabFile(c *gin.Context) {
	a, _, ok := s.session(c, true)
	if !ok {
		return
	}
	if c.Param("path") != "solution.py" {
		fail(c, http.StatusNotFound, "NOT_FOUND", "File not found")
		return
	}
	var input struct {
		Content  *string `json:"content"`
		Revision string  `json:"revision"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var extra any
	if decoder.Decode(&input) != nil || decoder.Decode(&extra) != io.EOF || input.Content == nil || len([]byte(*input.Content)) > 64<<10 || !workspaceRevision.MatchString(input.Revision) {
		fail(c, http.StatusBadRequest, "INVALID_INPUT", "Invalid workspace file")
		return
	}
	session, ok := s.readyTerminal(c, a.ID, c.Param("id"))
	if !ok || s.Workspace == nil {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	tx, err := s.lockWorkspace(c, a.ID, session.ID, session.Generation)
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	file, err := s.Workspace.WriteFile(c, session.ID, session.Generation, "solution.py", *input.Content, input.Revision)
	if errors.Is(err, runner.ErrFileConflict) {
		fail(c, http.StatusConflict, "REVISION_CONFLICT", "The file changed; reload before saving")
		return
	}
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	result, err := tx.Exec(c, `UPDATE lab_sessions SET last_active_at=clock_timestamp(),updated_at=clock_timestamp()
	 WHERE id=$1 AND generation=$2 AND state='READY' AND expires_at>clock_timestamp()
	 AND last_active_at>clock_timestamp()-interval '10 minutes'`, session.ID, session.Generation)
	if err != nil || result.RowsAffected() != 1 || tx.Commit(c) != nil {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab workspace is unavailable")
		return
	}
	c.JSON(http.StatusOK, file)
}
