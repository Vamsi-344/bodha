// Package sarvam implements server-side provider contracts. It is not exposed by the API yet.
package sarvam

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	BaseURL, APIKey string
	HTTP            *http.Client
}

func (c Client) request(ctx context.Context, path, contentType string, body io.Reader, out any) error {
	if c.APIKey == "" {
		return errors.New("provider not configured")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	req, e := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(c.BaseURL, "/")+path, body)
	if e != nil {
		return e
	}
	req.Header.Set("api-subscription-key", c.APIKey)
	req.Header.Set("Content-Type", contentType)
	resp, e := client.Do(req)
	if e != nil {
		return errors.New("provider unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("provider error: status %d", resp.StatusCode)
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); e != nil {
		return errors.New("invalid provider response")
	}
	return nil
}
func (c Client) Chat(ctx context.Context, question string) (string, error) {
	return c.chat(ctx, "", question)
}

// Tutor sends the mentor's instructions separately from learner-provided text.
func (c Client) Tutor(ctx context.Context, instruction, question string) (string, error) {
	if len(instruction) == 0 || len(instruction) > 4000 {
		return "", errors.New("invalid instruction")
	}
	return c.chat(ctx, instruction, question)
}

func (c Client) chat(ctx context.Context, instruction, question string) (string, error) {
	if len(question) == 0 || len(question) > 8000 {
		return "", errors.New("invalid question")
	}
	messages := []map[string]string{}
	if instruction != "" {
		messages = append(messages, map[string]string{"role": "system", "content": instruction})
	}
	messages = append(messages, map[string]string{"role": "user", "content": question})
	payload, _ := json.Marshal(map[string]any{"model": "sarvam-105b", "messages": messages, "reasoning_effort": "none", "max_tokens": 1024, "stream": false})
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if e := c.request(ctx, "/v2/chat/completions", "application/json", bytes.NewReader(payload), &out); e != nil {
		return "", e
	}
	if len(out.Choices) == 0 || out.Choices[0].Message.Content == "" {
		return "", errors.New("invalid provider response")
	}
	return out.Choices[0].Message.Content, nil
}
func (c Client) Transcribe(ctx context.Context, audio []byte, language string) (string, error) {
	if len(audio) == 0 || len(audio) > 5<<20 {
		return "", errors.New("invalid audio")
	}
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range map[string]string{"model": "saaras:v4", "mode": "codemix", "language_code": language} {
		if e := w.WriteField(k, v); e != nil {
			return "", e
		}
	}
	part, e := w.CreateFormFile("file", "recording.wav")
	if e != nil {
		return "", e
	}
	if _, e = part.Write(audio); e != nil {
		return "", e
	}
	if e = w.Close(); e != nil {
		return "", e
	}
	var out struct {
		Transcript string `json:"transcript"`
	}
	if e = c.request(ctx, "/speech-to-text", w.FormDataContentType(), &b, &out); e != nil {
		return "", e
	}
	if out.Transcript == "" {
		return "", errors.New("invalid provider response")
	}
	return out.Transcript, nil
}
func (c Client) Speak(ctx context.Context, text, language, speaker string) ([]byte, error) {
	if len(text) == 0 || len([]rune(text)) > 700 || speaker == "" {
		return nil, errors.New("invalid speech request")
	}
	payload, _ := json.Marshal(map[string]string{"text": text, "language_code": language, "model": "bulbul:v4-flash", "speaker": speaker})
	var out struct {
		Audios []string `json:"audios"`
	}
	if e := c.request(ctx, "/text-to-speech", "application/json", bytes.NewReader(payload), &out); e != nil {
		return nil, e
	}
	if len(out.Audios) != 1 {
		return nil, errors.New("invalid provider audio")
	}
	audio, e := base64.StdEncoding.DecodeString(out.Audios[0])
	if e != nil || len(audio) < 12 || len(audio) > 5<<20 || string(audio[:4]) != "RIFF" || string(audio[8:12]) != "WAVE" {
		return nil, errors.New("invalid provider audio")
	}
	return audio, nil
}
