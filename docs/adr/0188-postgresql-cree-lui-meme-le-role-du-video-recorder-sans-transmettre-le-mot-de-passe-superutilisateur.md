# ADR-0188 — PostgreSQL crée lui-même le rôle du Video Recorder ; le mot de passe superutilisateur ne quitte pas son conteneur

**Statut** `Accepté` · 10 décembre 2026 · referme une limite de `docs/security/known-limitations.md`. Mis en œuvre dans la même PR. Accepté par Bony Kiss le 10 décembre 2026 (« Oui, ADR-0188 accepté »), choix fail-closed compris.

**Contexte** — Le profil Compose `recording` peut s'ajouter à une installation plus ancienne. Le volume PostgreSQL existe alors déjà, et le script d'initialisation de l'image ne repasse plus. Pour créer le rôle et la base du Video Recorder, un job ponctuel, `video-recorder-db-init`, recevait `PG_SUPERUSER_PASSWORD` et se connectait en TCP comme superutilisateur.

La limite écrite était la suivante : un job compromis pendant cette étape agirait en superutilisateur PostgreSQL. Le mot de passe sortait aussi du seul conteneur qui en a besoin, pour un conteneur de plus, sur le réseau interne.

**Décision**

1. **L'entrée du conteneur PostgreSQL** devient `deploy/docker-compose/postgres-start.sh`.
   - Elle lance l'entrée d'origine de l'image (`docker-entrypoint.sh postgres`), en arrière-plan, et lui transmet `SIGTERM`.
   - Elle attend que le serveur définitif écoute en TCP, c'est-à-dire après les scripts du premier démarrage. Elle attend au plus dix minutes.
   - Si `PG_PASSWORD_VIDEO_RECORDER` est donné, elle crée ou met à jour le rôle et la base du Video Recorder par la socket locale : mot de passe à jour, propriétaire `video_recorder`, `REVOKE ALL … FROM PUBLIC`. Le SQL est celui de l'ancien job.
2. **Fail-closed** : le contrôle de santé exige un témoin, `/var/run/postgresql/openbastion-roles-ready`, que l'entrée n'écrit qu'après ces étapes. Une base `video_recorder` détenue par un autre rôle, ou toute erreur, laisse PostgreSQL **non sain**. La pile attend alors, comme le Recorder attendait le job.
3. **Le job `video-recorder-db-init` est retiré**, avec son script. Le Video Recorder dépend de `postgres` sain. Aucun autre service ne reçoit `PG_SUPERUSER_PASSWORD`.
4. **Base44** crée déjà ce rôle à l'initialisation de son volume de développement, sans job : il ne change pas.

**Conséquences**

- (+) Mesuré sur PostgreSQL 16, avec la même enveloppe et une émulation de l'entrée de l'image (`initdb`, puis `exec` vers `postgres`, comme `gosu`) :
  - premier démarrage : le rôle et la base sont créés, et le Recorder s'y connecte ;
  - redémarrage avec un autre mot de passe : le nouveau passe, l'ancien est refusé ;
  - `SIGTERM` arrête le serveur sans arrêt anormal ;
  - sans identifiants d'enregistrement, PostgreSQL est sain sans rôle créé ;
  - une base usurpée (`ALTER DATABASE video_recorder OWNER TO intruder`) laisse le serveur répondre, mais **sans témoin** : non sain ;
  - un serveur qui s'arrête avant d'être prêt arrête l'entrée.
- (+) `TestComposeRecordingDatabaseUpgradeOnExistingVolume`, sur Docker réel en CI :
  - aucun service, hormis `postgres` (`POSTGRES_PASSWORD`), ne reçoit le mot de passe superutilisateur ;
  - le job n'est plus déclaré ;
  - relancer `postgres` avec les identifiants d'enregistrement crée le rôle et la base, détenue par `video_recorder`.
- (−) **Non joué ici** : l'image réelle et la pile Compose (Docker absent du sandbox). Seule la CI les joue.
- (−) Une erreur sur le rôle du Recorder rend toute la pile indisponible, et pas seulement l'enregistrement. C'est plus strict qu'avant, où seul le Recorder attendait. Choix renversable : « enregistrer ou refuser », et le cas ne se produit que sur une base altérée ou une erreur de PostgreSQL.
- (−) L'entrée devient le processus 1 du conteneur PostgreSQL ; `postgres` est son fils et reçoit le signal par elle.

**Alternatives envisagées**

- **Garder le job, avec un rôle de création limité (`CREATEROLE`, `CREATEDB`)** : un mot de passe de plus, et `CREATEROLE` reste large ; écarté.
- **Un script `docker-entrypoint-initdb.d`** : il ne s'exécute que sur un volume vide, ce qui exclut justement le cas de la mise à jour ; écarté.
- **Faire créer sa base par le Video Recorder** : il lui faudrait des droits de création ; écarté.
