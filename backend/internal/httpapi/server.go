package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"bodha/backend/internal/auth"
	"bodha/backend/internal/catalog"
	"bodha/backend/internal/lab"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Server struct {
	DB         *pgxpool.Pool
	Catalog    catalog.Catalog
	Origin     string
	Secure     bool
	Terminal   TerminalGateway
	Workspace  WorkspaceGateway
	Assessment AssessmentGateway
	Mentor     MentorGateway
	mu         sync.Mutex
	attempts   map[string][]time.Time
}
type account struct{ ID, Email, Language string }

type pathAssessment struct {
	Stage          string `json:"stage"`
	Recommendation string `json:"recommendation"`
}

func (s *Server) allowsOrigin(origin string) bool {
	if origin == s.Origin {
		return true
	}
	const hostname = "http://localhost:3000"
	const address = "http://127.0.0.1:3000"
	return !s.Secure && ((s.Origin == hostname && origin == address) || (s.Origin == address && origin == hostname))
}

func (s *Server) Router() *gin.Engine {
	r := gin.New()
	// The API is loopback-only; forwarded client IP headers are never trusted.
	if err := r.SetTrustedProxies(nil); err != nil {
		panic(err)
	}
	r.Use(gin.Recovery())
	r.Use(func(c *gin.Context) {
		limit := int64(64 << 10)
		if c.Request.Method == http.MethodPut && strings.HasPrefix(c.Request.URL.Path, "/api/v1/labs/") && strings.HasSuffix(c.Request.URL.Path, "/files/solution.py") {
			limit = 512 << 10
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Header("Cache-Control", "no-store")
		if c.Request.Method != "GET" && !s.allowsOrigin(c.Request.Header.Get("Origin")) {
			fail(c, 403, "ORIGIN", "Invalid origin")
			return
		}
		c.Next()
	})
	v := r.Group("/api/v1")
	v.GET("/healthz", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })
	v.GET("/readyz", func(c *gin.Context) {
		if s.DB.Ping(c) != nil {
			fail(c, 503, "DATABASE_UNAVAILABLE", "Database unavailable")
			return
		}
		c.JSON(200, gin.H{"status": "ok", "labs": "unavailable"})
	})
	v.POST("/auth/register", s.register)
	v.POST("/auth/login", s.login)
	v.GET("/catalog", func(c *gin.Context) {
		c.JSON(200, gin.H{"challenges": s.Catalog.Challenges, "kubernetes": "unavailable"})
	})
	v.GET("/me", s.me)
	v.POST("/auth/logout", s.logout)
	v.GET("/paths", s.listPaths)
	v.POST("/paths", s.createPath)
	v.GET("/paths/:id", s.getPath)
	v.POST("/paths/:id/lessons/:slug/read", s.markLessonRead)
	v.POST("/paths/:id/lessons/k8s-configmap/check", s.checkConfigMap)
	v.POST("/labs", s.createLab)
	v.GET("/labs/:id", s.getLab)
	v.POST("/labs/:id/reset", s.resetLab)
	v.POST("/labs/:id/stop", s.stopLab)
	v.POST("/labs/:id/terminal-ticket", s.issueTerminalTicket)
	v.POST("/labs/:id/activity", s.editorActivity)
	v.GET("/labs/:id/terminal", s.terminalSocket)
	v.GET("/labs/:id/files/:path", s.readLabFile)
	v.PUT("/labs/:id/files/:path", s.writeLabFile)
	v.POST("/labs/:id/validate", s.validateLab)
	v.GET("/labs/:id/assessment", s.getLabAssessment)
	v.GET("/attempts/:id", s.getAttempt)
	v.POST("/mentor/hint", s.mentorHint)
	return r
}

func (s *Server) resetLab(c *gin.Context) {
	a, _, ok := s.session(c, true)
	if !ok {
		return
	}
	if _, ok = s.readyTerminal(c, a.ID, c.Param("id")); !ok {
		fail(c, 503, "LAB_UNAVAILABLE", "Lab is unavailable")
		return
	}
	store := lab.Store{DB: s.DB}
	if err := store.RequestReset(c, a.ID, c.Param("id")); err != nil {
		fail(c, 503, "LAB_UNAVAILABLE", "Could not reset lab")
		return
	}
	session, err := store.Get(c, a.ID, c.Param("id"))
	if err != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load lab")
		return
	}
	c.JSON(http.StatusAccepted, session)
}

