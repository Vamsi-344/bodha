CREATE TABLE catalog_versions (
 kind text NOT NULL CHECK (kind = 'challenge'), slug text NOT NULL, version integer NOT NULL CHECK (version > 0),
 document jsonb NOT NULL, sha256 text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (kind, slug, version)
);
ALTER TABLE path_items ADD COLUMN challenge_kind text NOT NULL DEFAULT 'challenge' CHECK (challenge_kind = 'challenge');
ALTER TABLE path_items ADD CONSTRAINT path_items_catalog_version_fk
 FOREIGN KEY (challenge_kind, challenge_slug, challenge_version)
 REFERENCES catalog_versions(kind, slug, version) NOT VALID;
