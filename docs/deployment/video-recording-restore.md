# Validation d'une restauration vidéo PostgreSQL + S3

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
7. Vérifier les checkpoints de manifeste vidéo, les ancres externes et la chaîne d'audit. Vérifier indépendamment l'accès aux versions de clés historiques sans inclure les clés ou DEK dans le rapport.
8. Produire et signer un rapport de validation. Toute anomalie maintient le replay de l'enregistrement concerné fermé. Une anomalie de chaîne d'audit globale maintient le plan de contrôle fermé.
9. Faire approuver la réouverture par le responsable sécurité et l'exploitant après revue du rapport et de la qualification du site.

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

## Interdictions

Aucun `DELETE`, `PutObject`, `CopyObject`, changement Object Lock, legal hold, réduction de rétention, reconstruction SQL, rattachement d'orphelin ou purge ne fait partie de ce runbook. Ces opérations exigent un processus séparé et approuvé.
