# ADR-0219 — Le Video Recorder écrit dans un bucket S3 verrouillé en mode Compliance

**Statut** `Accepté` · 21 décembre 2026 · accepté par le propriétaire du projet

## Contexte

ADR-0070 chiffre les segments vidéo avant leur écriture dans un stockage S3-compatible, puis conserve dans PostgreSQL leurs métadonnées et leur empreinte. ADR-0187 a réduit les droits S3 du Video Recorder à `Read`, `Write` et `List` sur son seul bucket. Cette séparation empêche le Recorder de créer ou de supprimer un bucket, mais `Write` lui permet toujours d'écraser ou de supprimer les objets de son propre bucket.

ADR-0218 ajoute une chaîne cryptographique par session, un manifeste vidéo et des checkpoints externes vérifiés avant le replay. Ces mécanismes détectent une altération ou un désaccord entre les données et les preuves ; ils ne préservent pas un objet qu'un acteur autorisé à écrire dans le bucket peut supprimer.

La limite est déjà explicitement relevée dans ADR-0187 et `docs/security/known-limitations.md`. Le dépôt épingle SeaweedFS 4.56 dans Compose. Le smoke test initial, exécuté contre le digest `sha256:01e431db4f26c46be5c9a038e52931e7a067066b4d1fa3cbf08f720481f8466d`, a confirmé que `s3.bucket.create -withLock` active Object Lock et le versioning. Un test d'intégration S3 complémentaire, exécuté contre la même image, a depuis validé la rétention Compliance, les permissions séparées, les suppressions, le bypass, l'overwrite et les delete markers. `CopyObject`, multipart upload et l'inventaire S3 des versions (y compris les delete markers) ont depuis été validés sur SeaweedFS 4.56 ; le rapprochement applicatif exact avec PostgreSQL est implémenté en lecture seule. Un arrêt brutal réel après le PUT S3 et avant l'append PostgreSQL est maintenant testé : la version retenue reste lisible et est détectée par l'inventaire. La reprise automatique de cette écriture et la restauration cohérente restent à prouver. Aucune garantie WORM globale n'est revendiquée avant ces tests.

## Décision

1. **Le bucket de nouveaux enregistrements est créé avec Object Lock activé dès sa création.** Le versioning doit être actif. Le démarrage refuse de considérer le bucket prêt si Object Lock ou le versioning ne sont pas activés. La vérification est non destructive : un redémarrage ne doit jamais recréer ni réinitialiser un bucket existant.

2. **La rétention par défaut utilise exclusivement le mode `COMPLIANCE`.** La durée est une configuration explicite de déploiement, exprimée en jours et validée au démarrage. Aucun mode `GOVERNANCE`, droit de bypass ou fallback sans rétention n'est accepté pour le bucket de production. Le choix de la durée réglementaire appartient à l'exploitant ; le logiciel ne prétend pas définir une durée légale universelle.

3. **Le Video Recorder ne gère pas les politiques de verrouillage.** Son identité conserve les droits nécessaires à la lecture, l'écriture et la liste des objets de son bucket, ainsi que la lecture de la configuration et de la rétention des versions. Elle ne reçoit aucun droit de modification de la configuration Object Lock, de réduction de rétention, de legal hold ou de bypass. L'identité distincte `recording-provisioner` ne reçoit que `GetBucketObjectLockConfiguration` et `PutBucketObjectLockConfiguration` : aucun droit de lecture/écriture d'objet, de suppression ou de bypass. Cette séparation est importante avec SeaweedFS : `Read:<bucket>` autorise également la lecture des objets ; le provisionneur ne reçoit donc pas cette permission. La protection effective contre la suppression anticipée est assurée par le stockage, et non par une convention applicative.

4. **Chaque segment est lié à une version S3 précise.** Le Video Recorder enregistre le `VersionId` retourné par le stockage dans `video_recording_segments`. Le replay lit cette version précise, puis vérifie l'empreinte chiffrée et le manifeste de session avant restitution. Une réponse d'écriture sans identifiant de version, ou une lecture de version introuvable, est une erreur durable : aucun fallback vers la dernière version de la clé n'est permis.

5. **Les clés d'objets restent uniques et déterministes par session/segment.** Les retries d'ingestion doivent être idempotents au niveau applicatif et ne doivent jamais faire pointer une ligne PostgreSQL existante vers une version différente sans vérification de digest. Une version créée mais non référencée après un crash est un objet orphelin : elle reste verrouillée jusqu'à expiration de sa rétention et est traitée par un rapprochement explicite, jamais par une suppression opportuniste du Recorder.

