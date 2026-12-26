ALTER TABLE lab_requests ADD CONSTRAINT lab_requests_session_owner_fk
 FOREIGN KEY(lab_session_id,user_id) REFERENCES lab_sessions(id,user_id) ON DELETE CASCADE;
