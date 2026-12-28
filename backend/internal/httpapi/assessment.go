package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"bodha/backend/internal/runner"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type AssessmentGateway interface {
	ValidateSearch(context.Context, runner.AssessmentInput) ([]runner.Check, error)
}

type attempt struct {
	ID             string         `json:"id"`
	Status         string         `json:"status"`
	Checks         []runner.Check `json:"checks"`
	Recommendation string         `json:"recommendation"`
}

const attemptColumns = "id::text, status, results, recommendation"

func scanAttempt(row pgx.Row) (attempt, error) {
	var a attempt
	err := row.Scan(&a.ID, &a.Status, &a.Checks, &a.Recommendation)
	return a, err
}

func (s *Server) getLabAssessment(c *gin.Context) {
	a, _, ok := s.session(c, false)
	if !ok {
		return
	}
	revision := c.Query("revision")
	if !workspaceRevision.MatchString(revision) {
		fail(c, http.StatusBadRequest, "INVALID_INPUT", "Invalid saved revision")
		return
	}
	result, err := scanAttempt(s.DB.QueryRow(c, `SELECT a.id::text, a.status, a.results, a.recommendation
		FROM validation_attempts a JOIN lab_sessions l ON l.id=a.lab_session_id AND l.generation=a.generation
		WHERE l.id::text=$1 AND a.user_id=$2 AND a.workspace_revision=$3`, c.Param("id"), a.ID, revision))
	if errors.Is(err, pgx.ErrNoRows) {
		fail(c, http.StatusNotFound, "NOT_FOUND", "No check for this saved revision")
		return
	}
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "ASSESSMENT_UNAVAILABLE", "Could not load the assessment")
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *Server) getAttempt(c *gin.Context) {
	a, _, ok := s.session(c, false)
	if !ok {
		return
	}
	result, err := scanAttempt(s.DB.QueryRow(c, "SELECT "+attemptColumns+" FROM validation_attempts WHERE user_id=$1 AND id::text=$2", a.ID, c.Param("id")))
	if errors.Is(err, pgx.ErrNoRows) {
		fail(c, http.StatusNotFound, "NOT_FOUND", "Assessment not found")
		return
	}
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "ASSESSMENT_UNAVAILABLE", "Could not load the assessment")
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *Server) validateLab(c *gin.Context) {
	a, _, ok := s.session(c, true)
	if !ok {
		return
	}
	var in struct {
		WorkspaceRevision string `json:"workspaceRevision"`
	}
	if c.ShouldBindJSON(&in) != nil || !workspaceRevision.MatchString(in.WorkspaceRevision) {
		fail(c, http.StatusBadRequest, "INVALID_INPUT", "Save the exercise before checking it")
		return
	}
	unavailable := func() {
		fail(c, http.StatusServiceUnavailable, "ASSESSMENT_UNAVAILABLE", "The check could not run. Your progress is unchanged.")
	}
	if s.Assessment == nil {
		unavailable()
		return
	}
	session, ok := s.readyTerminal(c, a.ID, c.Param("id"))
	if !ok || session.ChallengeID != "dsa-binary-search" || session.ChallengeVersion != 1 {
		unavailable()
		return
	}
	tx, err := s.lockWorkspace(c, a.ID, session.ID, session.Generation)
	if err != nil {
		unavailable()
		return
	}
	defer tx.Rollback(context.Background())
	result, err := scanAttempt(tx.QueryRow(c, "SELECT "+attemptColumns+" FROM validation_attempts WHERE lab_session_id=$1 AND user_id=$2 AND generation=$3 AND workspace_revision=$4",
		session.ID, a.ID, session.Generation, in.WorkspaceRevision))
	if err == nil {
		c.JSON(http.StatusOK, result)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		unavailable()
		return
	}
	checks, err := s.Assessment.ValidateSearch(c, runner.AssessmentInput{
		SessionID: session.ID, Generation: session.Generation, Revision: in.WorkspaceRevision,
	})
	if errors.Is(err, runner.ErrFileConflict) {
		fail(c, http.StatusConflict, "REVISION_CONFLICT", "The saved revision changed. Reload the exercise.")
		return
	}
	if err != nil || !validSearchChecks(checks) {
		unavailable()
		return
	}
	var active bool
	if err = tx.QueryRow(c, `SELECT expires_at>clock_timestamp() AND last_active_at>clock_timestamp()-interval '10 minutes'
		FROM lab_sessions WHERE id=$1`, session.ID).Scan(&active); err != nil || !active {
		unavailable()
		return
	}
	status, next := searchRecommendation(checks)
	encoded, err := json.Marshal(checks)
	if err != nil {
		unavailable()
		return
	}
	result, err = scanAttempt(tx.QueryRow(c, `INSERT INTO validation_attempts(lab_session_id,user_id,generation,workspace_revision,status,results,recommendation)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+attemptColumns, session.ID, a.ID, session.Generation, in.WorkspaceRevision, status, encoded, next))
	if err != nil {
		unavailable()
		return
	}
	for _, check := range checks {
		if _, err = tx.Exec(c, "INSERT INTO mastery_evidence(attempt_id,objective_id,outcome) VALUES ($1,$2,$3)", result.ID, check.ID, check.Passed); err != nil {
			unavailable()
			return
		}
	}
	if tx.Commit(c) != nil {
		unavailable()
		return
	}
	c.JSON(http.StatusCreated, result)
}

func validSearchChecks(checks []runner.Check) bool {
	ids := [...]string{"middle", "empty", "single", "first", "last", "absent"}
	if len(checks) != len(ids) {
		return false
	}
	for i, check := range checks {
		if check.ID != ids[i] {
			return false
		}
	}
	return true
}

func searchRecommendation(checks []runner.Check) (string, string) {
	for _, check := range checks {
		if !check.Passed {
			switch check.ID {
			case "middle":
				return "failed", "Trace the candidate range and decide what to discard after each comparison."
			case "absent":
				return "failed", "Trace a missing target until the candidate range is empty."
			default:
				return "failed", "Review the search boundaries. Try an empty array, a single value, and both endpoints."
			}
		}
	}
	return "passed", "Continue to First Matching Position and practice searching with duplicates."
}
