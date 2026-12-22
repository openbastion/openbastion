# Matrice de validation — restauration vidéo PostgreSQL + S3

Ce document complète ADR-0221 et le runbook [video-recording-restore.md](video-recording-restore.md). Il distingue les contrôles reproductibles en CI des preuves qui exigent un environnement restauré indépendamment.

## Niveaux de preuve

| Niveau | Contrôle | Ce qu'il démontre | Ce qu'il ne démontre pas |
|---|---|---|---|
| P0 — statique | Format du manifeste, présence des fichiers, permissions locales, configuration non vide | Le dossier de préparation est structurellement exploitable | Signature valide, connectivité, droits distants, cohérence des backups |
| P1 — unitaire | Canonisation, signature Ed25519, classification des constats, transitions et invariants | Le code applique les règles sur des entrées contrôlées | Comportement des systèmes restaurés |
| P2 — intégration locale | PostgreSQL/stockage objet jetables, versions et erreurs simulées explicitement | Les adaptateurs et transactions fonctionnent dans le laboratoire | Indépendance des sauvegardes et convergence réelle de réplication |
| P3 — restauration indépendante | PostgreSQL restauré depuis un backup catalogué et bucket restauré depuis une copie/réplication indépendante, avec preuves externes | La cohérence du point de restauration réel | La réouverture opérationnelle, qui reste soumise à approbation |

Un résultat P0, P1 ou P2 ne doit jamais être présenté comme un résultat P3. Les fixtures et environnements jetables doivent être identifiés comme tels dans les rapports.

## Matrice des états d'intention ADR-0220/0221

| État PostgreSQL | Observation du stockage restauré | Constat | Traitement du validateur |
|---|---|---|---|
| `pending` | Aucune version visible, âge inférieur ou égal à la grâce | `pending_replication` | Signaler l'attente ; aucune mutation |
| `pending` | Aucune version visible, âge supérieur à la grâce | `pending_object_missing` | Bloquer le point et investiguer ; ne pas passer à `abandoned` |
| `pending` | Une version exacte, lisible, digest concordant | `pending_recoverable` | Signaler la récupération possible ; replay bloqué jusqu'à une opération explicite et auditée |
| `pending` | Version illisible ou digest divergent | `digest_mismatch` | Bloquer ; aucune sélection d'une autre version |
| `pending` | Plusieurs versions candidates | `manifest_mismatch` | Bloquer l'ambiguïté ; aucune sélection implicite |
| `completed` | VersionId, segment, manifeste ou checkpoint incohérents | `manifest_mismatch` / checkpoint manquant ou divergent | Bloquer |
| `integrity_failed` | Quelconque | `intent_integrity_failed` | Bloquer et investiguer |
| `abandoned` | Quelconque | Historique abandonné | Rapporter séparément ; aucune transition ni purge |

Le validateur ADR-0221 est en lecture seule vis-à-vis de PostgreSQL restauré et du stockage objet restauré. Il ne fait jamais évoluer une intention, y compris après expiration de la grâce.

## Scénarios obligatoires du test croisé

| Scénario | Altération contrôlée | Résultat attendu |
|---|---|---|
| Contrôle positif | Manifeste externe valide et restaurations indépendantes concordantes | Rapport signé `valid`, preuves Transit auditées présentes |
| Version S3 absente | VersionId du manifeste négatif inexistant | `missing_version` ou constat de manifeste correspondant, jamais de fallback |
| Digest divergent | Digest signé différent du ciphertext lu | `digest_mismatch` ou `manifest_mismatch`, jamais de validation |
| Checkpoint absent | Référence externe inexistante | `checkpoint_missing` |
| Clé historique indisponible | Version Transit non disponible | `key_unavailable` |

Les scénarios négatifs doivent utiliser des manifestes de test signés par une clé de test distincte. Ils ne doivent pas modifier les sauvegardes, les versions S3, les clés Transit ou les données PostgreSQL restaurées.

## Critères de clôture technique

- [ ] ADR, runbook, schéma JSON et contrats du validateur décrivent les mêmes coordonnées de sauvegarde.
- [ ] Les identifiants PostgreSQL (backup, system ID, bornes WAL, schéma) et S3 (provider, bucket, backup, point de réplication) viennent du catalogue indépendant.
- [ ] La clé publique du manifeste est obtenue par un canal indépendant ; la clé privée de signature n'est jamais stockée dans les systèmes restaurés.
- [ ] Le rôle SQL ne dispose d'aucun privilège d'écriture ou DDL sur les objets concernés ; la session SQL est read-only.
- [ ] L'identité S3 n'a que les permissions de lecture nécessaires ; aucun droit d'écriture, de suppression ou de modification Object Lock.
- [ ] Les versions S3 sont lues par leur VersionId exact et leur SHA-256 ciphertext est recalculé.
- [ ] Les checkpoints et preuves Transit historiques sont vérifiés ; les preuves de déchiffrement sont émises par mTLS dans l'Audit Service indépendant.
- [ ] Le rapport est signé, conservé hors des deux systèmes restaurés et ne contient aucun secret, plaintext, ciphertext ou DEK.
- [ ] Les scénarios positifs et négatifs sont exécutés et leurs rapports vérifiés.
- [ ] Les journaux/compteurs avant-après confirment l'absence de mutation PostgreSQL/S3 et de changement Object Lock.
- [ ] La vérification globale de chaîne d'audit est réalisée séparément par `admin-cli` mTLS ; elle n'est pas revendiquée par le Video Recorder.
- [ ] Le responsable sécurité et l'exploitant approuvent séparément la réouverture.

Tant qu'un environnement P3 indépendant n'est pas disponible, le statut reste **« validation opérationnelle DR en attente »**. Cette attente n'empêche pas les développements indépendants du mécanisme de restauration, mais interdit de déclarer la capacité DR éprouvée.

## Rapport de preuve minimal

Le dossier de preuve conservé hors des systèmes restaurés doit référencer :

- le manifeste signé et son empreinte ;
- l'identité de la clé publique de vérification et son canal d'obtention ;
- les identifiants immuables des backups et points WAL/réplication ;
- la version du binaire, du commit et du schéma ;
- le rapport JSON signé et son empreinte ;
- les identifiants d'événements Audit associés aux preuves Transit ;
- les résultats de chaque scénario négatif ;
- les contrôles de permissions et les preuves d'absence de mutation ;
- les approbations de réouverture, ou le statut explicite « non approuvé ».

Ne jamais joindre les valeurs des variables d'environnement, les credentials, les tokens, les clés privées, les DEK, le plaintext ou le ciphertext.
