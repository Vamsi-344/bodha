ALTER TABLE lab_sessions ADD CONSTRAINT lab_sessions_id_owner_unique UNIQUE(id,user_id);
CREATE TABLE terminal_tickets (
 token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash)=32),
 lab_session_id uuid NOT NULL, user_id uuid NOT NULL, generation integer NOT NULL CHECK (generation>0),
 expires_at timestamptz NOT NULL, consumed_at timestamptz,
 FOREIGN KEY (lab_session_id,user_id) REFERENCES lab_sessions(id,user_id) ON DELETE CASCADE
);
CREATE INDEX terminal_tickets_expiry ON terminal_tickets(expires_at);
