# ADR-0225 — Une décision d'accès s'explique, et une politique s'essaie avant d'être créée

**Statut** `Accepté, mis en œuvre` · proposé et accepté le 24 décembre 2026 par le propriétaire du projet (« Accepter ADR-0225 »), avec les cinq propositions de fin de document. **Incrément (a) mis en œuvre le même jour**, sauf l'évaluation unique, livrée avec (b) qui l'emploie. **Incréments (b) et (c) mis en œuvre le même jour.**

**Contexte** — GAP-017. Quand un accès est refusé, ou accordé à tort, personne ne peut dire quelle politique en est la cause sans lire la base d'Authorization.

Relevé le 24 décembre 2026 sur `main`, par un essai jetable sur le service et PostgreSQL, sauf mention « lu » :

- **La réponse ne nomme qu'une politique, au hasard de la lecture.** Deux `deny` couvrent la même question : seul le premier lu est cité, et la requête n'a pas d'ordre. Un administrateur corrige l'un et découvre l'autre ensuite. Pour un `allow`, rien n'est nommé.
- **Le nom de cette politique va à l'utilisateur refusé.** `403 access denied: explicit deny policy matched: gel incident 42`. Le service le rend ainsi à la création d'une politique ; le Vault et le Session Broker recopient la même raison dans leurs `403` (lu). ADR-0131 avait pourtant écarté de montrer les politiques à l'appelant.
- **Aucune route ne lit les politiques.** `GET /policies` est dans `openapi.yaml`, mais la Gateway répond `405` (lu). L'Admin UI le dit elle-même : elle sait créer une politique, pas les montrer.
- **Créer une politique n'est pas écrit à l'audit** (lu) : Authorization n'a pas de client d'audit. Le geste qui donne tous les autres droits ne laisse donc de trace que dans sa propre table (`created_by`).
- **Une politique peut verrouiller la plateforme pour toujours.** Un administrateur crée `deny` `*` / `*` sur son propre rôle : `201`. Toute création suivante répond `403`, y compris la réparation. L'amorçage ne rejoue pas, car la table n'est pas vide. Comme aucune route ne retire une politique, il ne reste que SQL.
- **Un effet mal écrit passe pour une panne** : `"effect": "Allow"` donne `503`, « une dépendance est indisponible ».

L'analyse plaçait cet ADR après GAP-006 (conditions de contexte). Ce n'est pas nécessaire : le modèle actuel a déjà besoin d'être expliqué, et de futures conditions s'ajouteront à la même explication.

