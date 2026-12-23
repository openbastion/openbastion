# ADR-0230 — Les points de contrôle et les archives d'audit sont signés par Transit et copiés dans un stockage verrouillé

**Statut** `Accepté` · 23 décembre 2026 · accepté par le propriétaire du projet le même jour (« Accepter ADR-0230 »), avec les quatre propositions en fin de document. **Mis en œuvre le même jour** : fondations, points `head`, puis archives copiées et signées. Voir « Mise en œuvre » en fin de document.

**Contexte** — GAP-005. ADR-0219 verrouille les enregistrements vidéo et exclut les archives d'audit et le fichier d'ancres. Pour ceux-là, ADR-0028 et ADR-0032 demandent un support en ajout seul, sans le fournir.

Relevé dans le code le 23 décembre 2026 :

- Ancres et points de contrôle d'archive vivent dans **un seul fichier local** (`AUDIT_ANCHOR_FILE`), et les archives dans un répertoire local (`AUDIT_ARCHIVE_DIR`).
- Chaque ancre a son MAC, mais rien ne relie une ancre à la précédente. **Mesuré** par une sonde non livrée (vrai fichier d'ancres, six événements ancrés) :

  | Ce qui est tronqué, sans détenir la clé | `verify-chain` |
  |---|---|
  | la fin de la base | refus, l'ancre 3 est nommée |
  | la fin de la base **et** du fichier d'ancres | **accepté**, avant comme après un redémarrage |

- Une fois un mois archivé, la base ne l'a plus : **supprimer le fichier d'archive détruit la preuve**. Le SHA-256 du point de contrôle dit qu'elle manque, il ne la rend pas.
- Vérifier une archive (`verify-archive`, ADR-0192) demande la clé HMAC de la chaîne. **Qui peut vérifier peut donc fabriquer** : on ne peut pas remettre cette clé à un auditeur externe.
- `pkg/transit` sait chiffrer et déchiffrer, pas signer. Le client S3 vit dans le Video Recorder.

Invariants touchés : ADR-0027 (clé de chaîne), ADR-0028 (ancres, instance unique, l'ancrage ne bloque pas l'audit), ADR-0032 (ordre de l'archivage), ADR-0192 (vérification hors ligne), ADR-0219 (bucket Compliance).

**Décision**

1. **Une seconde preuve, distante, en plus de la locale.** Le fichier d'ancres, sa période de 60 s et son format ne changent pas. L'Audit Service publie en plus des *points distants* dans un bucket dédié, distinct de celui des vidéos, sous Object Lock `COMPLIANCE` et versioning, comme ADR-0219.
2. **Deux sortes de points distants, une seule série.**
   - `head` : l'identifiant et le hash du dernier événement que **ce processus** a écrit (règle 2 d'ADR-0028), toutes les 300 s par défaut (de 60 à 3600), et seulement si la tête a avancé.
   - `archive` : tous les champs du point de contrôle d'ADR-0032, dont le SHA-256 de l'archive.
   - Chaque point porte un numéro qui se suit, sa date et **l'empreinte du point précédent**. Un point retiré ou réordonné se voit.
3. **Signature Ed25519 par Transit**, avec une clé `ed25519` non exportable, réservée à cet usage et distincte de toute clé de chiffrement.
   - Le contenu signé est canonique : étiquette `openbastion.audit.remote-checkpoint.v1`, puis chaque champ précédé de sa longueur.
   - Le jeton de l'Audit Service n'a que `update` sur `transit/sign/<clé>` : il ne peut ni lire, ni faire tourner, ni supprimer la clé.
   - Les clés publiques, une par version, arrivent par un fichier que l'administrateur exporte, jamais par la réponse de Transit. Le service vérifie avec elles chaque signature reçue avant de l'écrire.
4. **L'archive elle-même est copiée, avant de quitter la base.** L'ordre d'ADR-0032 gagne deux étapes, en gras : archive locale écrite et relue → **archive déposée dans le bucket, relue par son `VersionId`, SHA-256 comparé** → **point `archive` signé et déposé** → point de contrôle local → événement `audit.archived` → suppression en base. Un échec avant la suppression laisse la base intacte ; le passage suivant reprend.
5. **Une panne ne bloque pas l'audit, mais elle bloque l'archivage.** Transit ou S3 injoignable : les événements s'écrivent toujours (règle 8 d'ADR-0028), aucun point `head` n'est publié, aucun mois ne quitte la base. Une ligne de journal par épisode, et une métrique donne l'âge du dernier point publié.
6. **Le service ne se porte jamais garant d'une base coupée.** Au démarrage, avant toute publication, il relit le dernier point valide de la série. Si l'événement nommé n'est ni en base avec le même hash, ni couvert par un point `archive`, il ne publie plus rien, le journalise, et `verify-chain` répond `409`. Tant que cette relecture n'a pas pu se faire, `verify-chain` répond `503`.
7. **Ce que vaut un objet du bucket.**
   - Un même numéro déposé deux fois avec les mêmes octets est un renvoi : accepté.
   - Un objet non signé ou mal signé est une anomalie signalée, jamais un point : qui n'a que les droits S3 ne peut pas bloquer la série.
   - **Deux contenus différents, tous deux bien signés, sous un même numéro : refus.** C'est la trace d'une réécriture par quelqu'un qui tenait l'hôte. Une nouvelle série demande un nouveau bucket, par un geste de l'administrateur.
   - Les versions sont toutes lues : un marqueur de suppression ne cache rien.
