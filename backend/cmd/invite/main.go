package main

import (
	"bodha/backend/internal/auth"
	"context"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"log"
	"os"
)

func main() {
	if os.Getenv("DATABASE_URL") == "" {
		log.Fatal("DATABASE_URL required")
	}
	ctx := context.Background()
	db, e := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if e != nil {
		log.Fatal(e)
	}
	defer db.Close()
	token, e := auth.Token()
	if e != nil {
		log.Fatal(e)
	}
	_, e = db.Exec(ctx, "INSERT INTO invitations(token_hash,expires_at) VALUES($1,now()+interval '24 hours')", auth.HashToken(token))
	if e != nil {
		log.Fatal(e)
	}
	fmt.Println(token)
}
