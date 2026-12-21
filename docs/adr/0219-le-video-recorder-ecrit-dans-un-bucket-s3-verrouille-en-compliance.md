# ADR-0219 — Le Video Recorder écrit dans un bucket S3 verrouillé en mode Compliance

**Statut** `Accepté` · 21 décembre 2026 · accepté explicitement par le propriétaire du projet le 21 décembre 2026 ; implémentation autorisée sous réserve des critères de preuve ci-dessous.

## Contexte

ADR-0070 chiffre les segments vidéo avant leur écriture dans un stockage S3-compatible, puis conserve dans PostgreSQL leurs métadonnées et leur empreinte. ADR-0187 a réduit les droits S3 du Video Recorder à `Read`, `Write` et `List` sur son seul bucket. Cette séparation empêche le Recorder de créer ou de supprimer un bucket, mais `Write` lui permet toujours d'écraser ou de supprimer les objets de son propre bucket.

ADR-0218 ajoute une chaîne cryptographique par session, un manifeste vidéo et des checkpoints externes vérifiés avant le replay. Ces mécanismes détectent une altération ou un désaccord entre les données et les preuves ; ils ne préservent pas un objet qu'un acteur autorisé à écrire dans le bucket peut supprimer.

La limite est déjà explicitement relevée dans ADR-0187 et `docs/security/known-limitations.md`. Le dépôt épingle SeaweedFS 4.56 dans Compose. Un smoke test isolé, exécuté contre le digest épinglé `sha256:01e431db4f26c46be5c9a038e52931e7a067066b4d1fa3cbf08f720481f8466d`, a confirmé que `s3.bucket.create -withLock` active Object Lock et le versioning, et qu'une seconde création refuse le bucket existant sans désactiver ces propriétés. Ce test ne couvre pas encore les opérations S3 de rétention, d'overwrite et de suppression ; leur sémantique effective reste à prouver avant toute revendication WORM.

## Décision proposée

1. **Le bucket de nouveaux enregistrements est créé avec Object Lock activé dès sa création.** Le versioning doit être actif. Le démarrage refuse de considérer le bucket prêt si Object Lock ou le versioning ne sont pas activés. La vérification est non destructive : un redémarrage ne doit jamais recréer ni réinitialiser un bucket existant.

2. **La rétention par défaut utilise exclusivement le mode `COMPLIANCE`.** La durée est une configuration explicite de déploiement, exprimée en jours et validée au démarrage. Aucun mode `GOVERNANCE`, droit de bypass ou fallback sans rétention n'est accepté pour le bucket de production. Le choix de la durée réglementaire appartient à l'exploitant ; le logiciel ne prétend pas définir une durée légale universelle.

3. **Le Video Recorder ne gère pas les politiques de verrouillage.** Son identité conserve les droits minimaux d'ADR-0187 pour lire, écrire et lister les objets de son bucket. Elle ne reçoit aucun droit d'administration du bucket, de modification de la configuration Object Lock, de réduction de rétention, de legal hold ou de bypass. La protection effective contre la suppression anticipée doit être assurée par le stockage, et non par une convention applicative.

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
- (+) Le Recorder compromis ne peut pas lever le verrou Compliance ni supprimer une version avant l'échéance par l'API S3, si les tests de conformité de l'implémentation SeaweedFS épinglée passent.
- (+) La rétention est attachée à chaque version stockée et ne dépend pas d'un job de purge qui serait disponible en continu.
- (+) **Mesuré sur le digest SeaweedFS 4.56 épinglé** : création d'un bucket avec `-withLock` puis relecture de `Versioning: Enabled` et `Object Lock: Enabled` ; une seconde création du même bucket est refusée (`already exists`) et les deux propriétés restent activées. Le test est un smoke test de provisionnement, pas une preuve d'application de la rétention sur les opérations d'objets.
- (−) **Aucune garantie WORM complète n'est revendiquée à ce stade** : cet ADR est proposé et les tests obligatoires de rétention, de suppression, d'overwrite et de restauration ne sont pas encore exécutés contre SeaweedFS 4.56.
- (−) Un bucket existant ne peut pas être transformé en bucket Object Lock ; la migration et la qualification des enregistrements historiques exigent une procédure séparée.
- (−) Le versioning augmente le volume stocké ; les versions non courantes et objets orphelins ne peuvent pas être supprimés avant expiration de leur verrou.
- (−) Une rétention trop courte peut contrevenir aux obligations de conservation ; une rétention trop longue augmente le coût et peut empêcher une suppression légitime. Le choix doit être explicite par installation.
- (−) Le mode Compliance ne protège pas contre la destruction ou l'altération directe des fichiers de données par un administrateur de l'hôte ou contre la perte physique du stockage.
- (−) Les archives d'audit et le fichier d'ancres ne sont pas couverts par cette décision. Ils restent soumis aux exigences d'ADR-0028/0032 et à un stockage externe en ajout seul/WORM ; leur intégration à un stockage objet et les politiques de crypto-shredding nécessitent une décision distincte.
- (−) Les legal holds, la purge après échéance, le crypto-shredding et les procédures réglementaires de gel de conservation ne sont pas implémentés par cet ADR.

## Alternatives envisagées

- **Garder uniquement les HMAC, manifestes et checkpoints d'ADR-0218** : ils détectent des altérations mais ne préservent pas un objet supprimé ; insuffisant.
- **Utiliser `GOVERNANCE`** : un acteur disposant du droit de bypass peut lever la protection ; incompatible avec l'objectif de non-contournement par l'identité applicative.
- **Faire appliquer la rétention uniquement par le Video Recorder** : le service qui écrit pourrait aussi supprimer, et un bug ou un compromis annulerait la garantie ; écarté.
- **Activer Object Lock sur le bucket existant** : non supporté par le modèle S3 Object Lock retenu, qui exige l'activation lors de la création ; écarté.
- **Déclarer le stockage WORM sans tests contre le binaire épinglé** : une compatibilité S3 nominale ne prouve pas l'application de la rétention sur tous les chemins de suppression/réécriture ; écarté.
