ALTER TABLE learning_paths DROP CONSTRAINT learning_paths_domain_check;
ALTER TABLE learning_paths ADD CONSTRAINT learning_paths_domain_check CHECK (domain IN ('dsa','go'));
ALTER TABLE path_items DROP COLUMN read_at;
ALTER TABLE path_items DROP COLUMN practice_at;
