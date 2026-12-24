# Validation d'une restauration vidéo PostgreSQL + S3

La matrice de décision et les critères de clôture sont définis dans [video-recording-restore-validation.md](video-recording-restore-validation.md). Le préflight statique associé vérifie uniquement la préparation locale ; il ne constitue jamais une preuve de restauration.

Ce runbook applique ADR-0219, ADR-0220 et ADR-0221. Il complète `backup-restore.md` et `disaster-recovery.md`.

## Invariants

- Restaurer PostgreSQL (snapshot + WAL) et le bucket S3 dans une instance isolée, sans exposer les sessions aux utilisateurs ou aux proxys.
- Préserver les VersionId S3, Object Lock Compliance et les versions de schéma.
- Conserver le manifeste signé, la clé publique, les checkpoints, les ancres et les références KMS/Transit hors des deux systèmes restaurés.
- L'identité SQL du validateur est SELECT-only ; l'identité S3 est read-only.
- Ne jamais substituer une version S3 plus récente à celle référencée dans PostgreSQL.

## Séquence opératoire

1. Déclarer le sinistre et qualifier la confiance du site source selon le §4 de `disaster-recovery.md`. En cas de doute, traiter le site comme compromis.
2. Capturer les identifiants immuables du snapshot PostgreSQL, les bornes WAL/LSN, l'identifiant du backup S3 et le point de réplication.
3. Vérifier la signature Ed25519 du manifeste avec la clé publique obtenue indépendamment. Refuser les champs manquants, les doublons `(ObjectKey, VersionId)` et les digests qui ne sont pas des SHA-256 hexadécimaux.
4. Restaurer les données dans l'environnement isolé et monter le bucket en lecture seule. Ne pas ouvrir les routes Gateway, Broker, Proxy ou User Portal.
5. Pour chaque entrée du manifeste, comparer la référence SQL et lire la version S3 exacte. Recalculer SHA-256 sur le ciphertext, jamais sur une version implicite ou le contenu déchiffré.
6. Rapprocher les intentions ADR-0220. Si la réplication n'a pas encore livré la version attendue, garder le point en attente et relancer le contrôle après convergence ; ne pas passer l'intention à `abandoned`.
7. Vérifier les checkpoints de manifeste vidéo, les ancres externes et la chaîne d'audit. Pour chaque DEK enveloppé de PostgreSQL, extraire la version immuable vault:vN, la rapprocher du couple (key_id, version) du manifeste, vérifier que Transit conserve cette version puis effectuer un déchiffrement de contrôle avec l'AAD original openbastion/video-dek/v1|.... Le DEK doit faire exactement 32 octets ; il reste uniquement en mémoire et est remis à zéro au mieux avant le retour. Ni le ciphertext du DEK ni son plaintext ne figurent dans le rapport.
8. Produire et signer un rapport de validation. Toute anomalie maintient le replay de l'enregistrement concerné fermé. Une anomalie de chaîne d'audit globale maintient le plan de contrôle fermé.
9. Faire approuver la réouverture par le responsable sécurité et l'exploitant après revue du rapport et de la qualification du site.

## Exécution du validateur

Le binaire Video Recorder expose la commande opérateur suivante :

```sh
video-recorder validate-restore \
  --manifest /restore/manifest.json \
  --manifest-public-key-file /restore/manifest.pub.hex \
  --report-private-key-file /restore/report-signing.key.hex
```

