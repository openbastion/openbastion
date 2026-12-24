-- What a SIEM must watch in the audit journal it receives (ADR-0227), as PostgreSQL queries to be
-- translated into its own language. Tested by test/integration/siem_rules_test.go. Each one returns
-- a row per problem and nothing otherwise. Guide: docs/administration/siem-export.md.
--
-- They read this table: a line as received, and when the SIEM received it, by its own clock.
--
--   CREATE TABLE openbastion_audit (received_at timestamptz NOT NULL DEFAULT now(), line jsonb NOT NULL);

-- rule: heartbeat_missing
-- One comes every minute, even on a quiet night. Name here each series that is expected: one that
-- never sent anything is then seen too.
SELECT expected.export, max(received_at) AS last_heartbeat
FROM (VALUES ('siem')) AS expected (export)
LEFT JOIN openbastion_audit ON line->>'export' = expected.export AND line->>'kind' = 'heartbeat'
GROUP BY expected.export
HAVING max(received_at) IS NULL OR max(received_at) < now() - interval '5 minutes';

-- rule: line_missing
-- The numbers have no hole, and each line names the hash of the one before.
SELECT export, before + 1 AS first_missing, sequence AS next_received
FROM (
    SELECT export, sequence, previous,
           lag(sequence) OVER series AS before, lag(hash) OVER series AS hash_before
    FROM (
        SELECT line->>'export' AS export, (line->>'sequence')::bigint AS sequence,
               line->>'hash' AS hash, line->>'previousHash' AS previous
        FROM openbastion_audit WHERE line->>'kind' = 'event'
    ) AS events
    WINDOW series AS (PARTITION BY export ORDER BY sequence)
) AS linked
WHERE sequence > before + 1 OR (sequence = before + 1 AND previous IS DISTINCT FROM hash_before);

-- rule: end_missing
-- A heartbeat gives the hash of the last line sent before it: that line must be here.
SELECT DISTINCT beat.line->>'export' AS export, (beat.line->>'lastSequence')::bigint AS sent
FROM openbastion_audit AS beat
WHERE beat.line->>'kind' = 'heartbeat'
  AND beat.received_at > now() - interval '1 day'
  AND (beat.line->>'lastSequence')::bigint > 0
  AND NOT EXISTS (
    SELECT 1 FROM openbastion_audit AS event
    WHERE event.line->>'kind' = 'event'
      AND event.line->>'export' = beat.line->>'export'
      AND event.line->>'hash' = beat.line->>'lastHash');

-- rule: number_reused
-- A line may come twice, always the same. Two lines under one number: the past was rewritten, or
-- the database was restored without a new AUDIT_EXPORT_NAME.
SELECT line->>'export' AS export, (line->>'sequence')::bigint AS sequence, count(DISTINCT line) AS versions
FROM openbastion_audit
WHERE line->>'kind' = 'event'
GROUP BY 1, 2
HAVING count(DISTINCT line) > 1;

-- rule: export_changed
-- The export was opened, sent to another host, stopped or failing: someone must have expected it.
-- A stop or a failure only comes once the export works again; until then, heartbeat_missing speaks.
SELECT DISTINCT line->>'export' AS export, line->>'action' AS action, line->>'at' AS at
FROM openbastion_audit
WHERE line->>'kind' = 'event'
  AND line->>'action' IN ('audit.export_started', 'audit.export_stopped', 'audit.export_failing')
  AND received_at > now() - interval '1 day';
