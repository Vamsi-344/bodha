package main

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"log"
	"os"
)

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "up" && os.Args[1] != "down") {
		log.Fatal("usage: go run ./cmd/migrate up|down")
	}
	ctx := context.Background()
	db, e := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if e != nil {
		log.Fatal(e)
	}
	defer db.Close()
	sql, e := os.ReadFile("migrations/001_foundation." + os.Args[1] + ".sql")
	if e != nil {
		log.Fatal(e)
	}
	if _, e = db.Exec(ctx, string(sql)); e != nil {
		log.Fatal(e)
	}
	log.Println("migration", os.Args[1], "complete")
}
