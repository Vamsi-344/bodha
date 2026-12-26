CREATE TABLE lab_sessions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 path_id uuid NOT NULL, challenge_slug text NOT NULL, challenge_version integer NOT NULL,
 template_slug text NOT NULL CHECK (template_slug = 'python-dsa'), template_version integer NOT NULL CHECK (template_version = 1),
 state text NOT NULL CHECK (state IN ('QUEUED','PROVISIONING','READY','RESETTING','STOPPING','STOPPED','EXPIRED','FAILED')),
 generation integer NOT NULL DEFAULT 1 CHECK (generation > 0), runtime_ref text,
 expires_at timestamptz NOT NULL, last_active_at timestamptz NOT NULL DEFAULT now(),
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(), error_code text,
 FOREIGN KEY (path_id,user_id) REFERENCES learning_paths(id,user_id),
 FOREIGN KEY (path_id,challenge_slug,challenge_version) REFERENCES path_items(path_id,challenge_slug,challenge_version)
);
CREATE UNIQUE INDEX lab_one_active_per_user ON lab_sessions(user_id) WHERE state IN ('QUEUED','PROVISIONING','READY','RESETTING','STOPPING');
CREATE INDEX lab_expiry ON lab_sessions(expires_at) WHERE state IN ('QUEUED','PROVISIONING','READY','RESETTING','STOPPING');
CREATE TABLE lab_jobs (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), lab_session_id uuid NOT NULL REFERENCES lab_sessions(id) ON DELETE CASCADE,
 generation integer NOT NULL CHECK (generation > 0), action text NOT NULL CHECK (action IN ('PROVISION','RESET','STOP')),
 state text NOT NULL DEFAULT 'PENDING' CHECK (state IN ('PENDING','LEASED','DONE','CANCELED')),
 attempt_count integer NOT NULL DEFAULT 0, run_after timestamptz NOT NULL DEFAULT now(), lease_until timestamptz,
 lease_token uuid, created_at timestamptz NOT NULL DEFAULT now(), UNIQUE(lab_session_id,generation,action)
);
CREATE INDEX lab_jobs_ready ON lab_jobs(state,run_after);
CREATE TABLE lab_requests (
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, request_key uuid NOT NULL,
 request_hash bytea NOT NULL, lab_session_id uuid NOT NULL REFERENCES lab_sessions(id) ON DELETE CASCADE,
 PRIMARY KEY(user_id,request_key)
);
