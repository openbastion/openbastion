# Préflight statique — exercice de restauration ADR-0221

Le script [video-restore-preflight.py](../../scripts/video-restore-preflight.py) contrôle la préparation locale avant l'exercice croisé. Il est volontairement hors ligne : il ne contacte ni PostgreSQL, ni S3, ni Transit, ni Audit Service. Il ne valide pas une signature cryptographique et ne prouve pas l'indépendance des sauvegardes.

## Préparer le fichier de configuration

Créer un fichier privé sur l'hôte d'exploitation, à partir du gestionnaire de secrets ou d'un mécanisme de déploiement approuvé. Ne jamais le placer dans Git ni le transmettre dans le chat.

Le format est strictement constitué de lignes `KEY=value`, sans `export`, substitution shell, commande ou inclusion. Les valeurs sont interprétées littéralement ; le fichier n'est jamais sourcé.

Variables requises :

- `RESTORE_DATABASE_URL` avec `sslmode=verify-ca` ou `sslmode=verify-full` ;
- `S3_ENDPOINT`, `S3_BUCKET`, `S3_RESTORE_ACCESS_KEY`, `S3_RESTORE_SECRET_KEY` ;
- `AUDIT_URL` en HTTPS ;
- `TRANSIT_ADDR`, `TRANSIT_KEY`, `TRANSIT_TOKEN_FILE` ;
- `RESTORE_POSTGRES_BACKUP_ID`, `RESTORE_POSTGRES_SYSTEM_ID`, `RESTORE_POSTGRES_WAL_START`, `RESTORE_POSTGRES_WAL_END`, `RESTORE_POSTGRES_SCHEMA_VERSION` ;
- `RESTORE_OBJECT_PROVIDER`, `RESTORE_OBJECT_BUCKET`, `RESTORE_OBJECT_BACKUP_ID`, `RESTORE_OBJECT_REPLICATION_POINT` ;
- `RESTORE_REPORT_SIGNING_KEY_ID`, `RESTORE_TEST_MANIFEST_FILE`, `RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE`.

Le manifeste, la clé publique et le token Transit doivent être des fichiers réguliers, non des liens symboliques. Le préflight ouvre chaque fichier une seule fois, contrôle le descripteur ouvert (`fstat`) et effectue les lectures depuis ce même descripteur ; sur POSIX, `O_NOFOLLOW` interdit le suivi d'un lien symbolique. Sur les plateformes sans `O_NOFOLLOW`, le script compare l'identité du fichier avant et après ouverture et refuse tout changement détecté. Les ouvertures sont non bloquantes afin qu'un FIFO ou autre fichier spécial ne puisse pas suspendre le préflight ; le type régulier est confirmé sur le descripteur. Les lectures sont bornées : 1 Mio pour le fichier d'environnement, 16 Mio pour le manifeste et 4 Kio pour le fichier de clé publique. Le fichier d'environnement et le token Transit doivent être en mode 0600 ou plus restrictif sur POSIX. La clé privée de signature du rapport est générée de manière éphémère par le test d'intégration ; elle n'est pas fournie dans le fichier de configuration. La clé Ed25519 publique du manifeste est encodée en hexadécimal sur 32 octets.

Le fichier d'environnement contient des credentials S3 en clair : il doit être éphémère, protégé par les permissions ci-dessus, accessible uniquement à l'identité d'exploitation et supprimé selon la procédure de gestion des secrets après usage.

## Exécuter le contrôle hors ligne

```sh
python3 scripts/video-restore-preflight.py --env-file /run/secrets/video-restore.env
```

Le script ne charge jamais le fichier dans l'environnement du processus et ne révèle aucune valeur. Il émet un JSON sans secret. Code de sortie 0 : contrôles statiques réussis. Code 2 : préparation bloquée.

## Contrôles opérateur qui restent obligatoires

Le préflight ne peut pas prouver :

1. la signature Ed25519 du manifeste avec la clé publique indépendante ;
2. la provenance indépendante des backups PostgreSQL/S3 et la cohérence du catalogue ;
3. les permissions effectives SQL SELECT-only et l'absence de privilèges DDL/écriture ;
4. la policy S3 réellement attachée et l'absence de permissions mutantes/Object Lock ;
5. la disponibilité mTLS de l'Audit Service et l'accès aux versions Transit historiques ;
6. l'absence de mutation pendant le test, ni la validité du rapport signé.

Ces preuves doivent être vérifiées dans l'environnement isolé et conservées dans le dossier de preuve décrit dans [la matrice de validation](video-recording-restore-validation.md).

Un résultat `static_preflight_passed` signifie uniquement que les fichiers et paramètres ont passé les vérifications statiques. Le JSON indique explicitement `live_checks: not_run` et `dr_proof: not_established`. Il ne doit jamais être interprété comme une validation DR, une autorisation de replay ou une approbation de réouverture.

## Tests

```sh
python3 -m unittest discover -s scripts -p 'test_video_restore_preflight.py' -v
```