func (s *Server) stopLab(c *gin.Context) {
	a, _, ok := s.session(c, true)
	if !ok {
		return
	}
	store := lab.Store{DB: s.DB}
	if err := store.RequestStop(c, a.ID, c.Param("id")); errors.Is(err, lab.ErrNotFound) {
		fail(c, 404, "NOT_FOUND", "Lab not found")
		return
	} else if err != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not stop lab")
		return
	}
	session, err := store.Get(c, a.ID, c.Param("id"))
	if err != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load lab")
		return
	}
	c.JSON(http.StatusAccepted, session)
}

func (s *Server) createLab(c *gin.Context) {
	a, _, ok := s.session(c, true)
	if !ok {
		return
	}
	var in lab.CreateInput
	if c.ShouldBindJSON(&in) != nil || in.ChallengeVersion != 1 || in.ChallengeID != "dsa-binary-search" {
		fail(c, 400, "INVALID_INPUT", "Choose an available Python challenge")
		return
	}
	var owned bool
	if err := s.DB.QueryRow(c, `SELECT EXISTS(SELECT 1 FROM path_items i JOIN learning_paths p ON p.id=i.path_id WHERE p.user_id=$1 AND p.id::text=$2 AND i.challenge_slug=$3 AND i.challenge_version=$4)`, a.ID, in.PathID, in.ChallengeID, in.ChallengeVersion).Scan(&owned); err != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not check the learning path")
		return
	}
	if !owned {
		fail(c, 404, "NOT_FOUND", "Challenge not found in your path")
		return
	}
	if s.Terminal == nil {
		fail(c, 503, "LAB_UNAVAILABLE", "Secure lab runner is not available yet")
		return
	}
	ready, err := s.Terminal.Ready(c)
	if err != nil || !ready {
		fail(c, 503, "LAB_UNAVAILABLE", "Secure lab runner is not available yet")
		return
	}
	session, _, err := (lab.Store{DB: s.DB, MaxActive: 3}).Create(c, a.ID, c.GetHeader("Idempotency-Key"), in)
	switch {
	case errors.Is(err, lab.ErrInvalid):
		fail(c, 400, "INVALID_INPUT", "Provide a valid idempotency key")
	case errors.Is(err, lab.ErrNotFound):
		fail(c, 404, "NOT_FOUND", "Challenge not found in your path")
	case errors.Is(err, lab.ErrConflict):
		fail(c, 409, "IDEMPOTENCY_CONFLICT", "This request key was used for a different lab")
	case errors.Is(err, lab.ErrCapacity):
		fail(c, 409, "LAB_CAPACITY", "No lab slot is available")
	case err != nil:
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not create lab")
	default:
		c.JSON(http.StatusAccepted, session)
	}
}

