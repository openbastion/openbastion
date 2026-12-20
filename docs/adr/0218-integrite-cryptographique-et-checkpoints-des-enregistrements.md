# ADR-0218 — Intégrité cryptographique et checkpoints externes des enregistrements

**Statut :** Accepté — 20 décembre 2026  
**Date :** 20 décembre 2026  
**Périmètre :** Command Recorder, Audit Service et Video Recorder  
**Liens :** ADR-0008, ADR-0010, ADR-0026, ADR-0027, ADR-0028, ADR-0032, ADR-0070, ADR-0192

## Contexte

Le Command Recorder chiffre chaque entrée avec AES-256-GCM sous une DEK par session. L'AAD lie actuellement le ciphertext à l'identifiant de session et au timestamp. Cette protection détecte la modification d'une ligne existante, mais pas la suppression d'une ligne intacte, la troncature du suffixe ou la permutation de lignes intactes. L'ordre `(ts, id)` est un ordre de restitution, pas une preuve cryptographique de l'ordre d'enregistrement.

L'Audit Service dispose déjà d'une chaîne HMAC versionnée, d'une identité d'émetteur issue du mTLS, d'ancres hors base et d'un mécanisme d'archivage vérifiable. Ces mécanismes ne protègent pas implicitement les lignes du Command Recorder : aucun checkpoint du flux de commandes ne relie actuellement sa tête à la chaîne d'audit.

Le Video Recorder chiffre les segments et stocke leurs métadonnées séparément. Le flux doit également prouver l'ordre et la complétude des segments, au-delà de l'authenticité individuelle de chaque segment.

## Décision proposée

### 1. Chaîne d'intégrité par session

Chaque entrée de commande porte :
- un numéro de séquence strictement croissant et contigu dans sa session ;
- le hash/MAC de l'entrée précédente ;
- une preuve authentifiée couvrant un encodage canonique versionné de l'identifiant de session, du numéro de séquence, de l'identifiant de ligne, du timestamp et du ciphertext exact.

La clé d'intégrité est dérivée de la DEK de session par séparation de domaine cryptographique ; la clé AES-GCM ne doit pas être réutilisée directement comme clé HMAC. Le format doit être défini octet par octet, versionné et accompagné de vecteurs de référence indépendants.

Le plaintext de commande ne doit jamais être inclus dans un événement de checkpoint ou dans un journal d'exploitation.

### 2. Sérialisation des écritures

La progression de la séquence et de la tête doit être atomique avec l'insertion des entrées. PostgreSQL sérialise les append d'une même session par verrouillage de la ligne d'état de session. Les lots touchant plusieurs sessions prennent les verrous dans un ordre déterministe. Une transaction annulée ne doit laisser ni entrée, ni séquence, ni tête avancée.

Les écritures concurrentes de plusieurs proxys doivent aboutir à une seule chaîne linéaire. Les identifiants générés par la base ne remplacent pas le numéro de séquence.

### 3. Checkpoint externe via Audit Service

Après commit du lot dans le Command Recorder, un checkpoint authentifié doit être accepté durablement par l'Audit Service avant que l'acquittement final soit rendu au proxy. Le checkpoint contient seulement :
- l'identifiant de session borné ;
- le numéro de séquence terminal ;
- l'empreinte de la tête ;
- un identifiant d'opération idempotent ;
- les métadonnées minimales nécessaires à la vérification.

Aucune commande en clair, clé, DEK, ciphertext ou donnée vidéo n'est envoyée dans le checkpoint.

Le protocole doit définir le cas « commit DB réussi, réponse Audit indisponible » : le proxy ne reçoit pas d'acquittement final ; la reprise réémet le même identifiant d'opération et doit être idempotente. Le service doit pouvoir retrouver et réconcilier un checkpoint en attente sans créer une seconde preuve ni accepter une tête divergente.

Le checkpoint est inscrit comme événement dans la chaîne d'audit existante, avec l'émetteur dérivé du certificat mTLS. Il ne doit pas créer un deuxième journal d'autorité.

### 4. Vérification avant lecture

