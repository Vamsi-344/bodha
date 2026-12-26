package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

// TerminalStream is a PTY in a managed sandbox, never a host shell.
type TerminalStream interface {
	io.ReadWriteCloser
	Resize(rows, cols uint16) error
}

type TerminalOpenFunc func(context.Context, string, int) (TerminalStream, error)

// PrivateTerminalHandler is intended only for a protected Unix-socket service.
// Browser authentication and one-use ticket validation belong to the API bridge.
// It is not mounted by Handler while browser admission remains disabled.
func PrivateTerminalHandler(open TerminalOpenFunc) http.Handler {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" }}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		id := query.Get("sessionId")
		generation, err := strconv.Atoi(query.Get("generation"))
		if r.Method != http.MethodGet || len(query) != 2 || len(query["sessionId"]) != 1 || len(query["generation"]) != 1 || err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if _, err = name(id, generation); err != nil {
			http.Error(w, "invalid session", http.StatusBadRequest)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		stream, err := open(r.Context(), id, generation)
		if err != nil {
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_ = conn.WriteJSON(map[string]string{"type": "error", "code": "LAB_UNAVAILABLE"})
			return
		}
		defer stream.Close()
		conn.SetReadLimit(8192)
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err = conn.WriteJSON(map[string]string{"type": "status", "state": "ready"}); err != nil {
			return
		}
		go func() {
			defer conn.Close()
			buf := make([]byte, 4096)
			pending := make([]byte, 0, 4100)
			for {
				n, readErr := stream.Read(buf)
				pending = append(pending, buf[:n]...)
				var out strings.Builder
				for len(pending) > 0 {
					if !utf8.FullRune(pending) && readErr == nil {
						break
					}
					r, size := utf8.DecodeRune(pending)
					out.WriteRune(r)
					pending = pending[size:]
				}
				if out.Len() > 0 {
					_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
					if conn.WriteJSON(map[string]string{"type": "output", "data": out.String()}) != nil {
						return
					}
				}
				if readErr != nil {
					return
				}
			}
		}()
		for {
			_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
			kind, data, err := conn.ReadMessage()
			if err != nil || kind != websocket.TextMessage {
				return
			}
			var msg struct {
				Type string `json:"type"`
				Data string `json:"data"`
				Rows uint16 `json:"rows"`
				Cols uint16 `json:"cols"`
			}
			decoder := json.NewDecoder(bytes.NewReader(data))
			decoder.DisallowUnknownFields()
			var extra any
			if decoder.Decode(&msg) != nil || decoder.Decode(&extra) != io.EOF {
				return
			}
			switch msg.Type {
			case "input":
				if len(msg.Data) > 4096 || msg.Rows != 0 || msg.Cols != 0 {
					return
				}
				if n, err := io.WriteString(stream, msg.Data); err != nil || n != len(msg.Data) {
					return
				}
			case "resize":
				if msg.Data != "" || msg.Rows < 1 || msg.Rows > 100 || msg.Cols < 1 || msg.Cols > 240 || stream.Resize(msg.Rows, msg.Cols) != nil {
					return
				}
			case "ping":
				if msg.Data != "" || msg.Rows != 0 || msg.Cols != 0 {
					return
				}
			default:
				return
			}
		}
	})
}
