package httpapi

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
)

func configMapCheck(source string) string {
	var manifest struct {
		Version  string `yaml:"apiVersion"`
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Data map[string]string `yaml:"data"`
	}
	decoder := yaml.NewDecoder(strings.NewReader(source), yaml.Strict())
	var extra any
	if err := decoder.Decode(&manifest); err != nil || !errors.Is(decoder.Decode(&extra), io.EOF) {
		return "Enter one valid ConfigMap YAML document."
	}
	if manifest.Version != "v1" || manifest.Kind != "ConfigMap" {
		return "Use apiVersion v1 and kind ConfigMap."
	}
	if manifest.Metadata.Name != "app-config" {
		return "Set metadata.name to app-config."
	}
	if manifest.Data["APP_MESSAGE"] != "hello" {
		return "Set data.APP_MESSAGE to hello."
	}
	return ""
}

func (s *Server) checkConfigMap(c *gin.Context) {
	user, _, ok := s.session(c, true)
	if !ok {
		return
	}
	var input struct {
		Manifest string `json:"manifest"`
	}
	if c.ShouldBindJSON(&input) != nil || len(input.Manifest) > 8192 {
		fail(c, http.StatusBadRequest, "INVALID_INPUT", "Enter a manifest under 8 KiB.")
		return
	}
	path := c.Param("id")
	var owns bool
	err := s.DB.QueryRow(c, `SELECT EXISTS (
		SELECT 1 FROM path_items i JOIN learning_paths p ON p.id=i.path_id
		WHERE p.id::text=$1 AND p.user_id=$2 AND i.challenge_slug='k8s-configmap'
	)`, path, user.ID).Scan(&owns)
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "DATABASE_UNAVAILABLE", "Could not check your roadmap.")
		return
	}
	if !owns {
		fail(c, http.StatusNotFound, "NOT_FOUND", "Lesson not found in your path.")
		return
	}
	if message := configMapCheck(input.Manifest); message != "" {
		c.JSON(http.StatusOK, gin.H{"passed": false, "message": message})
		return
	}
	result, err := s.DB.Exec(c, `UPDATE path_items i SET practice_at=COALESCE(i.practice_at,now())
		FROM learning_paths p WHERE p.id=i.path_id AND p.id::text=$1
		AND p.user_id=$2 AND i.challenge_slug='k8s-configmap'`, path, user.ID)
	if err != nil || result.RowsAffected() != 1 {
		fail(c, http.StatusServiceUnavailable, "DATABASE_UNAVAILABLE", "Could not save your progress.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"passed": true, "message": "ConfigMap checks passed. Your progress was saved."})
}