8. **Un auditeur vérifie sans secret.** `audit-service verify-checkpoints`, hors ligne et en lecture seule, prend une copie du bucket et les clés publiques. Il vérifie les signatures, la suite des points et les octets de chaque archive. Il dit « signé », jamais « chaîne vérifiée » : recalculer les hash demande encore la clé, avec `verify-archive`.
   Avec un accès PostgreSQL en lecture seule, il contrôle aussi que l'événement de chaque point non archivé est en base avec le même hash. **C'est ce contrôle, lancé depuis une autre machine, qui trahit une réécriture faite par qui tient l'hôte de l'Audit Service.**
9. **Droits S3 séparés.** L'identité de l'Audit Service lit, écrit et liste son seul bucket. Elle ne modifie ni verrou ni rétention. Une identité de provisionnement distincte les pose, avec l'outil d'ADR-0219.
10. **Facultatif, tout ou rien.** Sans configuration, rien ne change et le démarrage l'annonce. Une configuration partielle ou mal formée est fatale. La durée de rétention est obligatoire et sans défaut ; plus courte que `AUDIT_RETENTION_MONTHS` augmenté d'un mois, elle est refusée.
11. **À l'activation**, les archives déjà présentes sont vérifiées, puis copiées et signées dans l'ordre. La garantie part de ce jour, pas de la date des événements.

```mermaid
sequenceDiagram
    participant A as Audit Service
    participant D as PostgreSQL
    participant L as Fichier d'ancres
    participant T as Transit
    participant S as Bucket verrouille
    participant V as Verificateur, autre machine
    A->>D: evenement chaine (HMAC)
    A->>L: ancre locale, 60 s
    A->>T: signer le point head, 300 s
    T-->>A: signature Ed25519
    A->>A: verifier avec la cle publique
    A->>S: deposer le point numerote
    Note over A,S: archivage d'un mois
    A->>S: archive, relue et comparee
    A->>S: point archive signe
    A->>L: point de controle local
    A->>D: audit.archived, puis suppression
    V->>S: copie des points et des archives
    V->>D: hash des evenements nommes, lecture seule
```

**Qui est arrêté par quoi**

| Attaquant | Aujourd'hui | Avec cette décision |
|---|---|---|
| Écrit dans la base | vu, sauf la fenêtre de 60 s | inchangé |
| Écrit dans la base et le fichier d'ancres, sans la clé | troncature **invisible** | vue jusqu'au dernier point distant |
| Supprime une archive | preuve perdue | copie intacte jusqu'à l'échéance du verrou |
| Tient l'hôte de l'Audit Service | peut tout réécrire sans trace | peut mentir à partir de sa prise, mais ne réécrit plus le passé publié |
| N'a que les droits S3 de l'Audit Service | sans objet | ajoute des objets invalides, signalés |
| Tient l'hôte du stockage | sans objet | peut détruire la copie (limite d'ADR-0219), pas la falsifier |

**Vérifications exigées avant `Accepté, mis en œuvre`**

