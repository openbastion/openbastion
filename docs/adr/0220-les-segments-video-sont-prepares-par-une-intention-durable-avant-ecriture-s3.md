# ADR-0220 — Les segments vidéo sont préparés par une intention durable avant écriture S3

**Statut** `Accepté` · 21 décembre 2026 · décision du propriétaire du projet

## Contexte

ADR-0219 impose le stockage S3 versionné avec rétention `COMPLIANCE`. Le Video Recorder écrit aujourd'hui le ciphertext dans S3, puis ajoute la référence `ObjectKey` / `VersionId` dans PostgreSQL avec le manifeste et son checkpoint outbox.

Un test d'intégration réel a maintenant tué un sous-processus par `SIGKILL` après le PUT S3, mais avant l'append PostgreSQL. L'objet reste lisible et l'inventaire le détecte ; aucune donnée de référence ne permet toutefois de le rattacher automatiquement à la session et à la séquence. Le scanner est volontairement en lecture seule. La reprise reste manuelle et l'appelant doit réémettre le segment.

L'objectif de cette décision est de rendre récupérable cette fenêtre de crash, sans stocker de plaintext ou de ciphertext dans PostgreSQL, sans autoriser la suppression d'une version Compliance et sans introduire de fallback vers la dernière version S3.

## Décision

1. **Créer une intention durable avant tout PUT S3.** Après validation, sérialisation et chiffrement du segment, le Recorder calcule le SHA-256 du ciphertext, génère une clé d'objet aléatoire et insère une ligne `pending` dans `video_recording_segment_intents`. La transaction vérifie que l'enregistrement est `incomplete`, que la séquence attendue est la suivante et qu'aucune autre intention active ne réserve cette séquence.

2. **L'intention ne contient aucun contenu de session.** Elle conserve uniquement `intent_id`, `session_id`, `first_sequence`, `last_sequence`, `object_key`, `ciphertext_sha256`, `status`, `created_at`, les compteurs/backoff et les champs de lease du récupérateur. Ni plaintext, ni ciphertext, ni DEK ne sont ajoutés à cette table. Le `session_id` n'est pas ajouté aux métadonnées S3 ni au nom de l'objet.

3. **La finalisation SQL est atomique.** Après le PUT et l'obtention du `VersionId`, une transaction vérifie l'intention et son digest, insère `video_recording_segments`, ajoute l'entrée de manifeste et le checkpoint outbox, met à jour la tête du manifeste, puis marque l'intention `completed`. Ces changements sont validés dans un seul commit PostgreSQL. Une ligne de segment créée par ce nouveau chemin porte le `write_intent_id` correspondant ; les lignes historiques restent explicitement legacy.

4. **Le récupérateur est idempotent et multi-réplicas.** Un worker périodique réclame un lot borné d'intentions `pending` au moyen d'un lease PostgreSQL avec expiration et backoff. Il ne maintient aucune transaction ouverte pendant les appels S3. Les autres réplicas ignorent les intentions dont le lease est valide. Un lease expiré peut être repris.

5. **La récupération exige une preuve exacte.** Pour chaque intention, le worker liste les versions de sa clé exacte, lit chaque version par son `VersionId`, calcule SHA-256 sur le ciphertext et ne finalise que si le digest correspond exactement à celui persisté avant le PUT. Si plusieurs versions correspondent, il choisit de manière déterministe une version ; les autres restent des versions non référencées et sont visibles par l'inventaire. Aucun `Get` sans `VersionId` n'est permis.

6. **L'absence d'objet et l'incohérence sont différentes.** Si aucune version n'existe, l'intention reste `pending` pendant une période de grâce configurable et bornée afin de tolérer la visibilité retardée ou une opération S3 en cours. Après cette période, elle passe à `abandoned`, sans suppression S3 ; une nouvelle soumission peut alors créer une nouvelle intention. Si une ou plusieurs versions existent mais qu'aucune ne correspond au digest attendu, l'intention passe à `integrity_failed`, déclenche une alerte et bloque la séquence. Une erreur S3, PostgreSQL ou de lecture ne fait jamais abandonner l'intention : elle reste récupérable avec backoff.

