package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"bodha/backend/internal/catalog"
	"bodha/backend/internal/httpapi"
	"bodha/backend/internal/runnerclient"
	"bodha/backend/internal/sarvam"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	dbURL := os.Getenv("DATABASE_URL")
	origin := os.Getenv("APP_ORIGIN")
	if dbURL == "" || origin == "" {
		log.Fatal("DATABASE_URL and APP_ORIGIN are required")
	}
	secure := os.Getenv("APP_ENV") != "development"
	if secure && (len(origin) < 8 || origin[:8] != "https://") {
		log.Fatal("HTTPS origin required outside development")
	}
	if !secure && origin != "http://localhost:3000" && origin != "http://127.0.0.1:3000" {
		log.Fatal("development origin must be localhost")
	}
	f, err := os.Open("../content/catalog.yaml")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	cat, err := catalog.Load(f)
	if err != nil {
		log.Fatal(err)
	}
	db, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err = db.Ping(context.Background()); err != nil {
		log.Fatal("database unavailable")
	}
	if err = catalog.Sync(context.Background(), db, cat); err != nil {
		log.Fatalf("catalog sync failed: %v", err)
	}
	if encoded := os.Getenv("BODHA_PREVIEW_INVITE_SHA256"); encoded != "" {
		hash, err := hex.DecodeString(encoded)
		if !secure || len(hash) != sha256.Size || err != nil {
			log.Fatal("BODHA_PREVIEW_INVITE_SHA256 requires production and a hex SHA-256 digest")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err = db.Exec(ctx, `INSERT INTO invitations(token_hash, expires_at)
			VALUES ($1, now() + interval '24 hours') ON CONFLICT (token_hash) DO NOTHING`, hash)
		cancel()
		if err != nil {
			log.Fatal("could not seed preview invitation")
		}
	}
	s := httpapi.Server{DB: db, Catalog: cat, Origin: origin, Secure: secure}
	if key := os.Getenv("SARVAM_API_KEY"); key != "" {
		s.Mentor = sarvam.Client{BaseURL: "https://api.sarvam.ai", APIKey: key}
	}
	if socket := os.Getenv("BODHA_RUNNER_SOCKET"); socket != "" {
		client, err := runnerclient.New(socket)
		if err != nil {
			log.Fatal("invalid runner socket")
		}
		s.Terminal = client
		s.Workspace = client
		s.Assessment = client
	}
	addr := "127.0.0.1:8080"
	if port := os.Getenv("PORT"); port != "" {
		number, err := strconv.Atoi(port)
		if !secure || err != nil || number < 1 || number > 65535 {
			log.Fatal("PORT requires a valid production port and HTTPS origin")
		}
		addr = net.JoinHostPort("0.0.0.0", port)
	}
	server := &http.Server{Addr: addr, Handler: s.Router(), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