- Rouge avant : la double troncature mesurée plus haut, sur processus réels et PostgreSQL ; `409` ensuite, avant et après un redémarrage.
- Chaîne réécrite avec la vraie clé, depuis le début : `verify-checkpoints` la refuse depuis une autre identité.
- Point retiré, réordonné, renuméroté, signé par une autre clé, ou deux points signés sous un même numéro : chacun refusé. Marqueur de suppression et objet non signé : la série reste vérifiable.
- SeaweedFS, dans la version que la pile déploie (4.57 aujourd'hui) : suppression d'une version et contournement refusés à l'identité de l'Audit Service.
- Un vrai OpenBao, version épinglée : signature, rotation de la clé, anciens points toujours vérifiables, jeton limité à `sign`.
- S3 puis Transit arrêtés : les événements s'écrivent, aucun mois ne quitte la base, la reprise est sans trou. Arrêt brutal entre chaque étape du point 4.
- Réponse perdue après un dépôt : même numéro, mêmes octets, une seule entrée dans la série.
- Durées mesurées : un point `head`, une archive de 256 Mio, une année de points. Mutations sur chaque garantie.

**Conséquences**

- (+) Rien n'est mesuré hors du contexte ci-dessus : non mis en œuvre.
- (−) **Ce qui suit le dernier point distant reste tronquable sans trace** par qui tient la base et le fichier d'ancres : 300 s par défaut, plus toute la durée d'une panne de Transit ou de S3.
- (−) **Qui tient l'hôte peut faire signer des mensonges** à partir de ce moment : il a le jeton. La signature prouve l'origine, pas la bonne foi ; c'est le verrou qui protège le passé.
- (−) **Le bucket doit être sur une autre machine.** Avec le SeaweedFS de la pile Compose, sur le même hôte, la copie n'arrête pas qui tient cet hôte.
- (−) **Une archive verrouillée ne s'efface pas avant l'échéance**, même sur demande légale : la durée engage l'exploitant, et les événements nomment des personnes.
- (−) Passé l'échéance, rien ne purge : ce sera un autre ADR, comme pour les vidéos.
- (−) Une série dont le début a expiré se vérifie depuis le premier point présent ; l'outil dit lequel.
- (−) Jusqu'à 105 120 objets par an à 300 s. Le coût d'une vérification complète croît avec eux.
- (−) L'archive est déposée en clair pour le stockage, sous TLS : elle porte des identifiants et des noms de comptes, jamais de secret (ADR-0068). La lecture du bucket est donc un droit sensible.
- (−) L'Audit Service gagne deux dépendances réseau et reste en instance unique.

**Alternatives envisagées**

- **Copier seulement les points, pas les archives**, comme le proposait l'analyse : on saurait qu'une archive a disparu, sans pouvoir la rendre. GAP-005 resterait ouvert.
- **Chaîner les ancres du fichier local** : une fin coupée reste une suite valide. Ne ferme pas le cas mesuré.
- **Monter le fichier d'ancres sur un support WORM** : possible dès aujourd'hui, mais dépend de l'exploitant, et ne donne rien à un auditeur sans la clé.
- **Signer avec la clé HMAC de la chaîne** : qui vérifie pourrait fabriquer.
- **Une clé Ed25519 dans un fichier de l'hôte** : plus simple, mais elle se copie ; un jeton Transit se révoque, et chaque signature peut être journalisée par Transit.
- **Un journal de transparence public** : rendrait publics le rythme et l'existence de l'activité, et ajoute un tiers.
- **Un service de signature séparé** : l'hôte de l'Audit Service lui dicterait quand même quoi signer, pour un microservice de plus.
- **Bloquer l'audit si la publication échoue** : une panne de stockage couperait toutes les sessions.

**Décidé par le propriétaire le 23 décembre 2026** : les quatre propositions sont retenues.

| Question | Proposition retenue |
|---|---|
| Copier aussi les archives, et non les seuls points de contrôle ? | oui ; sans elles, une suppression se voit mais ne se répare pas |
| Accepter `minio-go` dans l'Audit Service ? Il est déjà dans le Video Recorder ; le client S3 passerait dans un `pkg/` commun | oui ; signer soi-même des requêtes S3 serait du code de sécurité maison |
| Laisser la copie distante facultative ? | oui, car elle demande Transit et un stockage séparé que toutes les installations n'ont pas |
| Période des points distants : 300 s ? | oui ; 60 s réduit la fenêtre et multiplie les objets par cinq |

**Mise en œuvre — points `head` (23 décembre 2026)**

Choix faits en codant, tous renversables :

- ~~**Avec les archives (`AUDIT_ARCHIVE_DIR`), le service refuse de démarrer**, tant que la sorte `archive` n'existe pas. Sinon l'événement du dernier point quitterait la base avec son mois, et la chaîne se lirait comme coupée.~~ Levé le même jour, section suivante.
- **Après un redémarrage**, la tête vient de la base : elle n'est signée que si toute la chaîne se vérifie.
- **Tant que la série n'a pas pu être relue**, seul `verify-chain` répond `503`. Les rapports et le journal répondent, comparés aux seules ancres locales : le point de contrôle d'un enregistrement s'écrit après la même vérification, et le point 5 interdit qu'une panne de S3 l'arrête.
- **Un bucket dont aucun point n'est vérifiable, mais où l'un nomme une version de clé absente du fichier**, bloque la publication : une série neuve signerait d'autres points sous les mêmes numéros. Un objet qui n'est pas un point ne bloque rien.
- **Une date hors de la plage des nanosecondes sur 64 bits est refusée** : elle donnerait les octets signés d'une autre date.
- **Une copie dont la fin manque ne se distingue pas d'une série qui s'arrête là** : l'outil donne la date du dernier point, à comparer à celle de la copie. Un début manquant est annoncé par `WARNING`.
- **Un inventaire porte sur un million de versions au plus** : 9 ans à 300 s, 1,9 an à 60 s. Au-delà, il faut un nouveau bucket ; les événements s'écrivent toujours, `verify-chain` répond `503`.

Mesuré le même jour, dans le conteneur de développement : vérifier une année de points (105 120, en mémoire, sans base) prend 6,8 s ; un point occupe 373 octets.

**Mise en œuvre — archives (23 décembre 2026)**

Choix faits en codant, tous renversables :

- **Un point `archive` dit si tous les points de tête d'avant nomment des événements archivés** (`heads_archived`, signé). C'est ce qui permet au point 6 de distinguer, sans relire d'archive, un événement parti avec son mois d'un événement effacé.
- **Le point se nomme `<numéro>.archive.json`**, pour retrouver la dernière archive au démarrage sans relire des mois de têtes. Le nom n'est qu'un indice : seul ce qui est signé dit la sorte. L'archive est copiée sous `archives/v1/audit-AAAA-MM.jsonl`.
- **Si la dernière archive signée n'est plus en base, le fichier d'ancres doit porter son point de contrôle**, sinon `409`. Vider ensemble la base et le fichier d'ancres se voit donc, même quand plus aucune tête signée n'est en base.
- **Une copie déjà présente avec les mêmes octets n'est pas réécrite** : chaque version occupe le bucket jusqu'à son échéance. Une archive s'envoie en une seule requête.
- **`S3_RETENTION_DAYS` doit valoir au moins 31 × (`AUDIT_RETENTION_MONTHS` + 1)** : un mois compté à 31 jours.
- **À l'activation**, les plus anciennes archives peuvent manquer (fin de durée légale). Une archive absente après une archive présente ou déjà signée arrête tout. Aucune n'est copiée avant que toutes soient vérifiées.
- **Points coupés, puis remis, avec un mois archivé entre les deux** : `verify-chain` peut répondre `409` jusqu'à ce que ces archives soient signées, au premier passage qui suit le démarrage.

Vérifié : l'arrêt avant et après chacune des douze étapes de deux archivages, en mémoire ; sur processus réels et PostgreSQL, `SIGKILL` pendant la copie et pendant le dépôt du point, réponse perdue comprise ; stockage puis Transit arrêtés. Aucun mois ne quitte la base, et la reprise ne laisse ni trou ni doublon.

Mesuré le même jour, dans le conteneur de développement, face à un serveur S3 factice sur la même machine : un point `head` prend 1,3 ms (médiane de 200 ; 2,2 ms au 95e centile), signature locale et PostgreSQL compris ; une archive de 254 Mio (585 000 événements) est copiée et relue en 0,8 s, et vérifiée hors ligne en 3,4 s. Ces durées ne comptent ni réseau ni Transit.