func (s *Server) getLab(c *gin.Context) {
	a, _, ok := s.session(c, false)
	if !ok {
		return
	}
	session, err := (lab.Store{DB: s.DB}).Get(c, a.ID, c.Param("id"))
	if errors.Is(err, lab.ErrNotFound) {
		fail(c, 404, "NOT_FOUND", "Lab not found")
		return
	}
	if err != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load lab")
		return
	}
	c.JSON(200, session)
}
func fail(c *gin.Context, status int, code, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": msg}})
}
func (s *Server) allow(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attempts == nil {
		s.attempts = map[string][]time.Time{}
	}
	now := time.Now()
	for key, stamps := range s.attempts {
		if len(stamps) == 0 || now.Sub(stamps[len(stamps)-1]) > time.Minute {
			delete(s.attempts, key)
		}
	}
	if len(s.attempts) > 10000 {
		return false
	}
	a := s.attempts[ip]
	if len(a) >= 10 {
		return false
	}
	s.attempts[ip] = append(a, now)
	return true
}
func (s *Server) cookies(c *gin.Context, session, csrf string) {
	for name, value := range map[string]string{"bodha_session": session, "bodha_csrf": csrf} {
		http.SetCookie(c.Writer, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: 86400, HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteLaxMode})
	}
}
func (s *Server) session(c *gin.Context, mutation bool) (account, string, bool) {
	var a account
	token, e := c.Cookie("bodha_session")
	csrf, e2 := c.Cookie("bodha_csrf")
	if e != nil || e2 != nil {
		fail(c, 401, "UNAUTHENTICATED", "Sign in to continue")
		return a, "", false
	}
	var csrfHash []byte
	err := s.DB.QueryRow(c, "SELECT u.id::text,u.email,u.preferred_language,s.csrf_hash FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.expires_at>now() AND s.revoked_at IS NULL AND u.disabled_at IS NULL", auth.HashToken(token)).Scan(&a.ID, &a.Email, &a.Language, &csrfHash)
	if err != nil || subtle.ConstantTimeCompare(csrfHash, auth.HashToken(csrf)) != 1 {
		fail(c, 401, "UNAUTHENTICATED", "Sign in to continue")
		return a, "", false
	}
	if mutation && subtle.ConstantTimeCompare([]byte(c.GetHeader("X-CSRF-Token")), []byte(csrf)) != 1 {
		fail(c, 403, "CSRF", "Invalid request token")
		return a, "", false
	}
	return a, csrf, true
}
func (s *Server) register(c *gin.Context) {
	if !s.allow(c.ClientIP()) {
		fail(c, 429, "RATE_LIMIT", "Try again later")
		return
	}
	var in struct{ Invite, Email, Password string }
	if c.ShouldBindJSON(&in) != nil {
		fail(c, 400, "INVALID_INPUT", "Invalid registration")
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	address, e := mail.ParseAddress(in.Email)
	if e != nil || address.Address != in.Email || len(in.Email) > 254 || len(in.Password) < 12 || len(in.Password) > 128 || len(in.Invite) > 128 {
		fail(c, 400, "INVALID_INPUT", "Enter a valid email, invitation and password of at least 12 characters")
		return
	}
	hash, e := auth.HashPassword(in.Password)
	if e != nil {
		fail(c, 500, "INTERNAL", "Could not create account")
		return
	}
	sess, e := auth.Token()
	if e != nil {
		fail(c, 500, "INTERNAL", "Could not create session")
		return
	}
	csrf, e := auth.Token()
	if e != nil {
		fail(c, 500, "INTERNAL", "Could not create session")
		return
	}
	tx, e := s.DB.Begin(c)
	if e != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Database unavailable")
		return
	}
	defer tx.Rollback(c)
	tag, e := tx.Exec(c, "UPDATE invitations SET consumed_at=now() WHERE token_hash=$1 AND consumed_at IS NULL AND expires_at>now()", auth.HashToken(in.Invite))
	if e != nil || tag.RowsAffected() != 1 {
		fail(c, 400, "INVALID_INVITE", "Invitation is invalid or expired")
		return
	}
	var id string
	e = tx.QueryRow(c, "INSERT INTO users(email,password_hash) VALUES($1,$2) RETURNING id::text", in.Email, hash).Scan(&id)
	if e != nil {
		fail(c, 409, "REGISTRATION_FAILED", "Could not create account")
		return
	}
	_, e = tx.Exec(c, "INSERT INTO sessions(token_hash,user_id,csrf_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 day')", auth.HashToken(sess), id, auth.HashToken(csrf))
	if e != nil || tx.Commit(c) != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not create account")
		return
	}
	s.cookies(c, sess, csrf)
	c.JSON(201, gin.H{"id": id, "email": in.Email, "csrfToken": csrf})
}
func (s *Server) login(c *gin.Context) {
	if !s.allow(c.ClientIP()) {
		fail(c, 429, "RATE_LIMIT", "Try again later")
		return
	}
	var in struct{ Email, Password string }
	if c.ShouldBindJSON(&in) != nil || len(in.Password) > 128 {
		fail(c, 400, "INVALID_INPUT", "Invalid login")
		return
	}
	var id, hash string
	err := s.DB.QueryRow(c, "SELECT id::text,password_hash FROM users WHERE email=$1 AND disabled_at IS NULL", strings.ToLower(strings.TrimSpace(in.Email))).Scan(&id, &hash)
	if err != nil || !auth.VerifyPassword(hash, in.Password) {
		fail(c, 401, "INVALID_CREDENTIALS", "Email or password is incorrect")
		return
	}
	sess, e := auth.Token()
	if e != nil {
		fail(c, 500, "INTERNAL", "Could not create session")
		return
	}
	csrf, e := auth.Token()
	if e != nil {
		fail(c, 500, "INTERNAL", "Could not create session")
		return
	}
	tx, e := s.DB.Begin(c)
	if e != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not create session")
		return
	}
	defer tx.Rollback(c)
	if old, err := c.Cookie("bodha_session"); err == nil {
		if _, e = tx.Exec(c, "UPDATE sessions SET revoked_at=now() WHERE token_hash=$1", auth.HashToken(old)); e != nil {
			fail(c, 503, "DATABASE_UNAVAILABLE", "Could not create session")
			return
		}
	}
	_, e = tx.Exec(c, "INSERT INTO sessions(token_hash,user_id,csrf_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 day')", auth.HashToken(sess), id, auth.HashToken(csrf))
	if e != nil || tx.Commit(c) != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not create session")
		return
	}
	s.cookies(c, sess, csrf)
	c.JSON(200, gin.H{"id": id, "csrfToken": csrf})
}
func (s *Server) me(c *gin.Context) {
	a, csrf, ok := s.session(c, false)
	if ok {
		c.JSON(200, gin.H{"id": a.ID, "email": a.Email, "language": a.Language, "csrfToken": csrf})
	}
}
func (s *Server) logout(c *gin.Context) {
	_, _, ok := s.session(c, true)
	if !ok {
		return
	}
	token, _ := c.Cookie("bodha_session")
	if _, err := s.DB.Exec(c, "UPDATE sessions SET revoked_at=now() WHERE token_hash=$1", auth.HashToken(token)); err != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not sign out")
		return
	}
	for _, n := range []string{"bodha_session", "bodha_csrf"} {
		http.SetCookie(c.Writer, &http.Cookie{Name: n, Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteLaxMode})
	}
	c.Status(204)
}

