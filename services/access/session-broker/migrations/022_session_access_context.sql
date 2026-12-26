-- ADR-0236 : ce que la Gateway savait de la dernière requête du titulaire (son adresse, et si un second
-- facteur a été donné à sa connexion), pour que l'approbation et le balayage reposent la même question.
-- Gardé seulement quand une politique à conditions a compté, ou pour une session ouverte pour autrui :
-- les autres lignes, et leur métadonnée signée (ADR-0116), ne changent pas.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS access_context_taken BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS source_address TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS second_factor BOOLEAN NOT NULL DEFAULT false;
