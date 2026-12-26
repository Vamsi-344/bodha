package runner

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type testTerminal struct {
	reader *io.PipeReader
	writer *io.PipeWriter
	input  chan string
	resize chan [2]uint16
	once   sync.Once
}

func (t *testTerminal) Read(p []byte) (int, error) { return t.reader.Read(p) }
func (t *testTerminal) Write(p []byte) (int, error) {
	t.input <- string(p)
	return len(p), nil
}
func (t *testTerminal) Resize(rows, cols uint16) error {
	t.resize <- [2]uint16{rows, cols}
	return nil
}
func (t *testTerminal) Close() error {
	t.once.Do(func() { _ = t.reader.Close(); _ = t.writer.Close() })
	return nil
}

func TestPrivateTerminalProtocol(t *testing.T) {
	r, w := io.Pipe()
	stream := &testTerminal{reader: r, writer: w, input: make(chan string, 1), resize: make(chan [2]uint16, 1)}
	server := httptest.NewServer(PrivateTerminalHandler(func(_ context.Context, id string, generation int) (TerminalStream, error) {
		if id != "123e4567-e89b-12d3-a456-426614174000" || generation != 1 {
			t.Error("unexpected session")
		}
		return stream, nil
	}))
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "?sessionId=123e4567-e89b-12d3-a456-426614174000&generation=1"
	headers := http.Header{"Origin": []string{"https://untrusted.example"}}
	if conn, response, err := websocket.DefaultDialer.Dial(url, headers); err == nil || response == nil || response.StatusCode != http.StatusForbidden {
		if conn != nil {
			conn.Close()
		}
		t.Fatal("browser origin was accepted on the private endpoint")
	}
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var message map[string]string
	if err = conn.ReadJSON(&message); err != nil || message["state"] != "ready" {
		t.Fatalf("ready: %v %#v", err, message)
	}
	if err = conn.WriteJSON(map[string]string{"type": "input", "data": "pwd\n"}); err != nil {
		t.Fatal(err)
	}
	select {
	case input := <-stream.input:
		if input != "pwd\n" {
			t.Fatal("wrong terminal input")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal input timed out")
	}
	if err = conn.WriteJSON(map[string]any{"type": "resize", "rows": 30, "cols": 100}); err != nil {
		t.Fatal(err)
	}
	select {
	case size := <-stream.resize:
		if size != [2]uint16{30, 100} {
			t.Fatal("wrong terminal dimensions")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal resize timed out")
	}
	go func() { _, _ = w.Write([]byte{0xe0}); _, _ = w.Write([]byte{0xa4, 0x85}) }()
	if err = conn.ReadJSON(&message); err != nil || message["type"] != "output" || message["data"] != "अ" {
		t.Fatalf("split UTF-8 output: %v %#v", err, message)
	}
	if err = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"input","data":"x","unexpected":true}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = conn.ReadMessage(); err == nil {
		t.Fatal("invalid terminal message accepted")
	}
}

func TestPrivateTerminalRejectsInvalidMessages(t *testing.T) {
	for _, payload := range []string{
		`{"type":"resize","rows":0,"cols":80}`,
		`{"type":"resize","rows":101,"cols":80}`,
		`{"type":"input","data":"` + strings.Repeat("x", 4097) + `"}`,
		`{"type":"ping","data":"unexpected"}`,
		`{"type":"unknown"}`,
	} {
		r, w := io.Pipe()
		stream := &testTerminal{reader: r, writer: w, input: make(chan string, 1), resize: make(chan [2]uint16, 1)}
		server := httptest.NewServer(PrivateTerminalHandler(func(context.Context, string, int) (TerminalStream, error) { return stream, nil }))
		url := "ws" + strings.TrimPrefix(server.URL, "http") + "?sessionId=123e4567-e89b-12d3-a456-426614174000&generation=1"
		conn, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			server.Close()
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var ready map[string]string
		if err = conn.ReadJSON(&ready); err != nil {
			t.Fatal(err)
		}
		if err = conn.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
			t.Fatal(err)
		}
		if _, _, err = conn.ReadMessage(); err == nil {
			t.Fatalf("invalid message accepted: %s", payload)
		}
		select {
		case <-stream.input:
			t.Fatal("invalid input reached terminal")
		default:
		}
		select {
		case <-stream.resize:
			t.Fatal("invalid resize reached terminal")
		default:
		}
		_ = conn.Close()
		server.Close()
	}
}
