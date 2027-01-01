-- ADR-0243, règle 6 : l'empreinte du secret que garde l'onglet qui a commencé la connexion. Le
-- secret lui-même n'arrive qu'au retour. Vide : une connexion commencée sans lien, par un client qui
-- n'est pas une page.
ALTER TABLE oidc_login_attempts ADD COLUMN IF NOT EXISTS browser_challenge TEXT NOT NULL DEFAULT '';
