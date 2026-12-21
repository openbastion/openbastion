# Audit du stockage WORM des enregistrements vidéo

**Date :** 21 décembre 2026
**Branche :** `feat/recording-worm-retention`
**Statut :** ADR-0219 accepté le 21 décembre 2026 ; implémentation et preuves techniques en cours.

## Constat dans OpenBastion

- ADR-0070 chiffre les segments vidéo et les stocke dans un bucket S3-compatible ; PostgreSQL conserve les métadonnées et les empreintes.
- ADR-0187 limite l'identité `video-recorder` à `Read`, `Write` et `List` sur son bucket, mais `Write` permet encore de supprimer ou remplacer des objets.
- ADR-0218 protège l'intégrité logique des chaînes de commandes et des manifestes vidéo par checkpoints externes ; cette preuve ne garantit pas la disponibilité durable d'un objet supprimé.
- Compose épingle `chrislusf/seaweedfs:4.56` par digest. `seaweedfs-start.sh` crée actuellement le bucket sans `-withLock`.
- Le modèle vidéo doit conserver un `VersionId` par segment si le bucket est versionné : un replay par clé seule pourrait sinon lire une nouvelle version ou rencontrer un delete marker.

## Mesure effectuée sur le binaire épinglé

Image : `chrislusf/seaweedfs:4.56@sha256:01e431db4f26c46be5c9a038e52931e7a067066b4d1fa3cbf08f720481f8466d`.

Dans un conteneur temporaire isolé :

1. `s3.bucket.create -name ob-worm-probe -withLock` a créé le bucket.
2. `s3.bucket.lock -name ob-worm-probe` a rapporté `Versioning: Enabled` et `Object Lock: Enabled`.
3. Une seconde commande `s3.bucket.create -name ob-worm-probe` a refusé l'existence du bucket.
4. Une nouvelle lecture `s3.bucket.lock` a confirmé que le versioning et Object Lock étaient toujours activés.

Le conteneur de test a été supprimé. Ce test ne démontre pas encore l'application du mode Compliance à `PutObject`, `DeleteObject`, `DeleteObjectVersion`, `CopyObject`, multipart, ni la persistance après restauration. Il ne justifie donc pas encore une revendication WORM.

## Invariants à prouver pour l'implémentation

- Le bucket de production est verrouillé dès sa création et la readiness échoue si le bucket existant n'a pas le versioning et Object Lock attendus.
- La rétention par défaut est explicitement configurée en mode Compliance ; aucune valeur implicite ni aucun bypass n'est accepté.
- Le provisionnement de la rétention utilise une identité distincte, jamais partagée avec `video-recorder`. Les permissions S3 exactes doivent être testées sur la version épinglée.
- Chaque ligne `video_recording_segments` référence le `VersionId` exact retourné à l'écriture ; le replay ne retombe jamais sur la version courante de la clé.
- Les retries et crashs entre l'upload S3 et la transaction PostgreSQL ne changent jamais silencieusement le digest ou la version référencée.
- Une suppression anticipée par l'identité du Recorder est refusée pour une version Compliance ; le comportement d'un delete marker est testé séparément.
- Une restauration d'objets et de métadonnées préserve les versions, les empreintes, les manifestes et les checkpoints.

## Hors périmètre de cette première décision

- WORM des archives d'audit et du fichier d'ancres (ADR-0028/0032) ;
- purge après échéance, legal hold, crypto-shredding et gestion réglementaire du gel ;
- migration rétroactive des objets historiques ;
- protection contre un administrateur root de l'hôte qui contrôle directement les volumes SeaweedFS.

Voir [ADR-0219](../adr/0219-le-video-recorder-ecrit-dans-un-bucket-s3-verrouille-en-compliance.md) pour la décision proposée et ses critères de validation.
