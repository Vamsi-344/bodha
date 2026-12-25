CREATE TABLE users (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), email text NOT NULL UNIQUE,
 password_hash text NOT NULL, preferred_language text NOT NULL DEFAULT 'en-IN',
 created_at timestamptz NOT NULL DEFAULT now(), disabled_at timestamptz
);
CREATE TABLE invitations (
 token_hash bytea PRIMARY KEY, expires_at timestamptz NOT NULL, consumed_at timestamptz
);
CREATE TABLE sessions (
 token_hash bytea PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 csrf_hash bytea NOT NULL, expires_at timestamptz NOT NULL, revoked_at timestamptz
);
CREATE INDEX sessions_user_expiry ON sessions(user_id, expires_at);
CREATE TABLE learning_paths (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 domain text NOT NULL CHECK (domain IN ('dsa','go')), goal text NOT NULL,
 level text NOT NULL CHECK (level IN ('beginner','intermediate')),
 minutes_per_day integer NOT NULL CHECK (minutes_per_day BETWEEN 5 AND 240),
 language text NOT NULL CHECK (language IN ('en-IN','te-IN','hi-IN')),
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), UNIQUE(id,user_id)
);
CREATE INDEX learning_paths_owner ON learning_paths(user_id, updated_at DESC);
CREATE TABLE path_items (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), path_id uuid NOT NULL REFERENCES learning_paths(id) ON DELETE CASCADE,
 challenge_slug text NOT NULL, challenge_version integer NOT NULL CHECK (challenge_version > 0), position integer NOT NULL,
 UNIQUE(path_id, position), UNIQUE(path_id, challenge_slug, challenge_version)
);
CREATE TABLE diagnostic_answers (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), path_id uuid NOT NULL REFERENCES learning_paths(id) ON DELETE CASCADE,
 question_id text NOT NULL, answer text NOT NULL, correct boolean NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), UNIQUE(path_id, question_id)
);