La commande ne démarre pas le serveur. Elle ouvre une connexion dédiée via `RESTORE_DATABASE_URL` sans exécuter de migration ; le rôle PostgreSQL est contrôlé et doit être non privilégié, sans droits DDL ni droits INSERT/UPDATE/DELETE/TRUNCATE sur les tables concernées. Les transactions sont placées en lecture seule. La fonction `pg_control_system()` est exécutable par tout rôle sur PostgreSQL 16 : `SELECT` sur `video_recordings`, `video_recording_segments`, `video_recording_segment_intents` et `schema_migrations` suffit, sans `pg_monitor` (constaté par l'exercice de laboratoire). N'accorder un droit de lecture système que si l'installation a retiré ce droit par défaut.

L'accès S3 utilise exclusivement `S3_RESTORE_ACCESS_KEY` et `S3_RESTORE_SECRET_KEY`, via un adaptateur localement read-only. La policy doit autoriser uniquement les lectures nécessaires : `ListBucketVersions`, `GetObject`, `GetObjectVersion`, `GetBucketVersioning` et `GetBucketObjectLockConfiguration`. Aucun credential d'écriture du Video Recorder ou du provisionneur ne doit être réutilisé.

Les coordonnées suivantes doivent provenir du catalogue de sauvegarde indépendant et correspondre exactement au manifeste signé :

- `RESTORE_POSTGRES_BACKUP_ID`, `RESTORE_POSTGRES_SYSTEM_ID`, `RESTORE_POSTGRES_WAL_START`, `RESTORE_POSTGRES_WAL_END`, `RESTORE_POSTGRES_SCHEMA_VERSION` ;
- `RESTORE_OBJECT_PROVIDER`, `RESTORE_OBJECT_BUCKET`, `RESTORE_OBJECT_BACKUP_ID`, `RESTORE_OBJECT_REPLICATION_POINT`.

Le validateur compare aussi le system identifier PostgreSQL réel, la position WAL restaurée, la version de migration Video Recorder et le bucket configuré aux coordonnées issues du catalogue de sauvegarde indépendant. Il vérifie les checkpoints vidéo avec l'Audit Service par mTLS. Pour Transit, il vérifie les métadonnées de chaque version historique puis déchiffre chaque wrapped_dek avec son AAD de session original ; une simple présence de version dans les métadonnées ne suffit pas. Le manifeste peut contenir plusieurs versions pour un même key_id après rotation : chaque version utilisée doit être référencée distinctement. Les variables `TRANSIT_*`, `AUDIT_URL`, `S3_ENDPOINT`, `S3_BUCKET` et les paramètres TLS correspondants doivent être configurés. La clé privée Ed25519 du rapport doit être un fichier régulier en mode 0600 ou plus restrictif ; sa clé publique de vérification est conservée hors de l'environnement restauré.

Le rapport JSON signé est écrit sur stdout. Sa signature Ed25519 couvre également les identifiants des événements de preuve de déchiffrement émis dans l'Audit Service par mTLS. Chaque événement est signé par l'Audit Service et ne contient que le manifeste, la session, le key_id et la version Transit — jamais le ciphertext ni le DEK. Si l'événement ne peut pas être persisté, la validation échoue en mode fail-closed. PostgreSQL restauré et S3 restent strictement en lecture seule. Un rapport invalide entraîne un code de sortie non nul et ne débloque jamais le replay. Les intentions `pending` sans objet restent en attente pendant la grâce de réplication ; au-delà, elles sont signalées comme absentes, sans passage automatique à `abandoned`. Une intention dont l'objet exact et le digest concordent est signalée `pending_recoverable`, mais le replay reste bloqué jusqu'à une récupération explicite et auditée hors de ce validateur.

**Vérification de la chaîne d'audit :** elle reste une opération réservée à l'identité mTLS `admin-cli` conformément à ADR-0119. Elle doit être exécutée séparément avec `GET /audit/v1/verify-chain` ; le Video Recorder ne reçoit pas cette capacité et le validateur ne prétend pas vérifier les ancres globales.

## Exercice automatisé de restauration croisée indépendante

Le test TestValidateRestoreAgainstIndependentBackupAndReplicationPoint exerce le validateur CLI contre un environnement DR déjà restauré. Il ne crée pas les backups et ne restaure pas lui-même les données : le PostgreSQL cible et le bucket S3 cible doivent avoir été restaurés séparément à partir des identifiants fournis par le catalogue de sauvegarde indépendant. Cette séparation évite de fabriquer les coordonnées attendues à partir de la base ou du bucket que l'on cherche à vérifier.

Préparer un environnement isolé avec :

- RESTORE_DATABASE_URL pointant vers le PostgreSQL restauré, avec un rôle SELECT-only ;
- S3_ENDPOINT, S3_BUCKET et les identifiants S3_RESTORE_* read-only pointant vers le bucket restauré ;
- RESTORE_POSTGRES_* et RESTORE_OBJECT_* renseignés depuis le catalogue de sauvegarde indépendant, pas depuis les systèmes restaurés ;
- TRANSIT_* donnant accès aux versions historiques et AUDIT_URL avec l'identité mTLS video-recorder autorisée à vérifier les checkpoints et à émettre les preuves de déchiffrement ;
- RESTORE_TEST_MANIFEST_FILE et RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE désignant le manifeste indépendant signé et sa clé publique obtenue hors des deux systèmes restaurés ;
- les variables de certificat/clé mTLS et RESTORE_REPORT_SIGNING_KEY_ID.

Lancer ensuite depuis la racine du dépôt :

    RESTORE_CROSS_INTEGRATION=1 \
      go test ./services/recording-audit/video-recorder/cmd/video-recorder \
      -run '^TestValidateRestoreAgainstIndependentBackupAndReplicationPoint$' -count=1 -v

Le test exécute un contrôle positif puis des manifestes négatifs signés par une clé de test : VersionId S3 absent, digest ciphertext divergent, checkpoint Audit absent et version Transit historique indisponible. Chaque rapport doit être signé et vérifié. PostgreSQL et S3 restent en lecture seule ; les seuls événements écrits sont les preuves de déchiffrement dans l'Audit Service indépendant. Sans RESTORE_CROSS_INTEGRATION=1, ce test est ignoré par défaut.

`RESTORE_EVIDENCE_DIR=<chemin absolu, hors des systèmes restaurés>` conserve les cinq rapports signés (`report-*.json`), les quatre manifestes négatifs et les clés publiques de vérification. Aucune clé privée n'y est écrite : celles du rapport et des manifestes négatifs disparaissent avec le test. Sans cette variable, rien n'est conservé. Relire un dossier (signatures, constats attendus) :

    RESTORE_EVIDENCE_DIR=<dossier> go test ./services/recording-audit/video-recorder/internal/restore -run '^TestRestoreEvidence_' -count=1 -v

Un dossier relu ainsi doit aussi contenir `manifest.json`, `manifest.pub.hex` et le cas de l'objet abîmé, que l'exercice ci-dessous écrit.

## Exercice de laboratoire, de l'enregistrement au verdict

`make test-video-restore` (Docker, `python3`, environ 4 minutes) fabrique l'environnement que le test précédent suppose, puis le lance :

1. un vrai Video Recorder enregistre trois sessions, sur PostgreSQL 16 avec archivage du WAL et SeaweedFS sous Object Lock ; Transit change de version de clé entre deux ;
2. PostgreSQL est sauvegardé (`pg_basebackup`, WAL jusqu'à un point de reprise nommé), le stockage objet plus tard, séparément ; le manifeste est signé depuis la source ;
3. le site source est détruit, conteneurs, volumes et réseau ;
4. les deux sauvegardes sont restaurées ailleurs, et l'inventaire de PostgreSQL, des versions S3 et de leurs verrous, et de la clé Transit est pris avant et après la validation ;
5. un cas de plus que l'issue ne demande pas : un bit changé dans un objet d'une copie de la sauvegarde doit bloquer la restauration.

`VIDEO_RESTORE_EVIDENCE_DIR=<dossier absolu et vide>` garde les preuves ; un dossier non vide est refusé. La CI joue l'exercice dans le job `postgres-worm`. Tout tourne sur une machine : c'est le niveau P2+ de la [matrice](video-recording-restore-validation.md), pas la restauration d'un site.

## Codes de constat

| Code | Signification | Décision |
|---|---|---|
| `valid` | Manifeste, SQL, version S3, digest, preuves et clés vérifiés | Éligible à approbation |
| `missing_version` | Version absente ou illisible | Bloquer le replay |
| `digest_mismatch` | Ciphertext différent du digest signé | Bloquer et investiguer |
| `manifest_mismatch` | Désaccord entre manifeste et PostgreSQL | Bloquer et investiguer |
| `checkpoint_missing` | Preuve externe absente | Bloquer |
| `checkpoint_mismatch` | Preuve externe divergente | Bloquer |
| `key_unavailable` | Version KMS/Transit indisponible | Bloquer le replay |
| `legacy_unverified` | Ligne historique sans VersionId | Ne pas certifier WORM |
| `pending_replication` | Intention récente sans version visible | Attendre la réplication, sans mutation |
| `pending_object_missing` | Intention ancienne sans version visible | Bloquer et investiguer |
| `pending_recoverable` | Version unique dont le digest correspond à l’intention | Récupération explicite avant replay |
| `intent_integrity_failed` | Intention déjà marquée en échec d’intégrité | Bloquer et investiguer |

## Interdictions

Aucun `DELETE`, `PutObject`, `CopyObject`, changement Object Lock, legal hold, réduction de rétention, reconstruction SQL, rattachement d'orphelin ou purge ne fait partie de ce runbook. Ces opérations exigent un processus séparé et approuvé.
