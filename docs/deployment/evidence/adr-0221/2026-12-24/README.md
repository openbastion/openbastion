# Exercice de restauration ADR-0221 — laboratoire, 24 décembre 2026

Issue [#595](https://github.com/openbastion/openbastion/issues/595). **Statut : exercé en laboratoire ; preuves relues et acceptées par le propriétaire du projet le 24 décembre 2026 ; réouverture non approuvée.** Ce dossier n'autorise aucun replay. L'exercice sur un vrai site de reprise est suivi par l'issue [#646](https://github.com/openbastion/openbastion/issues/646).

## Résultat

| Scénario | Rapport signé | Constats | Verdict |
|---|---|---|---|
| Restauration concordante | `report-valid.json` | `valid` | Accepté |
| VersionId S3 absent | `report-missing-s3-version.json` | `missing_version`, `manifest_mismatch` | Refusé |
| SHA-256 du ciphertext différent | `report-ciphertext-digest-mismatch.json` | `manifest_mismatch` | Refusé |
| Checkpoint d'audit absent | `report-missing-audit-checkpoint.json` | `checkpoint_missing` | Refusé |
| Version Transit historique indisponible | `report-historical-transit-key-unavailable.json` | `key_unavailable` | Refusé |
| Un bit changé dans un objet d'une copie de la sauvegarde | `report-damaged-object.json` | `missing_version` | Refusé |

Dans le dernier cas, SeaweedFS refuse lui-même de rendre l'objet abîmé : le constat est « version illisible », et non `digest_mismatch`. Le client S3 réessaie avant d'abandonner : la validation a pris 1 min 47 s pour un seul objet illisible.

Chaque rapport signale aussi deux versions orphelines : les segments de la session enregistrée après le point de reprise PostgreSQL, présents dans la seule copie S3, prise plus tard.

## Où est chaque preuve demandée

| Demande de l'issue | Fichiers |
|---|---|
| Rapports signés | `report-*.json`, vérifiés par `report.pub.hex` (objet abîmé : `report-damaged-object.pub.hex`) |
| Manifestes signés | `manifest.json` (`manifest.pub.hex`) ; les quatre négatifs, `manifest-*.json` (`negative-manifests.pub.hex`) |
| Événements d'audit, sans secret, émis en mTLS | `audit-events.json` ; leurs identifiants sont dans les rapports. `audit-chain.json` : `verify-chain` par `admin-cli` après l'exercice |
| Inventaires avant et après | `postgresql-*.json` (empreinte et compteurs d'écriture par table), `s3-*.json` (versions, digests, verrous, journal des changements), `transit-*.json` (versions de clé) : chaque paire est identique |
| Lecture seule | `validator-sql-statements.json` (verbes SQL vus par PostgreSQL), `refused-writes.json` (écritures tentées avec les identités du validateur, toutes refusées) |
| Sauvegardes, versions des outils, horodatages, commit | `exercise.json` ; `preflight.json` ; sortie du test : `validator-test-output.txt` |

`exercise.json` indique `uncommitted_changes: true` : le seul fichier modifié était `go.work.sum`, que la commande `go` complète d'elle-même pendant la compilation. Un premier passage, sur `9b060358`, a été remplacé : il comptait les lignes du journal S3 et non les événements distincts, ce que la CI a révélé.

**Aucune purge, suppression, modification de rétention ou de legal hold, ni destruction de clé** n'a eu lieu sur le site restauré pendant la validation : les inventaires le montrent. Le site source, jetable, a été détruit avant la restauration ; c'est le sinistre simulé.

## Relire

```sh
go test ./services/recording-audit/video-recorder/internal/restore -run '^TestRestoreEvidence_' -count=1 -v
make test-video-restore
```

La première commande vérifie les signatures et les constats de ce dossier ; la seconde rejoue tout l'exercice.

## Ce que cela ne prouve pas

- Source, reprise, audit et Transit sont séparés par des conteneurs, des volumes et des réseaux Docker, mais **sur une seule machine**.
- Les enregistrements sont synthétiques (cinq segments restaurés), et OpenBao tourne en mode développement.
- La copie S3 est celle du volume arrêté, pas une réplication entre sites.
- Le manifeste, le catalogue et les clés viennent de l'exercice lui-même. Les clés publiques sont dans ce dossier : elles révèlent un fichier modifié ensuite, pas un dossier fabriqué en entier. Les clés privées n'ont pas été conservées.
- La relecture porte sur ce dossier : elle n'approuve aucune réouverture.
