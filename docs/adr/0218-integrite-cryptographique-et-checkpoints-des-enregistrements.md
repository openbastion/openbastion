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

## Décisions d'implémentation à matérialiser

1. **Granularité du checkpoint :** par lot d'append, par fenêtre temporelle, ou par lot avec taille maximale stricte ? La décision retenue est un checkpoint par lot acquitté, sous réserve d'une borne stricte de taille et de durée.
2. **Outbox et idempotence :** table outbox du Command Recorder + identifiant stable de lot, ou endpoint de checkpoint avec déduplication persistante dans l'Audit Service ? Les deux côtés doivent avoir une règle de réconciliation.
3. **Disponibilité :** quel comportement de reprise et quelle durée maximale de checkpoint en attente sont acceptables sans ouvrir de session ni acquitter de commande ?
4. **Replay :** vérification complète du flux avant toute pagination ; coût mémoire/latence à mesurer et stratégie de streaming à définir sans divulgation partielle.
5. **Vidéo :** intégrer immédiatement le manifeste vidéo ou livrer d'abord les commandes puis un incrément vidéo séparé.
6. **Ancien historique :** conserver un statut « legacy-unanchored » jusqu'à expiration, ou permettre un backfill explicitement qualifié de reconstruction non probante ?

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
