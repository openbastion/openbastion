# Lot 1 — Audit technique de l'intégrité des enregistrements

**Date :** 20 décembre 2026  
**Périmètre :** Command Recorder, Video Recorder et Audit Service  
**Nature :** inspection statique ciblée ; aucun test runtime ni pentest n'est revendiqué.  
**Statut :** constats techniques et plan de fermeture ; les changements de comportement restent soumis à l'ADR-0218 proposé.

## 1. Résumé exécutif

OpenBastion dispose déjà de protections importantes :

- Command Recorder : chiffrement AES-256-GCM par entrée, DEK dédiée à chaque session, KEK enveloppante et rotation des KEK.
- Audit Service : chaîne d'événements versionnée, HMAC-SHA-256, identité d'émetteur issue du certificat mTLS, ancres hors base, archivage vérifiable hors ligne.
- Video Recorder : segments chiffrés avant stockage objet, métadonnées transactionnelles PostgreSQL, contrôles d'accès et audit avant lecture.

La faiblesse principale confirmée concerne le **Command Recorder** : l'authentification AEAD porte sur chaque ligne séparément. Elle détecte une altération du ciphertext, du timestamp ou un déplacement vers une autre session, mais ne détecte pas la suppression d'une ligne, la suppression d'un suffixe, ni la permutation de lignes intactes. L'ordre actuel de replay est `(ts, id)`, ce qui est un ordre de restitution et non une preuve cryptographique d'ordre.

Le chaînage de l'Audit Service ne corrige pas automatiquement cette faiblesse : les événements d'audit et les lignes de commandes sont deux flux de données distincts. Il faut relier explicitement un checkpoint du flux d'enregistrement à une preuve conservée par l'Audit Service.

## 2. État constaté

### 2.1 Command Recorder

Sources examinées :

- `services/recording-audit/command-recorder/internal/domain/entry.go`
- `services/recording-audit/command-recorder/internal/application/recorder_service.go`
- `services/recording-audit/command-recorder/internal/infrastructure/envelope.go`
- `services/recording-audit/command-recorder/internal/infrastructure/postgres_store.go`
- `services/recording-audit/command-recorder/migrations/001_init.sql`
- `services/recording-audit/command-recorder/internal/infrastructure/store_test.go`

Garanties existantes :

1. AES-256-GCM protège confidentialité et intégrité de chaque commande.
2. L'AAD lie le ciphertext à l'identifiant de session et au timestamp.
3. Une DEK aléatoire par session est enveloppée par une KEK externe à la base.
4. Les lots sont transactionnels et la readiness vérifie que PostgreSQL accepte les écritures.
5. Le replay échoue si une ligne présente ne s'authentifie pas.
6. La lecture est soumise à Authorization et auditée avant d'être servie.

Limites confirmées :

- Aucune séquence cryptographique par session.
- Aucun hash précédent ou hash de tête stocké avec le flux.
- La suppression d'une ligne intacte ne fait échouer aucun tag GCM restant.
- La suppression d'un suffixe laisse les lignes restantes individuellement authentiques.
- Une permutation de lignes intactes est restituée selon `(ts, id)`, sans preuve que cet ordre est l'ordre d'écriture.
- Le commentaire de `envelope.go` indique explicitement que ces attaques ne sont pas couvertes par l'AEAD individuel.

### 2.2 Audit Service

Sources examinées :

- ADR-0026 : hash canonique et versionné des événements.
- ADR-0027 : HMAC-SHA-256, rotation de clés et provenance mTLS.
- ADR-0028 : ancrage hors base de la tête de chaîne.
- ADR-0032 : archivage et checkpoints de rétention.
- ADR-0192 : vérification hors ligne des archives.
- `services/recording-audit/audit-service/internal/application`
- `services/recording-audit/audit-service/internal/infrastructure`
- `test/integration/audit_retention_test.go`

L'Audit Service offre déjà une chaîne cryptographique solide contre la réécriture en base sans possession de la clé, et des ancres externes limitant la troncature jusqu'au dernier ancrage. Les limites documentées restent importantes : instance unique, destination d'ancrage fichier, fenêtre entre deux ancres, séparation opérationnelle de la base et des ancres, et clé détenue par le processus.

