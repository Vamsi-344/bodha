package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func (s *Server) markLessonRead(c *gin.Context) {
	user, _, ok := s.session(c, true)
	if !ok {
		return
	}
	result, err := s.DB.Exec(c, `UPDATE path_items i SET read_at=COALESCE(i.read_at,now())
		FROM learning_paths p WHERE p.id=i.path_id AND p.id::text=$1
		AND p.user_id=$2 AND i.challenge_slug=$3`, c.Param("id"), user.ID, c.Param("slug"))
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "DATABASE_UNAVAILABLE", "Could not save your progress.")
		return
	}
	if result.RowsAffected() == 0 {
		fail(c, http.StatusNotFound, "NOT_FOUND", "Lesson not found in your path.")
		return
	}
	c.Status(http.StatusNoContent)
}