type pathInput struct {
	Domain   string            `json:"domain"`
	Goal     string            `json:"goal"`
	Level    string            `json:"level"`
	Minutes  int               `json:"minutesPerDay"`
	Language string            `json:"language"`
	Answers  map[string]string `json:"diagnosticAnswers"`
}

var diagnostic = map[string]map[string]string{"dsa": {"dsa-1": "sorted", "dsa-2": "empty", "dsa-3": "halve"}, "go": {"go-1": "400", "go-2": "201", "go-3": "json"}, "k8s": {"k8s-1": "pod", "k8s-2": "configmap", "k8s-3": "traffic"}}

func validatePath(in pathInput) error {
	if _, ok := diagnostic[in.Domain]; !ok {
		return errors.New("invalid domain")
	}
	if len(strings.TrimSpace(in.Goal)) < 3 || len(in.Goal) > 500 || (in.Level != "beginner" && in.Level != "intermediate") || in.Minutes < 5 || in.Minutes > 240 || (in.Language != "en-IN" && in.Language != "te-IN" && in.Language != "hi-IN") || len(in.Answers) != 3 {
		return errors.New("invalid path details")
	}
	for id, a := range in.Answers {
		if _, ok := diagnostic[in.Domain][id]; !ok || len(a) == 0 || len(a) > 100 {
			return errors.New("invalid diagnostic answers")
		}
	}
	return nil
}

// plan prioritizes goal matches while preserving prerequisite order.
func roadmapWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}

