-- ADR-0247: which event an emitter's request wrote, committed with the signed event. Never the proof
-- by itself: a request sent again is acknowledged on the signed event, which names the request too.
CREATE TABLE IF NOT EXISTS audit_event_requests (
    emitter TEXT NOT NULL,
    request_id TEXT NOT NULL,
    audit_event_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (emitter, request_id)
);
