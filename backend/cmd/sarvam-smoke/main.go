// sarvam-smoke makes three paid provider calls only when run explicitly.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"bodha/backend/internal/sarvam"
)

func main() {
	if len(os.Args) != 2 || os.Getenv("SARVAM_API_KEY") == "" {
		fmt.Fprintln(os.Stderr, "usage: SARVAM_API_KEY=... go run ./cmd/sarvam-smoke <short-wav-file>")
		os.Exit(2)
	}
	audio, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot read audio")
		os.Exit(1)
	}
	client := sarvam.Client{BaseURL: "https://api.sarvam.ai", APIKey: os.Getenv("SARVAM_API_KEY")}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	if _, err = client.Chat(ctx, "Give one short conceptual hint about binary search boundaries."); err != nil {
		fmt.Fprintln(os.Stderr, "chat:", err)
		os.Exit(1)
	}
	fmt.Println("chat: success")
	if _, err = client.Transcribe(ctx, audio, "en-IN"); err != nil {
		fmt.Fprintln(os.Stderr, "speech-to-text:", err)
		os.Exit(1)
	}
	fmt.Println("speech-to-text: success")
	if _, err = client.Speak(ctx, "Check the final candidate.", "en-IN", "shubh_enhi_ads"); err != nil {
		fmt.Fprintln(os.Stderr, "text-to-speech:", err)
		os.Exit(1)
	}
	fmt.Println("text-to-speech: success")
}
