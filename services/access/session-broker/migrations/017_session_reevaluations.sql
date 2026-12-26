-- ADR-0223 : une session ouverte est réévaluée. Une ligne par session active : la prochaine échéance
-- de sa réévaluation, le bail de la réplique qui la fait, et le premier échec d'une question restée
-- sans réponse, d'où part le délai de grâce. À part de `sessions`, pour qu'un passage ne crée pas une
-- révision attestée (ADR-0116) ; rien ici n'accorde un droit.
--
-- Quand la réévaluation a coupé la session, la ligne porte la dette de son événement d'audit
-- (audit_due_at), écrite dans la transaction de la fin et effacée quand l'Audit Service l'a accepté.
-- alert_due_at est la même dette pour l'alerte d'une panne. Additive et idempotente.
CREATE TABLE IF NOT EXISTS session_reevaluations (
    session_id      TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    due_at          TIMESTAMPTZ NOT NULL,
    lease_until     TIMESTAMPTZ,
    first_failed_at TIMESTAMPTZ,
    alert_due_at    TIMESTAMPTZ,
    end_reason      TEXT NOT NULL DEFAULT '' CHECK (end_reason IN ('', 'access_revoked', 'reevaluation_unavailable')),
    end_cause       TEXT NOT NULL DEFAULT '',
    audit_due_at    TIMESTAMPTZ
);

-- Le balayage lit les échéances ; les dettes sont peu nombreuses et relues à chaque passage.
CREATE INDEX IF NOT EXISTS session_reevaluations_due_idx ON session_reevaluations (due_at);
CREATE INDEX IF NOT EXISTS session_reevaluations_audit_idx ON session_reevaluations (audit_due_at) WHERE audit_due_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS session_reevaluations_alert_idx ON session_reevaluations (alert_due_at) WHERE alert_due_at IS NOT NULL;
