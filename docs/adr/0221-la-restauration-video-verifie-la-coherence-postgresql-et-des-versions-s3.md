# ADR-0221 — La restauration vidéo vérifie la cohérence PostgreSQL et des versions S3

**Statut** `Accepté` · 21 décembre 2026 · décision du propriétaire du projet

## Contexte

ADR-0219 impose Object Lock Compliance et la persistance du `VersionId` exact de chaque segment. ADR-0220 garantit qu'une intention durable précède le PUT et permet de récupérer un segment après un crash. Ces garanties couvrent l'ingestion et le replay normal, mais ne prouvent pas qu'une sauvegarde PostgreSQL et une sauvegarde/réplication S3 restaurées séparément décrivent le même point de reprise.

PostgreSQL et S3 sont répliqués de manière asynchrone. Un snapshot SQL peut référencer une version qui n'est pas encore présente sur le site DR, ou le bucket restauré peut contenir des versions non référencées par les métadonnées restaurées. Les checkpoints vidéo, les ancres d'audit et les versions de clés KMS/Transit sont conservés indépendamment. Une restauration techniquement réussie n'est donc pas nécessairement cohérente ni déchiffrable.

## Décision

1. **Manifeste signé indépendant.** Il décrit l'identité, l'instant et l'identité de création, le backup PostgreSQL (backup ID, system ID, bornes WAL/LSN et version de schéma), le backup/réplication S3 (provider, bucket, backup ID et point de réplication), l'inventaire exact `(ObjectKey, VersionId, SHA-256 du ciphertext, taille)`, les références des checkpoints/ancres externes et les références des versions KMS/Transit. Aucun secret, credential, DEK, plaintext ou ciphertext n'y figure.
2. **Signature Ed25519 canonique.** La clé privée appartient à une identité de sauvegarde distincte du Video Recorder et est conservée hors de PostgreSQL et S3 restaurés. La clé publique vient d'une voie indépendante. La signature couvre toutes les coordonnées et tous les inventaires.
3. **Restauration isolée et lecture seule.** PostgreSQL et les objets sont restaurés dans un environnement sans exposition aux opérateurs ni aux cibles. Le validateur n'exécute aucune écriture SQL, PUT/COPY/DELETE S3, modification de rétention ou legal hold. Les sources ne sont jamais modifiées.
4. **Lecture par version exacte.** Pour chaque ligne PostgreSQL, le validateur exige ObjectKey, VersionId et SHA-256 conformes au manifeste, lit uniquement cette version et recalcule l'empreinte. Une version absente, illisible ou divergente invalide le point. Aucun fallback vers la dernière version n'est permis.
5. **Rapprochement bidirectionnel.** Toute version du manifeste doit avoir une référence SQL correspondante et toute référence SQL versionnée doit figurer dans le manifeste. Les objets S3 orphelins ne sont ni rattachés ni supprimés. Les lignes sans VersionId sont `legacy_unverified`, jamais certifiées WORM.
6. **Intentions ADR-0220.** Une intention pending dont la version exacte et le digest sont présents est récupérable selon ADR-0220. Une absence temporaire pendant réplication est un état d'attente, jamais une preuve de perte et ne déclenche pas `abandoned`. Un digest différent bloque la séquence. Une intention completed sans segment/manifeste/checkpoint cohérent est une incohérence. Le validateur ne modifie aucun état.
7. **Preuves externes.** Chaque checkpoint vidéo, tête de manifeste et ancre référencés est vérifié par identifiant et digest. La chaîne d'audit est vérifiée contre les ancres indépendantes et les archives hors base selon ADR-0027/0028/0032 et ADR-0192.
8. **Clés historiques.** Chaque version KMS/Transit doit être disponible. La disponibilité du service seule ne suffit pas : une opération de déchiffrement de contrôle, autorisée et auditée, doit prouver l'accès à la clé historique sans exposer les DEK dans le rapport.
9. **Rapport signé et fail-closed.** Codes stables : `valid`, `missing_version`, `digest_mismatch`, `manifest_mismatch`, `checkpoint_missing`, `checkpoint_mismatch`, `key_unavailable`, `legacy_unverified`. Seul un rapport valide rend le point de restauration éligible à approbation. Un enregistrement en échec reste indisponible au replay.
10. **Aucune réparation automatique.** Pas de création de ligne SQL, reconstruction de manifeste, rattachement d'orphelin, suppression d'objet, réduction de rétention ou modification de legal hold. Toute réparation exige une décision distincte, un workflow d'approbation et un audit signé.

## Contrat de validation

| Situation | Constat | Résultat |
|---|---|---|
| Version exacte et digest concordants | `valid` | Éligible à approbation |
| Version absente/illisible | `missing_version` | Bloqué |
| SHA-256 S3 différent | `digest_mismatch` | Bloqué |
| Manifeste invalide ou référence SQL divergente | `manifest_mismatch` | Bloqué |
| Checkpoint/ancre absent | `checkpoint_missing` | Bloqué |
| Checkpoint/ancre divergent | `checkpoint_mismatch` | Bloqué |
| Version de clé indisponible | `key_unavailable` | Replay concerné bloqué |
| Référence sans VersionId | `legacy_unverified` | Jamais certifié WORM |

## Vérifications obligatoires

- Tests unitaires de canonisation, signature, vérification, inventaire et classification.
- Tests PostgreSQL 16 + SeaweedFS 4.56 avec backups indépendants et restauration conjointe en deux environnements isolés.
- Scénarios de retard de réplication, version absente/illisible, digest erroné, manifeste altéré, objet orphelin, checkpoint absent/divergent, clé Transit indisponible et référence legacy.
- Preuve par tests qu'aucune écriture SQL ou opération S3 mutante n'est exécutée et qu'aucune rétention n'est changée.
- Vérification de la chaîne d'audit contre les ancres externes avant tout gate de réouverture.
- Rapport conservé hors des deux systèmes restaurés et signé par une identité de vérification dédiée.

## Hors périmètre

Purge, réduction de rétention, crypto-shredding, réparation automatique, migration des enregistrements legacy et rotation complète d'un site compromis.

## Conséquences

- (+) La cohérence PostgreSQL/S3 est vérifiée au lieu d'être supposée.
- (+) Le retard de réplication ne détruit pas prématurément une intention récupérable.
- (+) La preuve de restauration est indépendante des données contrôlées.
- (-) Une restauration peut rester bloquée jusqu'à convergence des versions, checkpoints et clés historiques.

## État de validation — 24 décembre 2026

Ajout daté ; la décision ci-dessus n'est pas modifiée.

- **Exercé en laboratoire** (issue #595) : deux sauvegardes indépendantes, site source détruit, restauration dans un autre environnement ; un cas valide, quatre refus attendus, un objet abîmé refusé ; aucune mutation de PostgreSQL, de S3 ni de la clé Transit. Preuves signées : [`docs/deployment/evidence/adr-0221/2026-12-24`](../deployment/evidence/adr-0221/2026-12-24/README.md). Rejouable par `make test-video-restore`.
- **Preuves relues et acceptées par le propriétaire du projet le 24 décembre 2026**, qui retient ce laboratoire comme restauration indépendante pour clore l'issue #595.
- **Encore ouvert**, suivi par l'issue #646 : exercice sur un vrai site de reprise (niveau P3), approbation de réouverture par le responsable sécurité et l'exploitant.
