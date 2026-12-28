package sarvam

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestContracts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api-subscription-key") != "test-key" {
			t.Error("missing key")
		}
		switch r.URL.Path {
		case "/v2/chat/completions":
			var p map[string]any
			if json.NewDecoder(r.Body).Decode(&p) != nil || p["model"] != "sarvam-105b" || p["stream"] != false || p["reasoning_effort"] != "none" || p["max_tokens"] != float64(1024) {
				t.Error("invalid chat payload")
			}
			w.Write([]byte(`{"choices":[{"message":{"content":"hint"}}]}`))
		case "/speech-to-text":
			if r.ParseMultipartForm(6<<20) != nil || r.FormValue("model") != "saaras:v4" || r.FormValue("mode") != "codemix" {
				t.Error("invalid speech payload")
			}
			f, _, e := r.FormFile("file")
			if e != nil {
				t.Error(e)
			} else {
				f.Close()
			}
			w.Write([]byte(`{"transcript":"hello"}`))
		case "/text-to-speech":
			var p map[string]any
			json.NewDecoder(r.Body).Decode(&p)
			if p["model"] != "bulbul:v4-flash" || p["speaker"] != "test" {
				t.Error("invalid tts payload")
			}
			w.Write([]byte(`{"audios":["UklGRgAAAABXQVZF"]}`))
		default:
			t.Error("unexpected endpoint")
		}
	}))
	defer server.Close()
	c := Client{BaseURL: server.URL, APIKey: "test-key"}
	ctx := context.Background()
	if s, e := c.Chat(ctx, "test"); e != nil || s != "hint" {
		t.Fatal(s, e)
	}
	if s, e := c.Transcribe(ctx, []byte("sample"), "unknown"); e != nil || s != "hello" {
		t.Fatal(s, e)
	}
	if _, e := c.Speak(ctx, "hello", "en-IN", "test"); e != nil {
		t.Fatal(e)
	}
}

func TestTutorSeparatesInstructionsFromQuestion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if len(request.Messages) != 2 || request.Messages[0].Role != "system" || request.Messages[0].Content != "Guide the learner" || request.Messages[1].Role != "user" || request.Messages[1].Content != "How do I start?" {
			t.Errorf("unexpected messages: %#v", request.Messages)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Consider the input."}}]}`))
	}))
	defer server.Close()
	client := Client{BaseURL: server.URL, APIKey: "test-key"}
	got, err := client.Tutor(context.Background(), "Guide the learner", "How do I start?")
	if err != nil || got != "Consider the input." {
		t.Fatalf("Tutor: %q, %v", got, err)
	}
}
func TestErrors(t *testing.T) {
	for _, status := range []int{402, 429, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
			defer srv.Close()
			if _, e := (Client{BaseURL: srv.URL, APIKey: "test"}).Chat(context.Background(), "hello"); e == nil {
				t.Fatal("expected error")
			}
		})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"audios":["aW52YWxpZA=="]}`)) }))
	defer srv.Close()
	if _, e := (Client{BaseURL: srv.URL, APIKey: "test"}).Speak(context.Background(), "hello", "en-IN", "test"); e == nil {
		t.Fatal("expected invalid audio")
	}
}

func TestMalformedAndCanceledRequests(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`not-json`))
	}))
	defer srv.Close()
	client := Client{BaseURL: srv.URL, APIKey: "test"}
	if _, err := client.Chat(context.Background(), "hello"); err == nil {
		t.Fatal("expected malformed response to fail")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Chat(ctx, "hello"); err == nil {
		t.Fatal("expected canceled request to fail")
	}
}
