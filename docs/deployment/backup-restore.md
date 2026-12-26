# Sauvegardes

| Donnée | Où | Fréquence recommandée |
|---|---|---|
| PostgreSQL (comptes, politiques, sessions, audit, métadonnées vidéo et snippets personnels de api_gateway — potentiellement sensibles si un utilisateur y a placé un secret) | Snapshot + WAL continu | Continu |
| Stockage objet S3-compatible (segments vidéo chiffrés) | Réplication/sauvegarde du bucket ; restaurer les objets et les lignes `video_recording_segments` de façon cohérente | Continu |
| Clé KMS/HSM | **Jamais dans la même sauvegarde que les données chiffrées** | Selon la politique du KMS externe |
| Le fichier `deploy/docker-compose/.env` d'une installation Compose (ADR-0033) | **Hors de l'hôte**, chiffré, jamais dans git : il porte les clés du Vault, du Command Recorder, les identifiants S3, la chaîne et la signature des jetons, ainsi que la clé AES-256-GCM et le secret ACL du registre Redis SSH Web | À l'installation, puis à chaque rotation |
| Registre Redis des rattachements SSH Web (ADR-0215) | **Aucune sauvegarde de données Redis** : tickets, slots et baux sont éphémères ; après restauration ou redémarrage, les navigateurs doivent refaire une connexion et obtenir un nouveau ticket. Conserver la clé de chiffrement dans `.env` hors de l'hôte ; sa perte interdit les nouveaux rattachements à partir des données Redis existantes et impose de vider le registre puis de refaire les connexions | — |
| Transit (clé et identifiants du Video Recorder) | Sauvegarde/réplication propre au KMS ; restaurer la clé Transit et les identifiants d'accès indépendamment des données | Selon la politique du KMS externe |
| Archives de l'audit (`AUDIT_ARCHIVE_DIR`, ADR-0032) | Un stockage en ajout seul (WORM), avec la durée de conservation légale, **pas avec les sauvegardes de la base** ; ce qu'elles contiennent n'est plus en base | À chaque archive (horaire au plus) |
| Fichier d'ancres de la chaîne (`AUDIT_ANCHOR_FILE`, ADR-0028) | **Jamais avec les sauvegardes de la base** : restaurer les deux ensemble rendrait une réécriture indétectable ; copie en ajout seul (WORM) | Continu (réplication du fichier) |
| Points de contrôle signés et archives de l'audit (ADR-0230) | Leur bucket verrouillé **est** la copie, à garder sur une autre machine : une archive perdue se reprend sous `archives/v1/`. Restaurer une base plus ancienne que le dernier point fait répondre `verify-chain` en `409` : c'est voulu, la perte est réelle. Le fichier des clés publiques se réexporte de Transit | — |
| Clé des métadonnées de session (`SESSION_METADATA_HMAC_KEY_FILE` et la précédente d'une rotation, ADR-0116) | **Hors de la base et hors de ses sauvegardes**, comme les clés de la chaîne d'audit ; perdue, aucune session existante ne se vérifie plus et le Broker les refuse toutes | À chaque rotation |
| Base du Session Broker restaurée **seule** (ADR-0116 §6) | Ses lignes sont alors plus anciennes que les têtes que l'Audit Service garde : chaque session concernée est refusée comme un retour en arrière. C'est voulu : une restauration silencieuse de la base du Broker est exactement l'attaque que la tête arrête. Restaurer en fenêtre de maintenance, puis terminer ou laisser expirer les sessions plutôt que de les reconnecter | — |
| Clés de la chaîne d'audit (`AUDIT_CHAIN_KEY_HEX` et les précédentes, ADR-0027) | **Hors de la base et hors de ses sauvegardes** ; une clé perdue rend invérifiable l'histoire qu'elle a signée | À chaque rotation, conservées toute la rétention de l'audit |

La procédure complète de bascule en cas de sinistre, y compris la question de savoir si un site sauvegardé doit être traité comme potentiellement compromis, est couverte par `docs/deployment/disaster-recovery.md` §4 — ce document ne couvre que la sauvegarde courante, pas la reprise.


## Restauration vidéo PostgreSQL + S3

La cohérence des métadonnées et des versions S3 ne doit jamais être supposée à partir de deux restaurations réussies séparément. Le contrôle obligatoire, le manifeste indépendant signé, la vérification des VersionId exacts, des digests ciphertext, des checkpoints et des versions KMS/Transit sont décrits dans [Validation d'une restauration vidéo PostgreSQL + S3](video-recording-restore.md) (ADR-0221). La restauration reste isolée et en lecture seule jusqu'à validation du rapport et approbation de réouverture.