**Point essentiel :** les garanties de la chaîne d'audit ne doivent pas être présentées comme une preuve d'intégrité des enregistrements de commandes ou des segments vidéo, tant qu'un checkpoint explicite de ces flux n'est pas lié à la chaîne d'audit.

### 2.3 Video Recorder

La conception actuelle chiffre les segments avant leur stockage objet et conserve les métadonnées dans PostgreSQL. L'accès aux segments est contrôlé et audité. Le Lot 1 doit vérifier par des tests adversariaux que la suppression, la duplication, le remplacement et le réordonnancement de segments sont détectés au niveau du replay complet, et pas seulement que chaque segment individuel peut être déchiffré.

Aucune conclusion de vulnérabilité vidéo n'est tirée de cette inspection ciblée.

## 3. Modèle de menace

L'adversaire considéré peut obtenir un accès en écriture à une base de données ou à un stockage objet, sans nécessairement posséder les clés de chiffrement, les certificats mTLS ou les ancres externes.

Les attaques à détecter :

| Attaque | Commandes | Vidéo | Audit |
|---|---|---|---|
| Modification du contenu chiffré | AEAD existant | AEAD à vérifier par segment | HMAC |
| Suppression d'une entrée au milieu | Non détectée par AEAD seule | À tester | Chaîne/checkpoint |
| Troncature du suffixe | Non détectée par AEAD seule | À tester | Ancre hors base |
| Permutation d'entrées intactes | Non détectée cryptographiquement | À tester | Chaîne ordonnée |
| Duplication d'une entrée/segment | À détecter | À tester | Identité/chaîne |
| Remplacement par une entrée d'une autre session | AAD session existant | À vérifier | Provenance |
| Réécriture complète sans clé | AEAD seule insuffisante pour prouver l'ordre | À vérifier | HMAC + ancres |
| Réécriture avec possession de la clé | Hors garantie cryptographique locale | Hors garantie cryptographique locale | Limite documentée |

Les compromissions simultanées de la base, des clés et du support d'ancrage sont hors de portée d'une preuve locale ; elles exigent séparation administrative, sauvegardes immuables et contrôle externe.

## 4. Direction proposée

L'ADR-0218 propose une intégrité en couches :

1. **Chaîne par session** : numéro de séquence strictement croissant, hash précédent et MAC de chaque entrée. La preuve couvre l'identifiant de session, la séquence, l'identifiant de ligne, le timestamp et le ciphertext exact.
2. **Sérialisation transactionnelle** : verrouillage PostgreSQL par session afin que deux proxys concurrents ne créent pas de bifurcation. Les lots multi-sessions doivent acquérir les verrous dans un ordre déterministe pour éviter les deadlocks.
3. **Checkpoint externe** : après commit du lot, un checkpoint identifiant la session, la séquence terminale et l'empreinte de tête est durablement enregistré dans l'Audit Service avant que le proxy ne reçoive l'acquittement final. Les reprises doivent être idempotentes.
4. **Lecture vérifiée** : aucun replay partiel ne doit être servi avant vérification de la chaîne complète et de sa concordance avec le dernier checkpoint durable. Les erreurs d'intégrité sont explicites, auditables et fail-closed.
5. **Compatibilité historique** : les enregistrements antérieurs à l'activation du chaînage ne doivent pas être présentés comme cryptographiquement chaînés. Toute stratégie de backfill doit distinguer une preuve reconstruite après coup d'une preuve créée au moment de l'enregistrement.
6. **Vidéo** : appliquer le même principe de manifeste ordonné et de checkpoint à la séquence de segments, sans confondre intégrité du segment et complétude du flux.

Cette direction a été acceptée dans l'ADR-0218 le 20 décembre 2026. Les détails d'implémentation doivent respecter ses exigences d'idempotence, de réconciliation et de comportement fail-closed.

## 5. Critères d'acceptation du Lot 1

### Command Recorder

- Détection de la modification d'un ciphertext, timestamp, session, séquence, hash précédent ou MAC.
- Détection de la suppression d'une entrée au milieu, d'un suffixe, d'une duplication et d'une permutation.
- Détection d'une tête locale réécrite si elle ne correspond pas au dernier checkpoint externe.
- Écritures concurrentes d'une même session sans bifurcation ni double séquence.
- Lots multi-sessions sans deadlock dans les tests de concurrence.
- Atomicité : aucune entrée ni tête partielle après rollback.
- Replay et recherche refusés intégralement si la vérification échoue.
- Anciennes lignes explicitement identifiées comme non chaînées jusqu'à leur traitement documenté.

