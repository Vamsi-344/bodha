ALTER TABLE IF EXISTS path_items DROP CONSTRAINT IF EXISTS path_items_catalog_version_fk;
ALTER TABLE IF EXISTS path_items DROP COLUMN IF EXISTS challenge_kind;
DROP TABLE IF EXISTS catalog_versions;
