-- ADR-0161 § 2 : les sessions d'un demandeur, les plus récentes d'abord (GET /me/sessions), lues
-- par (requested_by, created_at DESC, id DESC) sans trier tout son historique.
-- Un index seulement : aucune ligne n'est réécrite, et le rejouer ne fait rien.
CREATE INDEX IF NOT EXISTS sessions_requester_created_idx ON sessions (requested_by, created_at DESC, id DESC);