Toute lecture de commandes ou de vidéo vérifie :
- la séquence sans trou ni doublon ;
- la continuité des hashes/MAC ;
- la concordance avec le checkpoint externe le plus récent ;
- l'intégrité cryptographique de chaque entrée ou segment.

Aucun contenu n'est servi avant que la vérification requise soit complète. Une page de replay ne peut pas contourner la vérification du flux complet sous prétexte que les lignes demandées sont individuellement authentiques.

Une panne du service d'audit, un checkpoint absent, une séquence contradictoire ou un MAC invalide entraînent un refus fail-closed et un résultat distinct d'une session vide.

### 5. Vidéo

Le Video Recorder doit produire un manifeste ordonné des segments, avec index contigu, bornes temporelles, identité de session et empreinte authentifiée de chaque segment. La tête du manifeste est checkpointée auprès de l'Audit Service selon le même protocole idempotent.

La lecture vérifie le manifeste et les segments avant de restituer les données. Le protocole exact devra tenir compte des enregistrements partiels, des segments interrompus, de la reprise après crash et des éventuels événements vidéo hors bande.

### 6. Historique préexistant

Les entrées déjà stockées sans chaîne ne deviennent pas rétroactivement des preuves de complétude. Un backfill peut calculer une empreinte sur les données présentes, mais il ne prouve pas qu'aucune ligne n'a été supprimée avant ce backfill.

Toute migration doit :
- conserver les enregistrements existants ;
- marquer explicitement leur niveau de preuve ;
- ne jamais présenter une chaîne reconstruite après coup comme une preuve contemporaine ;
- définir une transition contrôlée, observable et réversible au niveau du déploiement.

## Alternatives examinées

- **AEAD individuel seulement** : insuffisant contre suppression et permutation.
- **Hash SHA-256 non clé stocké dans la même base** : un attaquant qui écrit dans la base peut recalculer la chaîne.
- **HMAC local sans checkpoint externe** : détecte les modifications sans clé, mais ne suffit pas à prouver la tête attendue si l'attaquant peut réécrire aussi les métadonnées de tête en base.
- **Émettre un événement d'audit après acquittement du proxy** : rejeté, car un crash entre l'acquittement et l'audit laisserait une écriture sans checkpoint.
- **Émettre le checkpoint avant le commit des entrées** : rejeté comme protocole direct, car un rollback DB laisserait une preuve d'un flux qui n'existe pas. Un outbox transactionnel et une réconciliation idempotente sont préférables.

## Conséquences attendues

- Détection de l'altération, de la suppression, de la duplication, de la permutation et de la troncature par rapport au dernier checkpoint.
- Preuve externe du dernier état acquitté, indépendante des seules métadonnées PostgreSQL du Recorder.
- Complexité accrue du chemin d'écriture, du protocole de reprise et du replay.
- Besoin d'une politique explicite pour les sessions historiques et les flux interrompus.
- Le système reste fail-closed : aucun accès ne doit être accordé si l'intégrité ou la preuve externe ne peut être vérifiée.

## Décisions d'implémentation

