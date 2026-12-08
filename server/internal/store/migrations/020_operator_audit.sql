-- Offline administrator recovery has no HTTP session or API token actor.
ALTER TABLE audit_events DROP CONSTRAINT audit_events_auth_method_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_auth_method_check
    CHECK (auth_method IN ('session', 'api_token', 'operator'));