func plan(challenges []catalog.Challenge, in pathInput) []catalog.Challenge {
	needsReview := false
	for id, answer := range in.Answers {
		if answer != diagnostic[in.Domain][id] {
			needsReview = true
		}
	}
	selected := make([]catalog.Challenge, 0)
	eligible := make(map[string]catalog.Challenge)
	for _, ch := range challenges {
		if ch.Domain == in.Domain && (!ch.DiagnosticReview || needsReview) {
			eligible[ch.ID] = ch
		}
	}
	seen := make(map[string]bool)
	var appendPrerequisites func(catalog.Challenge)
	appendPrerequisites = func(ch catalog.Challenge) {
		if seen[ch.ID] {
			return
		}
		seen[ch.ID] = true
		for _, id := range ch.Prerequisites {
			if pre, ok := eligible[id]; ok {
				appendPrerequisites(pre)
			}
		}
		selected = append(selected, ch)
	}
	goal := map[string]bool{}
	for _, word := range roadmapWords(in.Goal) {
		if len(word) >= 4 {
			goal[word] = true
		}
	}
	priority := map[string]int{}
	for _, ch := range eligible {
		for _, word := range roadmapWords(ch.Title) {
			if goal[word] {
				priority[ch.ID] += 3
			}
		}
		for _, word := range roadmapWords(ch.Lesson) {
			if goal[word] {
				priority[ch.ID]++
			}
		}
	}
	ranked := append([]catalog.Challenge(nil), challenges...)
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].DiagnosticReview != ranked[j].DiagnosticReview {
			return ranked[i].DiagnosticReview
		}
		return priority[ranked[i].ID] > priority[ranked[j].ID]
	})
	for _, ch := range ranked {
		if _, ok := eligible[ch.ID]; ok {
			appendPrerequisites(ch)
		}
	}
	return selected
}

