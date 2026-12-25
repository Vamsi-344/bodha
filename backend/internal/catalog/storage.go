package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Sync persists immutable versions, rejecting changes to an existing version.
func Sync(ctx context.Context, db *pgxpool.Pool, c Catalog) error {
	if err := c.Validate(); err != nil {
		return err
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, ch := range c.Challenges {
		raw, err := json.Marshal(ch)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		hash := hex.EncodeToString(sum[:])
		_, err = tx.Exec(ctx, "INSERT INTO catalog_versions(kind,slug,version,document,sha256) VALUES('challenge',$1,$2,$3,$4) ON CONFLICT DO NOTHING", ch.ID, ch.Version, raw, hash)
		if err != nil {
			return err
		}
		var stored string
		var sameDocument bool
		if err = tx.QueryRow(ctx, "SELECT sha256, document=$3::jsonb FROM catalog_versions WHERE kind='challenge' AND slug=$1 AND version=$2", ch.ID, ch.Version, raw).Scan(&stored, &sameDocument); err != nil {
			return err
		}
		if stored != hash || !sameDocument {
			return fmt.Errorf("catalog version %s@%d changed; create a new version", ch.ID, ch.Version)
		}
	}
	if _, err = tx.Exec(ctx, "ALTER TABLE path_items VALIDATE CONSTRAINT path_items_catalog_version_fk"); err != nil {
		return fmt.Errorf("path references an unavailable catalog version: %w", err)
	}
	return tx.Commit(ctx)
}