### Audit Service

- Checkpoint idempotent et provenance mTLS.
- Checkpoint intégré à la chaîne HMAC existante, sans second journal concurrent.
- Rejeu d'une requête identique sans duplication d'événement.
- Refus d'un checkpoint contradictoire pour une même séquence.
- Vérification hors ligne des preuves exportées et des ancres, si le format d'export est introduit.

### Video Recorder

- Détection de segment supprimé, dupliqué, remplacé ou déplacé.
- Vérification du manifeste complet avant replay.
- Aucun octet vidéo divulgué si le manifeste ou un segment échoue.
- Tests avec stockage objet réel dans l'intégration.

### Qualité et sécurité

- Tests unitaires, PostgreSQL 16, intégration avec processus réels, `-race`, tests de mutations ciblés.
- Aucun secret, plaintext de commande ou contenu vidéo dans les checkpoints.
- Aucun hash non authentifié présenté comme une signature.
- Aucun assouplissement de l'audit fail-closed ni du mTLS.
- Mesure du coût CPU, latence d'écriture et volume de métadonnées.

## 6. Hors périmètre

- Déploiement d'un KMS/HSM de production.
- Garantie WORM/Object Lock du fournisseur objet : elle exige une configuration et des tests de déploiement distincts.
- Détection d'anomalies ou ML.
- Recherche plein texte des commandes.
- Réécriture ou migration silencieuse des enregistrements historiques.
- Haute disponibilité multi-réplicas de l'Audit Service ; ADR-0028 documente actuellement l'instance unique.

## 7. Conclusion

Le chiffrement individuel des commandes et la chaîne d'audit sont de bonnes fondations, mais ils ne prouvent pas à eux seuls la complétude et l'ordre du flux de commandes. La priorité est de relier une chaîne d'enregistrement ordonnée à des checkpoints externes authentifiés, puis de vérifier les flux complets avant toute restitution.

Ce document décrit un audit statique ciblé et une proposition d'évolution. Il ne constitue ni une certification ni un résultat de pentest.

## Lot 1 — implémentation et validation locale (21 décembre 2026)

### Réalisé sur `feat/lot-1-recording-integrity-audit`

- Command Recorder : chaîne HMAC-SHA-256 par session, numérotation monotone, vérification intégrale avant pagination et recherche, vérification de la tête dans un snapshot PostgreSQL repeatable-read, refus d'append si l'historique existant est altéré.
- Checkpoint transactionnel : outbox Command Recorder créée dans la même transaction que les entrées et la tête ; dispatcher avec reprise après redémarrage, idempotence, backoff borné et acquittement uniquement après confirmation externe.
- Audit Service : checkpoint signé `recording.checkpoint`, idempotence atomique `operation_id → payload_digest, audit_event_id`, séparation stricte `command`/`video` et vérification de la tête à partir de l'historique d'audit vérifié.
- Replay Command Recorder : comparaison de la tête locale avec le checkpoint externe avant restitution des pages et des résultats de recherche.
- Historique : migration de qualification `legacy-unanchored`, sans séquence ou MAC fabriqués ; replay et append refusés.
- Video Recorder : manifeste SHA-256 chaîné par segment, outbox transactionnel, dispatcher, checkpoint externe, vérification du manifeste dans un snapshot PostgreSQL avant lecture et refus d'append si le manifeste existant est altéré.

### Vérifications effectuées sur LT209227

- PostgreSQL 16 réel, base fraîche : migrations Command Recorder, Audit Service et Video Recorder appliquées.
- `go test -count=1` sur les trois services : succès, avec tests PostgreSQL actifs.
- `go test -race -count=1` sur les trois services : succès, avec tests PostgreSQL actifs.
- `go vet` sur les trois services : succès.
- `git diff --check` : succès.

Ces résultats sont des validations locales ; ils ne préjugent pas des statuts GitHub Actions. La PR finale doit encore passer l'ensemble des contrôles CI du dépôt avant fusion.
