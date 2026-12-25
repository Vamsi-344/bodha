package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "up" && os.Args[1] != "down" && os.Args[1] != "baseline") {
		log.Fatal("usage: go run ./cmd/migrate up|down|baseline")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(498327065)"); err != nil {
		log.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		log.Fatal(err)
	}
	var initial bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version='001_foundation')").Scan(&initial); err != nil {
		log.Fatal(err)
	}
	var legacy bool
	if err = tx.QueryRow(ctx, "SELECT to_regclass('public.users') IS NOT NULL").Scan(&legacy); err != nil {
		log.Fatal(err)
	}
	if os.Args[1] == "baseline" {
		if initial || !legacy {
			log.Fatal("baseline requires an existing untracked foundation schema")
		}
		var count int
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM unnest(ARRAY['users','invitations','sessions','learning_paths','path_items','diagnostic_answers']) AS t(name) WHERE to_regclass('public.'||name) IS NOT NULL").Scan(&count); err != nil || count != 6 {
			log.Fatal("foundation tables missing; refusing baseline")
		}
		if _, err = tx.Exec(ctx, "INSERT INTO schema_migrations(version) VALUES('001_foundation')"); err != nil {
			log.Fatal(err)
		}
		if err = tx.Commit(ctx); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Baselined existing foundation schema")
		return
	}
	if legacy && !initial {
		log.Fatal("untracked foundation detected; inspect it, then run migrate baseline")
	}
	files, err := filepath.Glob("migrations/*.up.sql")
	if err != nil {
		log.Fatal(err)
	}
	sort.Strings(files)
	if os.Args[1] == "up" {
		for _, file := range files {
			version := strings.TrimSuffix(filepath.Base(file), ".up.sql")
			var applied bool
			if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)", version).Scan(&applied); err != nil {
				log.Fatal(err)
			}
			if applied {
				continue
			}
			sql, e := os.ReadFile(file)
			if e != nil {
				log.Fatal(e)
			}
			if _, err = tx.Exec(ctx, string(sql)); err != nil {
				log.Fatal(err)
			}
			if _, err = tx.Exec(ctx, "INSERT INTO schema_migrations(version) VALUES($1)", version); err != nil {
				log.Fatal(err)
			}
			fmt.Println("Applied", version)
		}
	} else {
		var version string
		if err = tx.QueryRow(ctx, "SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1").Scan(&version); err != nil {
			log.Fatal("no applied migration to roll back")
		}
		sql, e := os.ReadFile(filepath.Join("migrations", version+".down.sql"))
		if e != nil {
			log.Fatal(e)
		}
		if _, err = tx.Exec(ctx, string(sql)); err != nil {
			log.Fatal(err)
		}
		if _, err = tx.Exec(ctx, "DELETE FROM schema_migrations WHERE version=$1", version); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Rolled back", version)
	}
	if err = tx.Commit(ctx); err != nil {
		log.Fatal(err)
	}
}