7. **Les courses entre le Recorder et le récupérateur sont résolues par PostgreSQL.** Si l'append normal et le worker tentent de finaliser la même intention, une seule transaction peut la faire passer de `pending` à `completed`. L'autre relit l'état final et n'accepte le résultat que si `ObjectKey`, `VersionId`, séquences et SHA-256 correspondent exactement. Une version différente provoque `ErrIntegrity` ou `ErrConflict`.

8. **Les checkpoints externes restent obligatoires.** La transaction de finalisation crée le checkpoint outbox existant. Le récupérateur utilise le même mécanisme de livraison et ne considère pas l'écriture comme intégralement confirmée tant que le checkpoint externe n'a pas été acquitté. Les événements `prepared`, `recovered`, `abandoned` et `integrity_failed` sont émis vers l'Audit Service avec l'identité mTLS du Video Recorder ; un échec d'audit est visible et ne doit jamais être converti en succès silencieux.

9. **Aucune purge n'est ajoutée.** Le worker ne supprime ni objet, ni version, ni delete marker et ne modifie aucune rétention. Les objets associés à une intention `abandoned` ou `integrity_failed` restent soumis à Object Lock et continuent d'apparaître dans l'inventaire. Leur traitement reste une procédure distincte, approuvée et auditée.

10. **Le retry de l'appelant est borné par l'intention active.** Une séquence qui possède déjà une intention `pending` ne reçoit pas une deuxième clé S3 ; l'appelant obtient une erreur transitoire et réessaie après la récupération ou l'abandon. Une intention `completed` renvoie le résultat exact déjà persisté. Une intention `integrity_failed` bloque la séquence et nécessite une intervention.

## Contrat de reprise

| Fenêtre de crash | État durable | Action au redémarrage |
|---|---|---|
| Avant commit de l'intention | Aucune intention, aucun PUT | Le client peut réémettre normalement. |
| Après commit de l'intention, avant PUT | Intention `pending`, aucune version | Attendre la grâce ; ensuite `abandoned`, sans suppression. Le client peut réémettre. |
| Après PUT, avant réponse S3 | Intention `pending`, version éventuellement créée | Lister les versions de la clé et rechercher le digest exact ; finaliser si trouvé. |
| Après réponse S3, avant commit segment/manifeste | Intention `pending`, `VersionId` retrouvé par listing | Lire la version exacte, vérifier SHA-256 et finaliser atomiquement. |
| Pendant le commit PostgreSQL | Résultat ambigu | Relire l'intention et le segment ; accepter uniquement l'état exact et complet. |
| Après commit PostgreSQL, avant checkpoint externe | Intention `completed`, checkpoint outbox `pending` | Le dispatcher existant livre le checkpoint ; aucun nouvel objet n'est créé. |

## Vérifications obligatoires

- Migration PostgreSQL 16 : unicité de l'intention active par session/séquence, contraintes d'état et transition atomique `pending` → `completed` / `abandoned` / `integrity_failed`.
- Tests unitaires de toutes les transitions, des retries, des leases expirés, des courses entre deux réplicas et des erreurs partielles.
- Test réel PostgreSQL 16 + SeaweedFS 4.56 avec `SIGKILL` après PUT : le nouveau processus doit finaliser le segment, préserver le `VersionId`, reconstruire le manifeste et livrer le checkpoint externe.
- Crash avant PUT : aucune version n'est créée, l'intention expire proprement et une nouvelle soumission devient possible.
- Version S3 au mauvais digest : l'intention passe à `integrity_failed`, aucun segment n'est inséré et aucun fallback n'est tenté.
- PUT ambigu et plusieurs versions : seule une version dont le ciphertext correspond exactement au digest de l'intention peut être référencée.
- Deux workers concurrents et un Recorder encore actif : une seule finalisation gagne ; aucune référence SQL ne peut être déplacée vers une autre version.
- Vérifier que les identités S3 existantes suffisent (`List`, `Read` et `Write` du Recorder), sans droit de bypass ou de modification Object Lock.
- Vérifier qu'aucun chemin de récupération ne supprime une version ou ne raccourcit sa rétention.