6. **Le bucket existant non verrouillé n'est pas converti en place.** Object Lock étant activé à la création du bucket, une installation existante conserve son bucket historique. Le déploiement provisionne un nouveau bucket verrouillé, vérifie ses capacités, puis bascule les nouvelles écritures. Les objets historiques sont qualifiés `legacy-unlocked` tant qu'ils n'ont pas fait l'objet d'une migration explicitement conçue et vérifiée ; ils ne sont jamais présentés rétroactivement comme protégés par WORM. Aucun effacement automatique de l'ancien bucket n'est introduit par cette décision.

7. **La suppression après échéance est séparée de l'ingestion et du replay.** Le Video Recorder ne supprime jamais les objets. Un futur mécanisme de purge doit vérifier l'expiration effective de chaque version, l'absence de legal hold, les exigences de conservation et l'autorisation dédiée ; il doit émettre un événement d'audit signé avant toute suppression. Ce mécanisme fait l'objet d'un incrément et de tests distincts.

8. **La portée de la garantie est explicitée.** Object Lock protège les versions via l'API S3 contre les opérations S3 couvertes par le mode Compliance pendant la période configurée. Il ne protège pas contre un administrateur root de l'hôte qui contrôle directement les volumes SeaweedFS, une destruction physique, une corruption du support ou une compromission de la chaîne de livraison. Les sauvegardes et restaurations doivent préserver les métadonnées de version et leurs objets correspondants.

## Vérifications obligatoires avant activation

- Tester sur l'image exacte `chrislusf/seaweedfs:4.56` épinglée dans Compose : création d'un bucket verrouillé, versioning, configuration de rétention Compliance, lecture de cette configuration après redémarrage et comportement d'une seconde exécution du provisionnement.
- Prouver qu'un `DeleteObject` simple, un `DeleteObject` avec `VersionId`, un overwrite par `PutObject`, un `CopyObject`, un multipart upload et un bypass Governance ne permettent pas de retirer ou remplacer une version protégée avant échéance. Distinguer explicitement le delete marker de la suppression physique d'une version.
- Prouver que l'identité réelle `video-recorder` ne peut ni modifier la configuration Object Lock, ni raccourcir la rétention, ni poser un bypass, ni supprimer une version Compliance.
- Tester les réponses S3 et les `VersionId` réellement retournés, leur persistance PostgreSQL, le replay par version exacte, les retries, les crashs entre écriture objet et commit PostgreSQL, et les objets orphelins.
- Restaurer un jeu de données dans une instance isolée et vérifier les versions, les empreintes, les manifestes et les checkpoints avant de déclarer la restauration valide.
- Exécuter les mêmes tests négatifs sur la version SeaweedFS réellement déployée ; toute divergence avec l'API S3 attendue bloque l'activation WORM.

## Conséquences

- (+) Une version vidéo référencée ne peut plus être remplacée silencieusement par une lecture de la dernière version de sa clé ; le replay vise la version persistée dans PostgreSQL.
- (+) Pour les opérations effectivement testées sur l'image épinglée, un Recorder compromis ne peut pas lever le verrou Compliance ni supprimer une version avant l'échéance par l'API S3.
- (+) La rétention est attachée à chaque version stockée et ne dépend pas d'un job de purge qui serait disponible en continu.
- (+) **Mesuré sur le digest SeaweedFS 4.56 épinglé** : création d'un bucket avec `-withLock`, vérification de `Versioning: Enabled` et `Object Lock: Enabled`, configuration et relecture d'une rétention par défaut `COMPLIANCE` de 365 jours.
- (+) **Mesuré sur le digest SeaweedFS 4.56 épinglé** : l'identité provisionneur ne peut ni lire ni écrire les objets ; l'identité Recorder ne peut pas modifier la configuration Object Lock, supprimer le bucket ou contourner la rétention. La suppression d'une version protégée est refusée, y compris avec l'en-tête Governance bypass.
- (+) **Mesuré sur le digest SeaweedFS 4.56 épinglé** : un overwrite crée un nouveau `VersionId` sans détruire la version précédente ; un DELETE sans `VersionId` crée un delete marker, mais les versions protégées restent lisibles par leur identifiant exact.
- (+) **Résolution d'un commit PostgreSQL ambigu** : après une erreur d'append, le Recorder relit la séquence et n'accepte le commit que si clé, `VersionId`, bornes et SHA-256 correspondent exactement. Les tests couvrent un COMMIT effectif dont la réponse est perdue.
- (−) **La validation WORM reste partielle** : reprise automatique d'une écriture après crash et persistance/replay PostgreSQL sur une vraie restauration restent à tester avant une revendication de conformité globale.
- (−) Un bucket existant ne peut pas être transformé en bucket Object Lock ; la migration et la qualification des enregistrements historiques exigent une procédure séparée.
- (−) Le versioning augmente le volume stocké ; les versions non courantes et objets orphelins ne peuvent pas être supprimés avant expiration de leur verrou.
- (−) Une rétention trop courte peut contrevenir aux obligations de conservation ; une rétention trop longue augmente le coût et peut empêcher une suppression légitime. Le choix doit être explicite par installation.
- (−) Le mode Compliance ne protège pas contre la destruction ou l'altération directe des fichiers de données par un administrateur de l'hôte ou contre la perte physique du stockage.
- (−) Les archives d'audit et le fichier d'ancres ne sont pas couverts par cette décision. Ils restent soumis aux exigences d'ADR-0028/0032 et à un stockage externe en ajout seul/WORM ; leur intégration à un stockage objet et les politiques de crypto-shredding nécessitent une décision distincte.
- (−) Les legal holds, la purge après échéance, le crypto-shredding et les procédures réglementaires de gel de conservation ne sont pas implémentés par cet ADR.

