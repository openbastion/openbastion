-- ADR-0193 : un break-glass accordé doit une revue, faite par une troisième personne. La dette est
-- écrite par l'octroi même (approbation, ou création sans approbation), jamais effacée ; la revue,
-- une seule fois. Les quatre colonnes sont sous le MAC de la ligne (ADR-0116), en fin facultative
-- de la forme canonique : une ligne sans dette se vérifie comme avant, aucune n'est réécrite.
-- Additive et idempotente : la rejouer ne fait rien.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS breakglass_review_owed BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS reviewed_by TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS reviewed_at TIMESTAMPTZ;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS review_outcome TEXT NOT NULL DEFAULT '';

-- Les revues dues : peu de lignes, lues par la file des relecteurs.
CREATE INDEX IF NOT EXISTS sessions_breakglass_review_due_idx ON sessions (id)
  WHERE breakglass_review_owed AND reviewed_at IS NULL;
