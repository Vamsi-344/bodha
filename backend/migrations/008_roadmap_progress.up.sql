ALTER TABLE learning_paths DROP CONSTRAINT learning_paths_domain_check;
ALTER TABLE learning_paths ADD CONSTRAINT learning_paths_domain_check CHECK (domain IN ('dsa','go','k8s'));
ALTER TABLE path_items ADD COLUMN read_at timestamptz;
ALTER TABLE path_items ADD COLUMN practice_at timestamptz;
