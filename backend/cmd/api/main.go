package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"bodha/backend/internal/catalog"
	"bodha/backend/internal/httpapi"
	"bodha/backend/internal/runnerclient"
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
	s := httpapi.Server{DB: db, Catalog: cat, Origin: origin, Secure: secure}
	if socket := os.Getenv("BODHA_RUNNER_SOCKET"); socket != "" {
		client, err := runnerclient.New(socket)
		if err != nil {
			log.Fatal("invalid runner socket")
		}
		s.Terminal = client
		s.Workspace = client
	}
	server := &http.Server{Addr: "127.0.0.1:8080", Handler: s.Router(), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