1. **Granularité :** un checkpoint par opération `Record` et par session concernée. Un appel multi-session produit une opération enfant distincte par session, chacune avec un identifiant UUIDv4 stable, une séquence terminale et une tête MAC. La taille d'un lot reste bornée par `MaxBatchSize` et la durée du traitement par le contexte de la requête.
2. **Outbox transactionnelle :** les entrées, la tête locale et les lignes `recording_checkpoint_outbox` sont écrites dans la même transaction PostgreSQL. Une ligne d'outbox conserve l'identifiant d'opération, la session, la séquence, la tête MAC, l'empreinte du payload canonique, l'état, les tentatives et les dates. Elle ne contient ni commande, ni ciphertext, ni clé.
3. **Idempotence Audit Service :** nouvel endpoint interne dédié aux checkpoints. Le service persiste l'association unique `operation_id → payload_digest, audit_event_id`. Une répétition avec le même identifiant et le même digest retourne le même résultat ; le même identifiant associé à un digest différent est refusé comme conflit. La déduplication et l'ajout de l'événement `recording.checkpoint` à la chaîne sont atomiques. L'identité émettrice vient exclusivement du certificat mTLS.
4. **Acquittement et reprise :** `Record` ne retourne un succès au proxy qu'après confirmation de tous les checkpoints créés par son lot. Si le commit local réussit mais que l'Audit Service est indisponible, la ligne d'outbox reste en attente et l'appel échoue sans acquittement final. Une reprise renvoie exactement le même `operation_id` et le même digest. Le dispatcher récupère les lignes en attente après redémarrage ; il n'invente jamais une nouvelle opération pour un lot déjà commité.
5. **Borne de disponibilité :** le chemin synchrone respecte le deadline du contexte appelant. À son expiration, il retourne une erreur temporaire et conserve l'outbox. Aucun mode dégradé n'autorise l'acquittement. L'état pending est observable par métriques et readiness ; la politique d'alerte opérationnelle se déclenche sur l'âge du plus ancien checkpoint.
6. **Replay :** vérification complète du flux et comparaison avec le checkpoint externe le plus récent avant pagination. Si le service d'audit ne répond pas, le replay échoue fermé ; le résultat n'est jamais assimilé à une session vide.
7. **Vidéo :** livrée après la chaîne de commandes, dans un incrément séparé, avec manifeste ordonné et le même protocole de checkpoint.
8. **Historique :** les enregistrements existants sans séquence restent `legacy-unanchored` et ne sont ni réordonnés ni backfillés automatiquement. Toute éventuelle reconstruction ultérieure sera explicitement qualifiée de non probante.

### Contrat de checkpoint

Le payload canonique est versionné et contient exclusivement `version`, `operation_id`, `session_id`, `last_sequence` et `head_mac`. Le digest est SHA-256 de cet encodage canonique. Les champs sont bornés et validés des deux côtés. L'endpoint ne reçoit aucune donnée utilisateur libre, aucune commande et aucune clé.

## Tests obligatoires

- Vecteurs de référence pour l'encodage canonique et le MAC.
- Mutation de chaque champ couvert.
- Suppression d'une entrée au milieu et en fin de session.
- Permutation, duplication, remplacement inter-session, séquence sautée ou répétée.
- Réécriture de la tête locale sans changement du checkpoint externe.
- Écriture concurrente depuis plusieurs connexions et processus.
- Crash après commit DB avant checkpoint, puis reprise idempotente.
- Crash après checkpoint accepté avant réponse HTTP, puis répétition idempotente.
- Échec de l'Audit Service : aucune commande n'est acquittée au proxy.
- Replay : aucun contenu partiel n'est divulgué si une entrée ultérieure échoue.
- PostgreSQL 16 réel, processus réels, `go test -race`, tests d'intégration et mutations ciblées.

## Sécurité et limites

- Le checkpoint prouve l'état acquitté, pas l'absence de compromission simultanée de la base, du Recorder, des clés et de l'Audit Service.
- L'immutabilité WORM/Object Lock du stockage d'ancres demeure une propriété de déploiement à configurer et tester ; elle n'est pas créée par cet ADR.
- Le protocole ne doit jamais exposer les clés d'intégrité ni le contenu des commandes.
- L'Audit Service reste soumis à sa contrainte d'instance unique tant qu'un ADR distinct n'a pas résolu la sérialisation distribuée de sa chaîne.


## État de réalisation — Lot 1

- Command Recorder : outbox `recording_checkpoint_outbox`, migration 004, dispatcher avec backoff et acquittement uniquement après réponse Audit Service.
- Audit Service : endpoint `POST /audit/v1/recording-checkpoints`, idempotence atomique en base et endpoint `POST /audit/v1/recording-checkpoints/verify` réservé au certificat Command Recorder.
- Replay : le dépôt renvoie la tête exacte de la page vérifiée ; le service compare cette tête au checkpoint externe avant de journaliser et servir la page.
- Historique : migration 005 classe explicitement les sessions sans séquence comme `legacy-unanchored`, sans backfill.
- PostgreSQL réel et scénarios crash/reprise restent des gates de validation avant fusion.
