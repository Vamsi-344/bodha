package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"bodha/backend/internal/auth"
	"bodha/backend/internal/lab"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// TerminalGateway is the private runner connection, not a host shell.
type TerminalGateway interface {
	Ready(context.Context) (bool, error)
	Running(context.Context, string, int) (bool, error)
	OpenTerminal(context.Context, string, int) (*websocket.Conn, error)
}

func (s *Server) readyTerminal(ctx context.Context, owner, id string) (lab.Session, bool) {
	if s.Terminal == nil {
		return lab.Session{}, false
	}
	session, err := (lab.Store{DB: s.DB}).Get(ctx, owner, id)
	if err != nil || session.State != "READY" || !session.ExpiresAt.After(time.Now()) {
		return lab.Session{}, false
	}
	var active bool
	if err = s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM lab_sessions WHERE id=$1 AND user_id=$2 AND generation=$3
	 AND state='READY' AND expires_at>clock_timestamp() AND last_active_at>clock_timestamp()-interval '10 minutes')`, session.ID, owner, session.Generation).Scan(&active); err != nil || !active {
		return lab.Session{}, false
	}
	ready, err := s.Terminal.Ready(ctx)
	if err != nil || !ready {
		return lab.Session{}, false
	}
	running, err := s.Terminal.Running(ctx, session.ID, session.Generation)
	return session, err == nil && running
}

func (s *Server) issueTerminalTicket(c *gin.Context) {
	a, _, ok := s.session(c, true)
	if !ok {
		return
	}
	if _, ok = s.readyTerminal(c, a.ID, c.Param("id")); !ok {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab terminal is unavailable")
		return
	}
	ticket, err := (lab.Store{DB: s.DB}).IssueTicket(c, a.ID, c.Param("id"))
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab terminal is unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ticket": ticket})
}

func (s *Server) terminalSocket(c *gin.Context) {
	a, _, ok := s.session(c, false)
	if !ok {
		return
	}
	if !s.allowsOrigin(c.Request.Header.Get("Origin")) {
		fail(c, http.StatusForbidden, "ORIGIN", "Invalid origin")
		return
	}
	session, ok := s.readyTerminal(c, a.ID, c.Param("id"))
	if !ok {
		fail(c, http.StatusServiceUnavailable, "LAB_UNAVAILABLE", "Lab terminal is unavailable")
		return
	}
	sessionToken, err := c.Cookie("bodha_session")
	if err != nil {
		fail(c, http.StatusUnauthorized, "UNAUTHENTICATED", "Sign in to continue")
		return
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return s.allowsOrigin(r.Header.Get("Origin")) }}
	browser, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer browser.Close()
	browser.SetReadLimit(8192)
	_ = browser.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, raw, err := browser.ReadMessage()
	if err != nil || kind != websocket.TextMessage {
		return
	}
	var first struct {
		Type   string `json:"type"`
		Ticket string `json:"ticket"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var trailing any
	if decoder.Decode(&first) != nil || decoder.Decode(&trailing) != io.EOF || first.Type != "ticket" {
		return
	}
	used, err := (lab.Store{DB: s.DB}).ConsumeTicket(c, a.ID, session.ID, first.Ticket)
	if err != nil || !used || !s.terminalAuthorized(c, a.ID, session.ID, session.Generation, sessionToken) {
		return
	}
	running, err := s.Terminal.Running(c, session.ID, session.Generation)
	if err != nil || !running {
		return
	}
	upstream, err := s.Terminal.OpenTerminal(c, session.ID, session.Generation)
	if err != nil {
		return
	}
	defer upstream.Close()
	upstream.SetReadLimit(8192)
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	var wg sync.WaitGroup
	relay := func(dst, src *websocket.Conn, input bool) {
		defer wg.Done()
		defer cancel()
		for {
			if input {
				_ = src.SetReadDeadline(time.Now().Add(70 * time.Second))
			}
			kind, data, err := src.ReadMessage()
			if err != nil || kind != websocket.TextMessage {
				return
			}
			if input {
				var message struct {
					Type string `json:"type"`
					Data string `json:"data"`
					Rows uint16 `json:"rows"`
					Cols uint16 `json:"cols"`
				}
				decoder := json.NewDecoder(bytes.NewReader(data))
				decoder.DisallowUnknownFields()
				var extra any
				if decoder.Decode(&message) != nil || decoder.Decode(&extra) != io.EOF {
					return
				}
				switch message.Type {
				case "input":
					if len(message.Data) == 0 || len(message.Data) > 4096 || message.Rows != 0 || message.Cols != 0 || !s.recordTerminalActivity(ctx, a.ID, session.ID, session.Generation, sessionToken) {
						return
					}
				case "resize":
					if message.Data != "" || message.Rows < 1 || message.Rows > 100 || message.Cols < 1 || message.Cols > 240 {
						return
					}
				case "ping":
					if message.Data != "" || message.Rows != 0 || message.Cols != 0 {
						return
					}
				default:
					return
				}
			}
			_ = dst.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if dst.WriteMessage(kind, data) != nil {
				return
			}
		}
	}
	wg.Add(2)
	go relay(upstream, browser, true)
	go relay(browser, upstream, false)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-ticker.C:
			check, done := context.WithTimeout(ctx, 2*time.Second)
			valid := s.terminalAuthorized(check, a.ID, session.ID, session.Generation, sessionToken)
			if valid {
				valid, err = s.Terminal.Running(check, session.ID, session.Generation)
				valid = err == nil && valid
			}
			done()
			if !valid {
				break loop
			}
		}
	}
	cancel()
	_ = browser.Close()
	_ = upstream.Close()
	wg.Wait()
}

func (s *Server) terminalAuthorized(ctx context.Context, owner, id string, generation int, token string) bool {
	var valid bool
	err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sessions a JOIN users u ON u.id=a.user_id
	 JOIN lab_sessions l ON l.user_id=u.id WHERE a.token_hash=$1 AND u.id=$2 AND l.id=$3 AND l.generation=$4
	 AND a.revoked_at IS NULL AND a.expires_at>now() AND u.disabled_at IS NULL AND l.state='READY' AND l.expires_at>clock_timestamp()
	 AND l.last_active_at>clock_timestamp()-interval '10 minutes')`, auth.HashToken(token), owner, id, generation).Scan(&valid)
	return err == nil && valid
}

func (s *Server) recordTerminalActivity(ctx context.Context, owner, id string, generation int, token string) bool {
	result, err := s.DB.Exec(ctx, `UPDATE lab_sessions l SET last_active_at=clock_timestamp()
	 WHERE l.id=$1 AND l.user_id=$2 AND l.generation=$3 AND l.state='READY' AND l.expires_at>clock_timestamp()
	 AND l.last_active_at>clock_timestamp()-interval '10 minutes'
	 AND EXISTS (SELECT 1 FROM sessions a JOIN users u ON u.id=a.user_id WHERE a.token_hash=$4 AND u.id=l.user_id
	 AND a.revoked_at IS NULL AND a.expires_at>clock_timestamp() AND u.disabled_at IS NULL)`, id, owner, generation, auth.HashToken(token))
	return err == nil && result.RowsAffected() == 1
}
