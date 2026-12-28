CREATE TABLE validation_attempts (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 lab_session_id uuid NOT NULL,
 user_id uuid NOT NULL,
 generation integer NOT NULL CHECK (generation > 0),
 workspace_revision text NOT NULL CHECK (workspace_revision ~ '^[0-9a-f]{64}$'),
 status text NOT NULL CHECK (status IN ('passed','failed')),
 results jsonb NOT NULL,
 recommendation text NOT NULL,
 finished_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 FOREIGN KEY (lab_session_id,user_id) REFERENCES lab_sessions(id,user_id) ON DELETE CASCADE,
 UNIQUE (lab_session_id,generation,workspace_revision)
);
CREATE INDEX validation_attempts_owner ON validation_attempts(user_id,finished_at DESC);

CREATE TABLE mastery_evidence (
 attempt_id uuid NOT NULL REFERENCES validation_attempts(id) ON DELETE CASCADE,
 objective_id text NOT NULL,
 outcome boolean NOT NULL,
 PRIMARY KEY (attempt_id,objective_id)
);