## État des vérifications

| Vérification | État | Preuve / limite |
|---|---|---|
| Création initiale avec Object Lock et versioning | Validée | Smoke test sur l'image et le digest épinglés ; garde de démarrage SeaweedFS relit les deux états. |
| Configuration par défaut `COMPLIANCE` et vérification de la durée | Validée | Test S3 réel ; une politique existante différente est refusée sans modification. |
| Séparation des identités provisionneur / Recorder | Validée | Test IAM réel : provisionneur sans accès aux objets ; Recorder sans droit de configuration Object Lock ni de bypass. |
| Suppression par clé, suppression de version, bypass, overwrite | Validée | Test S3 réel ; delete marker distingué de la suppression de version. |
| Lecture par `VersionId` et intégrité SHA-256 du segment | Validée au niveau S3 | Test réel des versions et des octets ; la chaîne PostgreSQL complète est couverte par les tests du Video Recorder. |
| `CopyObject` et multipart upload | Validé | Test réel sur SeaweedFS 4.56 : copie depuis un VersionId explicite, nouveau VersionId, lecture exacte et rétention COMPLIANCE ; upload multipart de 17 MiB, nouveau VersionId, lecture exacte et rétention COMPLIANCE. |
| Restauration cohérente PostgreSQL + objets S3 + manifestes + checkpoints | À tester | Exigence bloquante avant activation WORM en production. |
| Commit PostgreSQL ambigu après réponse réseau perdue | Validé au niveau applicatif | Relecture de la séquence et comparaison stricte clé/VersionId/bornes/SHA-256 ; test commit-effectif puis erreur simulée. |
| Inventaire des versions S3 et rapprochement exact PostgreSQL | Implémenté, tests réels | `ListObjectVersions` SeaweedFS 4.56, y compris delete markers ; comparaison en lot `(ObjectKey, VersionId)` ; rapport borné et fail-closed, sans mutation. Les lignes historiques sans `VersionId` sont isolées et ne sont jamais classées comme orphelines. CLI exécutée de bout en bout sur PostgreSQL 16 + SeaweedFS 4.56 ; tests PostgreSQL et S3 réels. |
| Crash réel après PUT S3 et avant append PostgreSQL | Validé sur PostgreSQL 16 + SeaweedFS 4.56 | Sous-processus tué par SIGKILL après le PUT et la synchronisation du marqueur de test ; segment SQL absent ; version S3 exacte retrouvée par l'inventaire. |
| Reprise automatique d'une écriture interrompue | À concevoir | Le scanner signale l'objet orphelin mais ne le rattache ni ne le rejoue automatiquement ; aucune suppression n'est autorisée. |

## Alternatives envisagées

- **Garder uniquement les HMAC, manifestes et checkpoints d'ADR-0218** : ils détectent des altérations mais ne préservent pas un objet supprimé ; insuffisant.
- **Utiliser `GOVERNANCE`** : un acteur disposant du droit de bypass peut lever la protection ; incompatible avec l'objectif de non-contournement par l'identité applicative.
- **Faire appliquer la rétention uniquement par le Video Recorder** : le service qui écrit pourrait aussi supprimer, et un bug ou un compromis annulerait la garantie ; écarté.
- **Activer Object Lock sur le bucket existant** : non supporté par le modèle S3 Object Lock retenu, qui exige l'activation lors de la création ; écarté.
- **Déclarer le stockage WORM sans tests contre le binaire épinglé** : une compatibilité S3 nominale ne prouve pas l'application de la rétention sur tous les chemins de suppression/réécriture ; écarté.
