-- ADR-0193 §7 : une revue de break-glass en retard se voit. Le balayage du Broker réclame l'alerte
-- d'une session (breakglass_review_overdue_at), l'écrit au journal, puis le note
-- (breakglass_review_overdue_audited) : une fois par session, quelle que soit la réplique. Ces deux
-- colonnes sont la comptabilité de l'alerte, comme expiry_audited (ADR-0034) : elles n'accordent
-- rien et ne sont pas sous le MAC. La dette, elle, l'est (010).
-- Additive et idempotente : la rejouer ne fait rien.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS breakglass_review_overdue_at TIMESTAMPTZ;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS breakglass_review_overdue_audited BOOLEAN NOT NULL DEFAULT FALSE;

-- Les alertes réclamées et pas encore écrites : peu de lignes, relues par chaque balayage.
CREATE INDEX IF NOT EXISTS sessions_breakglass_review_overdue_unaudited_idx
  ON sessions (breakglass_review_overdue_at, id)
  WHERE breakglass_review_overdue_at IS NOT NULL AND NOT breakglass_review_overdue_audited;