## Conséquences

- (+) Une version créée avant un crash peut être rattachée à sa session et à sa séquence sans stocker le contenu dans PostgreSQL.
- (+) Le couple `ObjectKey` / `VersionId`, le digest, le manifeste et le checkpoint restent cohérents par transaction.
- (+) Les réplicas peuvent récupérer les intentions avec leases et transitions conditionnelles.
- (−) Une intention sans objet ne peut pas reconstruire le segment perdu : après grâce, le client doit réémettre le contenu.
- (−) Les intentions et le worker ajoutent une migration, des états opérationnels, des métriques et une charge de lecture S3.
- (−) Une version de digest incorrecte bloque la séquence et nécessite une intervention ; le système privilégie la preuve à la disponibilité.
- (−) Cette décision ne couvre pas la restauration d'un backup PostgreSQL et d'un bucket S3 dans une autre instance ; ADR-0219 conserve cette exigence séparée.

## Alternatives envisagées

- **Stocker le ciphertext dans PostgreSQL comme staging** : écarté pour éviter de dupliquer les blobs vidéo dans la base transactionnelle et d'élargir la surface de données.
- **Mettre le `session_id` et la séquence en métadonnées S3** : écarté pour ne pas exposer ces identifiants dans le plan de stockage et parce que cela ne prouve pas l'intégrité du ciphertext.
- **Rattacher la dernière version de la clé sans vérifier son digest** : écarté ; un overwrite ou une version concurrente pourrait être acceptée à tort.
- **Supprimer automatiquement les objets non référencés** : écarté ; Object Lock Compliance et la politique d'absence de purge du Video Recorder l'interdisent.

## État d'implémentation — 21 décembre 2026

Le premier incrément d'implémentation est présent sur `feat/recording-worm-retention` :

- migrations `006_video_recording_segment_intents.sql` et `007_video_recording_intent_audit_outbox.sql` ;
- intention PostgreSQL créée avant le PUT S3, finalisation atomique du segment, du manifeste, du checkpoint outbox et de l'intention ;
- inventaire des versions de la clé exacte, lecture par `VersionId`, comparaison SHA-256 et worker périodique avec leases ;
- événements d'audit durables `prepared`, `recovered`, `abandoned` et `integrity_failed`, livrés en at-least-once ;
- test de crash SIGKILL étendu pour vérifier la récupération automatique, la référence exacte du segment, le manifeste et la livraison de l'événement d'audit après redémarrage.

Vérifications exécutées sur LT209227 : tests du module Video Recorder (`go test ./...`), tests sous race detector (`go test -race ./...`), `go vet ./...`, compilation de l'ensemble des binaires Go par le stage `build` du Dockerfile, tests PostgreSQL 16 des packages `internal/infrastructure` et `internal/application`, et `git diff --check` : réussis. Les tests PostgreSQL couvrent également le cycle de vie de l'outbox, les leases expirés/repris, le rejet d'un ancien propriétaire, l'abandon autorisant une nouvelle soumission, le choix déterministe d'une version au digest exact et les erreurs temporaires d'inventaire.

Un harnais jetable `deploy/docker-compose/test-video-recorder-worm.sh` démarre désormais SeaweedFS 4.56 avec deux identités séparées, crée un bucket Object Lock isolé, exécute les tests WORM et le crash/recovery SIGKILL, puis détruit le conteneur et ses données temporaires. Le job `PostgreSQL 16 + SeaweedFS 4.56 WORM recovery` l'exécute dans le workflow PostgreSQL et est inclus dans son gate requis.

**Validation d'intégration encore requise avant clôture :** obtenir un résultat vert du nouveau job CI pour le test WORM réel et le test SIGKILL étendu. Le harnais a été syntaxiquement vérifié mais n'a pas encore été exécuté sur LT209227 ; la restauration coordonnée PostgreSQL/S3 reste également hors du périmètre de cet ADR.