Invariants touchés : ADR-0010 (appelants), ADR-0017 (réduire un accès n'attend pas l'audit), ADR-0043 (ce qu'un client lit), ADR-0114 (ressource et action), ADR-0131 (une capacité n'est pas une autorisation), ADR-0191 (break-glass nommé), ADR-0223 (un `deny` coupe des sessions ouvertes), ADR-0229 (lecture d'un compte).

**Décision**

*Expliquer*

1. **`POST /policies/explain`** prend une ressource et une action exactes, et **soit** un utilisateur, **soit** une liste de 1 à 32 rôles. Elle rend :
   - `allowed`, et `outcome` : `allowed`, `denied_by_policy` ou `no_policy` ;
   - les rôles pris en compte ;
   - **toutes** les politiques de ces rôles qui couvrent la question, 100 au plus, les décisives d'abord, avec leur nombre total. Chacune dit ce qu'elle y fait :

   | Effet sur la réponse | Sens |
   |---|---|
   | `decides` | c'est elle, ou l'une de celles, qui donne la réponse |
   | `overridden` | un `allow` annulé par un `deny` |
   | `inert` | un `allow` large qui n'ouvre pas le break-glass, faute de le nommer (ADR-0191) |

2. **Une seule règle.** L'explication et `CheckAccess` sortent de la même fonction d'évaluation ; l'une rend le détail, l'autre le oui ou le non. Un test tire des politiques et des questions au hasard et exige la même réponse des deux.
3. **Pour un utilisateur**, la Gateway lit ses rôles **actuels** dans Authentication, par la route d'ADR-0229. Il faut donc aussi `directory:user:read`. Un compte désactivé est signalé (`userActive: false`) : la réponse des politiques est rendue, mais il n'entre pas.

*Essayer*

4. **`POST /policies/simulate`** prend une politique candidate, celle du formulaire, et 0 à 100 questions (rôles, ressource, action). **Rien n'est écrit dans les politiques.** Elle rend :
   - `refusal` : le motif pour lequel la création la refuserait, s'il y en a un, par les mêmes contrôles ;
   - `redundant` : une politique du même rôle et de même effet couvre déjà tout ce qu'elle couvre ;
   - `overlaps` : les politiques d'effet contraire qui se croisent avec elle, donc ce qu'elle retire (`deny`) ou ce qui lui résiste (`allow`). Celles d'un autre rôle sont à part : elles ne comptent que pour qui porte les deux ;
   - pour chaque question, la réponse avant et après.
5. **L'écran prévient** qu'un `deny` coupe aussi les sessions ouvertes qu'il atteint (ADR-0223), et qu'une politique ne se retire pas aujourd'hui.

*Lire*

6. **`GET /policies`** est servie, comme le contrat l'annonce : 50 par page, 100 au plus, filtres exacts `role` et `effect`, ordre stable. Aucun filtre inconnu n'est ignoré (`400`).
7. **Un droit pour les trois lectures** : `authz:policy:read` sur `authz:policy-admin`. Elles montrent la même chose. La politique d'amorçage ne le contient pas ; l'administrateur se le donne par une politique, puisqu'il peut en créer.
8. **Chaque lecture est écrite à l'audit avant d'être rendue**, sinon `503` : `authz.policies_read`, `authz.decision_explained`, `authz.policy_simulated`, avec l'acteur du jeton, les filtres ou la question, et des nombres. Pour une simulation : le rôle, les motifs et l'effet de la candidate.

*Réparer ce que l'explication a montré*

9. **Créer une politique est audité** : `authz.policy_created`, avec rôle, motifs, effet et nom ; un refus de droit l'est aussi. Même partage qu'en ADR-0229 : un `allow` est écrit **avant** (audit muet : `503`, rien n'est créé) ; un `deny` est **dû**, écrit dans la transaction puis envoyé jusqu'à acceptation, car une panne de l'audit ne doit pas empêcher de couper un accès. Authorization devient un appelant de `emit-event`.
10. **Une politique qui retirerait à son auteur le droit d'en créer est refusée** (`409`). Un effet autre que `allow` ou `deny` donne `400`.
11. **Le refus ne nomme plus la politique.** `decision_reason` devient « une politique explicite refuse cet accès », sans nom, pour tous les services. Le nom se lit dans l'explication, avec le droit de la lire.

*Ce qui n'est pas repris de la proposition*

12. **Pas de `GET /me/access`.** L'appelant a déjà `GET /me/accounts` (ADR-0161) et `GET /auth/me/capabilities` (ADR-0131). Une route de plus lui montrerait les politiques, ce qu'ADR-0131 a écarté.

**Refusé**

- Question avec un joker, rôles et utilisateur ensemble, champ inconnu, corps de plus de 64 Kio : `400`.
- Politiques illisibles, Authentication ou audit muets : `503`, aucune explication partielle.
- Routes internes ouvertes à la Gateway seule (ADR-0010). Les autres services gardent `check-access`, sans détail.

**Conséquences attendues** (rien n'est encore mesuré, sauf mention)

- (+) Une question de support trouve sa réponse sans accès à la base.
- (+) L'auteur d'une politique voit ce qu'elle change avant de la créer, et ne peut plus se fermer la porte.
- (+) Coût faible : 100 questions sur 10 000 politiques en mémoire prennent 26 ms avec l'évaluation actuelle (mesuré une fois ici, sans le temps de lecture en base).
- (−) **L'explication est celle des politiques, pas de la session.** L'approbation, l'épinglage de la cible, le break-glass, les quotas et le second facteur se décident ailleurs : « autorisé » ne veut pas dire que la session s'ouvrira. L'écran le dit.
- (−) Elle parle de maintenant. Un refus d'hier s'explique avec les politiques et les rôles d'aujourd'hui.
- (−) Le jeton en cours peut porter moins de rôles que le compte : un rôle gagné attend la connexion suivante (ADR-0229).
- (−) Authorization ne connaît pas les comptes : une question sur un compte qui n'existe pas reçoit une réponse.
- (−) `simulate` ne compte ni les utilisateurs ni les sessions touchés.
- (−) `authz:policy:read` montre toute la carte des droits. À donner comme un droit d'administration.
- (−) Le point 10 protège l'auteur, pas ses collègues : un `deny` peut encore retirer ce droit à tous les autres.
- (−) Un client qui lirait le nom de la politique dans un `403` ne le trouvera plus. L'Admin UI et la CLI seront vérifiées à l'incrément (a).
- (−) Une politique créée par erreur ne se retire toujours pas (question 4).

**Alternatives envisagées**

- **Enrichir `check-access`** : une route de moins, mais le détail partirait vers six services qui n'en ont pas besoin, puis dans leurs `403`.
- **Expliquer depuis la Gateway ou le navigateur**, avec la liste des politiques : une seconde règle d'évaluation, qui finirait par diverger.
- **Garder l'explication de chaque refus passé** : répond à « pourquoi hier ? », mais écrit la carte des droits dans l'audit à chaque refus.
- **Simuler un jeu complet de politiques** : utile avec des versions de politiques (GAP-006). L'API ne crée aujourd'hui qu'une politique à la fois.
- **Un moteur externe (OPA, Cedar)** : son explication vient avec son langage, donc une nouvelle dépendance et une réécriture des politiques.

**Découpage**

- **(a)** Réparer : audit de la création, refus du verrouillage et d'un effet inconnu, raison sans nom, évaluation unique.
- **(b)** Lire : `GET /policies`, `explain`, `simulate`, avec droits, audit et parcours sur processus réels en mTLS.
- **(c)** Admin UI, onglet `Politiques` : liste, « Pourquoi cet accès ? », essai avant création.

**Décidé par le propriétaire** (24 décembre 2026 : les cinq propositions sont retenues)

1. Auditer la création d'une politique, avec un `allow` refusé si l'audit est muet. *Proposé : oui.*
2. Ne plus nommer la politique dans un refus. *Proposé : oui ; l'utilisateur garde « refusé par une politique explicite ».*
3. Refuser une politique qui retire à son auteur le droit d'en créer. *Proposé : oui.*
4. Retirer une politique : dans cet ADR, ou dans le sien ? *Proposé : le sien, juste après. Retirer un `deny` rend un accès, ce qui demande ses propres règles (second facteur, audit avant l'effet, sessions).*
5. Abandonner `GET /me/access`. *Proposé : oui.*