func (s *Server) createPath(c *gin.Context) {
	a, _, ok := s.session(c, true)
	if !ok {
		return
	}
	var in pathInput
	if c.ShouldBindJSON(&in) != nil || validatePath(in) != nil {
		fail(c, 400, "INVALID_INPUT", "Check your path details and diagnostic answers")
		return
	}
	tx, e := s.DB.Begin(c)
	if e != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Database unavailable")
		return
	}
	defer tx.Rollback(c)
	var id string
	e = tx.QueryRow(c, "INSERT INTO learning_paths(user_id,domain,goal,level,minutes_per_day,language) VALUES($1,$2,$3,$4,$5,$6) RETURNING id::text", a.ID, in.Domain, strings.TrimSpace(in.Goal), in.Level, in.Minutes, in.Language).Scan(&id)
	if e != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not create path")
		return
	}
	pos := 0
	for _, ch := range plan(s.Catalog.Challenges, in) {
		_, e = tx.Exec(c, "INSERT INTO path_items(path_id,challenge_slug,challenge_version,position) VALUES($1,$2,$3,$4)", id, ch.ID, ch.Version, pos)
		if e != nil {
			fail(c, 503, "DATABASE_UNAVAILABLE", "Could not create path")
			return
		}
		pos++
	}
	for q, answer := range in.Answers {
		_, e = tx.Exec(c, "INSERT INTO diagnostic_answers(path_id,question_id,answer,correct) VALUES($1,$2,$3,$4)", id, q, answer, answer == diagnostic[in.Domain][q])
		if e != nil {
			fail(c, 503, "DATABASE_UNAVAILABLE", "Could not save diagnostic")
			return
		}
	}
	if e = tx.Commit(c); e != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not create path")
		return
	}
	c.JSON(201, gin.H{"id": id})
}
func (s *Server) listPaths(c *gin.Context) {
	a, _, ok := s.session(c, false)
	if !ok {
		return
	}
	rows, e := s.DB.Query(c, "SELECT id::text,domain,goal,level,minutes_per_day,language FROM learning_paths WHERE user_id=$1 ORDER BY created_at DESC", a.ID)
	if e != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load paths")
		return
	}
	defer rows.Close()
	items := []gin.H{}
	for rows.Next() {
		var id, domain, goal, level, language string
		var minutes int
		if rows.Scan(&id, &domain, &goal, &level, &minutes, &language) != nil {
			fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load paths")
			return
		}
		items = append(items, gin.H{"id": id, "domain": domain, "goal": goal, "level": level, "minutesPerDay": minutes, "language": language})
	}
	if rows.Err() != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load paths")
		return
	}
	c.JSON(200, gin.H{"items": items, "nextCursor": nil})
}
func (s *Server) getPath(c *gin.Context) {
	a, _, ok := s.session(c, false)
	if !ok {
		return
	}
	var id, domain, goal, level, language string
	var minutes int
	e := s.DB.QueryRow(c, "SELECT id::text,domain,goal,level,minutes_per_day,language FROM learning_paths WHERE id::text=$1 AND user_id=$2", c.Param("id"), a.ID).Scan(&id, &domain, &goal, &level, &minutes, &language)
	if e != nil {
		fail(c, 404, "NOT_FOUND", "Path not found")
		return
	}
	rows, e := s.DB.Query(c, `SELECT cv.document, p.read_at IS NOT NULL,
	 (SELECT count(*) FROM validation_attempts a JOIN lab_sessions l ON l.id=a.lab_session_id
	  WHERE l.path_id=p.path_id AND l.challenge_slug=p.challenge_slug AND l.challenge_version=p.challenge_version),
	 p.practice_at IS NOT NULL OR EXISTS(SELECT 1 FROM validation_attempts a JOIN lab_sessions l ON l.id=a.lab_session_id
	  WHERE l.path_id=p.path_id AND l.challenge_slug=p.challenge_slug AND l.challenge_version=p.challenge_version AND a.status='passed')
	 FROM path_items p LEFT JOIN catalog_versions cv ON cv.kind=p.challenge_kind AND cv.slug=p.challenge_slug AND cv.version=p.challenge_version WHERE p.path_id=$1 ORDER BY p.position`, id)
	if e != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load path")
		return
	}
	defer rows.Close()
	items := []gin.H{}
	read, demonstrated := 0, 0
	next := ""
	for rows.Next() {
		var raw []byte
		var wasRead, passed bool
		var attempts int
		if rows.Scan(&raw, &wasRead, &attempts, &passed) != nil {
			fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load path")
			return
		}
		var ch catalog.Challenge
		if err := json.Unmarshal(raw, &ch); err != nil {
			fail(c, 503, "INVALID_CATALOG", "Could not load path")
			return
		}
		if wasRead {
			read++
		}
		if passed {
			demonstrated++
		}
		if next == "" && !passed && (!wasRead || ch.ID == "k8s-configmap" || ch.ID == "dsa-binary-search" && s.Workspace != nil && s.Assessment != nil) {
			next = ch.ID
		}
		items = append(items, gin.H{"id": ch.ID, "version": ch.Version, "title": ch.Title, "lesson": ch.Lesson, "read": wasRead, "attempts": attempts, "passed": passed})
	}
	if rows.Err() != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load path")
		return
	}
	var needsReview bool
	if err := s.DB.QueryRow(c, "SELECT EXISTS(SELECT 1 FROM diagnostic_answers WHERE path_id=$1 AND NOT correct)", id).Scan(&needsReview); err != nil {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load diagnostic")
		return
	}
	var latest *pathAssessment
	var stage, recommendation string
	err := s.DB.QueryRow(c, `SELECT CASE a.status WHEN 'passed' THEN 'demonstrated' ELSE 'developing' END, a.recommendation
	 FROM validation_attempts a JOIN lab_sessions l ON l.id=a.lab_session_id
	 WHERE l.path_id=$1 AND a.user_id=$2 ORDER BY a.finished_at DESC, a.id DESC LIMIT 1`, id, a.ID).Scan(&stage, &recommendation)
	if err == nil {
		latest = &pathAssessment{Stage: stage, Recommendation: recommendation}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		fail(c, 503, "DATABASE_UNAVAILABLE", "Could not load assessment progress")
		return
	}
	c.JSON(200, gin.H{"id": id, "domain": domain, "goal": goal, "level": level, "minutesPerDay": minutes, "language": language, "items": items, "diagnosticReview": needsReview, "assessment": latest, "progress": gin.H{"read": read, "demonstrated": demonstrated, "total": len(items), "next": next}, "pythonLab": s.Terminal != nil && s.Workspace != nil})
}
