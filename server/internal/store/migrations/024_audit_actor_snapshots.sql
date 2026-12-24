-- Actor IDs are historical snapshots. Deleting an actor must never update an audit event.
ALTER TABLE audit_events
    DROP CONSTRAINT audit_events_actor_user_id_fkey,
    DROP CONSTRAINT audit_events_actor_token_id_fkey;
