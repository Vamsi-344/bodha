CREATE TABLE mentor_daily_usage (
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 usage_day date NOT NULL,
 requests integer NOT NULL CHECK (requests > 0),
 PRIMARY KEY (user_id, usage_day)
);
CREATE TABLE mentor_global_usage (
 usage_day date PRIMARY KEY,
 requests integer NOT NULL CHECK (requests > 0)
);
