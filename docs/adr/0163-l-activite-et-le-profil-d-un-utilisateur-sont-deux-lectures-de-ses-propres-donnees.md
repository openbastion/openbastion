# ADR-0163 — L'activité et le profil d'un utilisateur sont deux lectures de ses propres données

**Statut** `Accepté` · 5 décembre 2026 · proposé le 5 décembre 2026 (#388), accepté par le propriétaire du projet le 5 décembre 2026 (« Accepté ADR-0163 »). Mise en œuvre complète le 5 décembre 2026 (incréments 2 à 6, #389 à #393).

**Contexte**

- **La demande.** Le lot UP-06 d'[ADR-0075](0075-architecture-du-user-portal-et-socle-frontend-partage.md) (§ 4, § 9) prévoit, dans le User Portal :
  - une rubrique *activité*, « limitée aux événements que l'API lui permet de consulter » ;
  - une rubrique *profil*, faite des « informations d'identité exposées par les API prévues » et de l'état du second facteur.
  - Les approbations d'UP-06 sont livrées (#383). Le propriétaire a donné son « Go UP-06 activité et profil » le 5 décembre 2026.
- **Ce que l'API publique offre aujourd'hui**, constaté le 5 décembre 2026 :
  - `GET /audit/events` figure dans `openapi.yaml`, mais la Gateway n'enregistre aucune route de ce nom (déjà constaté par ADR-0160). Et ce serait une recherche dans tout le journal, réservée à l'audit.
  - `GET /auth/me` figure aussi dans `openapi.yaml` (schéma `User`), sans route à la Gateway.
  - Le portail ne connaît de l'utilisateur que les revendications de son jeton (`sub`, `username`, `roles`, `exp`).
  - Aucune route publique ne dit à un utilisateur quel second facteur protège son compte.
- **Ce que le système sait déjà.**
  - **La chaîne d'audit nomme l'acteur par son identifiant**, celui du `sub` du jeton :
    - `auth.login*` et `auth.mfa_*` : l'utilisateur (`u.ID`) ;
    - les demandes de session : le demandeur (`RequestedBy`) ;
    - une décision d'approbation, acceptée ou refusée : l'approbateur (`decidedBy`), avec la session du demandeur comme ressource.
  - **Une connexion refusée** s'écrit `auth.login_refused` avec un acteur vide, `resourceType = login` et le nom tapé, borné, comme `resourceId`. Ces refus sont soumis à un budget par nom (ADR-0020) : au-delà, ils ne sont plus écrits jusqu'à ce que le budget se reconstitue.
  - **Un événement porte ses détails**, qui peuvent nommer une adresse, un ticket ou un autre utilisateur, par exemple l'approbateur d'une demande.
  - **Le patron d'une projection d'audit** existe : ADR-0160 calcule un rapport dans l'Audit Service, sur la chaîne vérifiée (liens, HMAC, ancres, archives), et répond `503` plutôt qu'un résultat partiel. ADR-0123 (`Proposé`) demande que toute projection publique soit allowlistée, bornée et `no-store`.
  - **L'Authentication Service** connaît, pour un utilisateur, son nom, son nom affiché, sa source d'identité, ses rôles, son état (actif ou désactivé), et ses clés de sécurité avec leur date de création et de dernière utilisation (ADR-0065, ADR-0066).
- **Le précédent du self-service.** ADR-0161 a décidé `GET /me/accounts` et `GET /me/sessions`. L'identité vient du jeton vérifié, jamais d'un paramètre. Aucune permission n'est demandée pour lire ce qui est à soi. Ces lectures ne sont pas auditées.

**Décision**

1. **Deux lectures publiques, sous `/me/`, comme ADR-0161.**
   - `GET /me/activity` : les événements de la chaîne d'audit qui concernent l'appelant.
   - `GET /me/profile` : son identité et l'état de son second facteur.
   - L'identité est toujours celle du jeton vérifié. La Gateway refuse tout paramètre autre que ceux listés ci-dessous (`400`).
   - Aucune permission n'est demandée : on lit ce qui est à soi. Comme `/me/sessions`, ces lectures ne sont pas auditées (renversable : l'audit d'une lecture ajoute un événement à chaque visite de la page).
2. **`GET /me/activity`, ce qui est rendu.**
   - **Les événements dont l'acteur est l'appelant**, c'est-à-dire dont `actor_id` est le `sub` du jeton.
   - **Les connexions refusées sous son nom de connexion** : `auth.login_refused` dont `resourceType = login` et dont `resourceId` est exactement le `username` du jeton. C'est la question « quelqu'un a-t-il essayé mon compte ? ». Le portail dit que ces refus sont soumis à un budget, donc qu'ils n'y sont pas tous.
   - **Projection fermée**, par événement : `id`, `at`, `action`, `result` (`success` ou `failure`), `resourceType`, `resourceId`.
     - Les détails ne sont jamais rendus : ni adresse, ni ticket, ni autre identité, ni empreinte.
     - Le `resourceId` d'un événement dont l'appelant est l'acteur est un objet sur lequel il a agi lui-même : sa session, la demande d'autrui qu'il a décidée, un compte qu'il a administré. Celui d'une connexion refusée est son propre nom.
   - **Ce qui n'y est pas**, et que le portail dit : les gestes d'autrui sur ses objets, quand l'acteur est quelqu'un d'autre. Par exemple, la décision d'un approbateur sur sa demande, ou un administrateur qui termine sa session. L'état de ses demandes et de ses sessions reste lisible dans « Mes demandes » et « Mes sessions » (ADR-0161).
3. **`GET /me/activity`, bornes et calcul.**
   - **Paramètres** : `from` et `to`, RFC 3339 UTC, obligatoires.
     - `from < to ≤ maintenant`, et la période dure 31 jours au plus. Hors bornes : `400`.
     - Le portail demande les 7 derniers jours par défaut et laisse choisir 30 jours.
   - **Réponse** : au plus 200 événements, du plus récent au plus ancien, avec `truncated` quand la période en compte davantage. Pas de curseur dans cet ADR : on resserre la période.
   - **Calcul dans l'Audit Service**, sur la chaîne vérifiée, comme ADR-0160 § 2 :
     - route interne `POST /audit/v1/me/activity`, corps `{actor_id, login_name, from, to}`, appelant `api-gateway` seul ;
     - la Gateway tire `actor_id` et `login_name` du jeton vérifié ;
     - une chaîne non vérifiable ou une archive illisible rendent la lecture indisponible (`503`), jamais partielle ;
     - le coût de la vérification à chaque lecture est mesuré à l'incrément 2 avant que les bornes soient figées.
   - `Cache-Control: no-store`.
4. **`GET /me/profile`, ce qui est rendu.**
   - **Identité** : `id`, `username`, `displayName`, `identitySource` (`local`, `oidc`, `ldap`), `roles`.
   - **Second facteur**, en lecture seule :
     - `totp` : configuré ou non ;
     - `securityKeys` : pour chaque clé, `createdAt` et `lastUsedAt`. Ni l'identifiant de la clé, ni sa clé publique.
   - **Calcul** : la Gateway appelle une route interne de l'Authentication Service, `GET /auth/v1/internal/users/{user_id}/profile`, appelant `api-gateway` seul, avec le `sub` du jeton.
     - Un compte désactivé ou inconnu reçoit `401`, comme un jeton qui ne vaut plus.
     - L'Authentication Service indisponible : `503`.
   - `Cache-Control: no-store`.
   - `GET /auth/me` reste dans le contrat tel quel, non implémenté : le retirer romprait un contrat public (renversable par un ADR ultérieur qui le remplace).
5. **Aucun geste de profil dans cet ADR.**
   - Le portail n'enrôle ni ne révoque aucun facteur, et ne change aucun mot de passe.
   - L'enrôlement passe par un code d'administrateur (ADR-0062, ADR-0066). Une clé se révoque par la CLI d'administration.
   - Le profil dit où ces gestes se font. Chacun aura son ADR s'il vient au portail.
   - La seule préférence reste le thème, gardé dans le navigateur (ADR-0075 § 6).
6. **Le portail.**
   - Rubrique « Activité » : la période (7 ou 30 jours), la liste, le motif d'une liste tronquée, et ce qui n'y figure pas (§ 2).
     - Chaque action connue a son libellé dans le portail.
     - Une action inconnue s'affiche par son nom technique, comme texte.
   - Rubrique « Profil » : identité, rôles, second facteur et clés de sécurité.
   - Les deux réponses sont validées strictement, comme celles d'UP-02 à UP-04 : une réponse hors contrat est rejetée entière.

**Conséquences**

- (+) Un utilisateur voit ce qu'il a fait et ce qu'on a tenté sous son nom, compté sur la même chaîne vérifiée que l'audit, sans recevoir le droit de lire le journal.
- (+) Il sait quel second facteur protège son compte, et quand chaque clé a servi pour la dernière fois. Une clé inconnue ou une utilisation inattendue devient visible.
- (+) Aucun nouveau service, aucune nouvelle permission, aucune nouvelle clé.
- (−) Vérifier la chaîne à chaque lecture coûte, sur une grande installation. C'est mesuré avant de figer les bornes. Si c'est trop cher, une vérification partagée et datée est un ADR à part ; servir une lecture non vérifiée n'est pas une option.
- (−) L'activité n'est pas complète : les gestes d'autrui sur ses objets n'y sont pas, et les refus de connexion sont soumis à un budget. Le portail le dit.
- (−) `GET /auth/me` reste un contrat sans route, à côté de `GET /me/profile`.

**Plan**

1. Incrément 1 : cet ADR.
2. Incrément 2 : `POST /audit/v1/me/activity` dans l'Audit Service, mesures de coût, tests et mutations.
3. Incrément 3 : `GET /me/activity` à la Gateway, `openapi.yaml`.
4. Incrément 4 : `GET /auth/v1/internal/users/{user_id}/profile`, puis `GET /me/profile` à la Gateway, `openapi.yaml`.
5. Incrément 5 : les rubriques « Activité » et « Profil » du portail.
6. Incrément 6 : bout en bout sur processus réels, et test de navigateur du portail.

**Alternatives envisagées**

- **Implémenter `GET /audit/events` et y donner à chacun le droit de filtrer sur lui-même** : une recherche générique dans le journal, dont la permission par acteur serait facile à mal configurer ; ADR-0160 § 7 refuse déjà un relais générique vers l'Audit. Écartée.
- **Lire l'activité dans la base sans vérifier la chaîne** : plus rapide, mais une ligne modifiée en base serait servie comme un fait. ADR-0160 et ADR-0112 ont refusé ce raccourci. Écartée.
- **Rendre les détails des événements** : ils peuvent nommer un approbateur, une adresse ou un ticket. Le portail n'en a pas besoin pour dire ce qui s'est passé. Écartée.
- **Implémenter `GET /auth/me` et y ajouter le second facteur** : le contrat existe, mais sous `auth`, alors que le self-service d'ADR-0161 vit sous `/me/`. Deux noms pour une même lecture prêteraient à confusion à l'avenir. Écartée pour cet ADR, renversable.
- **Ouvrir l'enrôlement et la révocation des facteurs dans le portail** : cela touche à la garantie de l'enrôlement par un administrateur (ADR-0062). Hors de cet ADR. Écartée.

**Mise en œuvre**

- **Incrément 2** (5 décembre 2026) : `POST /audit/v1/me/activity` dans l'Audit Service (`internal/application/my_activity.go`), documenté dans `docs/api/internal/audit-service.md`.
  - **Coût mesuré** sur 100 000 événements (WSL, PostgreSQL 16 en conteneur) : 0,48 à 0,79 s par lecture, contre 1,94 s pour le relevé d'ADR-0160 sur la même machine. Les bornes du § 3 restent celles décidées.
  - **Deux lectures à la fois au plus**, sur des emplacements distincts de ceux des relevés : une page visitée par beaucoup d'utilisateurs ne fait pas attendre le relevé d'un auditeur, ni l'inverse. Une lecture en trop reçoit `429`, sans file d'attente (valeur de départ, renversable).
  - **Le rapprochement d'un refus est exact**, casse comprise. Un refus tapé sous une autre casse n'est pas montré. Le budget des refus, lui, compte les noms sans tenir compte de la casse.
  - **Tests** : 7 tests unitaires, 3 de la route, les règles d'appelants, un test PostgreSQL, et la mesure (opt-in). 26 mutations : 25 tuées, une équivalente (un refus sans nom ne peut pas exister : la chaîne exige une ressource). Deux avaient d'abord survécu ou bloqué : une autre action sur la ressource `login`, désormais testée ; et un relevé privé de son propre emplacement, qui faisait attendre le test jusqu'à son délai, désormais borné à 5 s.
- **Incrément 3** (5 décembre 2026) : `GET /me/activity` à la Gateway (`http_me_activity.go`), décrit dans `docs/api/rest/openapi.yaml` (`getMyActivity`, schéma `MyActivity`).
  - **Ce que la Gateway transmet** : l'utilisateur (`sub`) et le nom de connexion (`username`) du jeton vérifié, et la période. Seuls `from` et `to` sont acceptés : un `actor_id` ou un `login_name` dans la requête donne `400`, sans appel à l'Audit Service.
  - **La réponse est relue, pas relayée** : champs inconnus refusés, 200 événements au plus, six champs bornés à 256 octets, `result` dans `success`/`failure`. Elle est réécrite dans l'orthographe de l'API publique (`resourceType`, `asOf`). Une réponse hors contrat ou un statut inattendu donne `503`, et jamais une partie de la liste. Les textes de l'Audit Service ne sont pas relayés.
  - **Tests** : 4 tests de la Gateway, la table du test de contrat interne. 19 mutations : 18 tuées, une équivalente (sans la lecture bornée, la longueur est refusée ensuite, au prix de la mémoire). Une autre avait d'abord survécu : un statut inattendu suivi d'une réponse en forme ; elle a reçu un test.
- **Incrément 4** (5 décembre 2026) : `GET /auth/v1/internal/users/{user_id}/profile` dans l'Authentication Service, appelant `api-gateway` seul (`docs/api/grpc/README.md` § 20), puis `GET /me/profile` à la Gateway (`openapi.yaml`, `getMyProfile`).
  - **Compte inconnu ou désactivé** : la route interne n'en dit que `exists` et `active`, comme `authorization-context`. La Gateway répond alors `401`.
  - **Second facteur** : `totp` dit si un secret est enregistré ; chaque clé n'a que `createdAt` et, si elle a déjà signé une connexion, `lastUsedAt`, de la plus ancienne à la plus récente. Une base qui ne répond pas, pour les utilisateurs, le TOTP ou les clés, donne `503`, jamais un profil partiel.
  - **Lecture stricte à la Gateway** : `user_id` égal au `sub` du jeton (le profil d'un autre donne `503`), champs inconnus refusés, chaînes de 1 Kio, 256 rôles et 16 clés au plus. Ces bornes valent contre une réponse démesurée ; l'Authentication garde 5 clés au plus.
  - **Tests** : 5 tests de la route interne, les règles d'appelants, un test PostgreSQL, 4 tests de la Gateway, la table du test de contrat interne. 30 mutations, toutes tuées. Une avait d'abord survécu parce que le cas « 17 clés » en comptait 18 ; corrigé, avec le cas exact de 16 clés accepté.
- **Incrément 5** (5 décembre 2026) : les rubriques « Activité » et « Profil » du User Portal (`web/user-portal/src/features/activity`, `…/profile`).
  - **Activité** : 7 jours par défaut, 30 au choix. Les actions connues ont leur libellé ; une action inconnue s'affiche par son nom, comme texte. La page dit ce qui n'y figure pas (§ 2), et pourquoi une liste est tronquée.
  - **La période finit 10 s avant l'horloge de la page** : l'Audit Service refuse une fin après sa propre horloge, et celle du poste peut avancer. Un `400` est dit comme tel. Valeur renversable.
  - **Profil** : lecture seule ; la page n'a que le bouton « Actualiser », et dit où l'enrôlement et la révocation se font. Un profil qui n'est pas celui du jeton est rejeté.
  - **Validation stricte** des deux réponses : champs exacts, bornes, événements uniques et du plus récent au plus ancien.
  - **Tests** : 44 nouveaux (Vitest), 183 au total. 19 mutations, toutes tuées. L'une d'elles, une boucle de rendu, ne fait pas échouer le test proprement : elle bloque le processus de test jusqu'au délai.
  - **Défaut trouvé et corrigé pendant l'écriture** : une horloge passée en valeur par défaut d'un paramètre était une nouvelle fonction à chaque rendu. La lecture recommençait sans fin, le piège déjà rencontré avec `api = new Api()`. Un test vérifie désormais qu'une période donne une seule lecture.
- **Incrément 6** (5 décembre 2026) : `test/integration/me_activity_profile_flow_test.go`, sur processus réels (Audit Service, Authentication sur PostgreSQL, Gateway).
  - **Activité** : Alice voit son propre login, et le refus sous son nom exact. Elle ne voit ni le refus tapé sous une autre casse de son nom, ni les événements de Bob ; Bob ne voit rien d'Alice. Aucun détail ne passe.
  - **Paramètres** : un `actor_id`, un `login_name` ou un `user_id` dans la requête donnent `400`. Une période de 40 jours est refusée, dans les mots de la Gateway.
  - **Profil** : c'est celui du jeton. Après `disabled_at` posé en base, il donne `401`, alors que celui de Bob reste servi.
  - **Dans un Chrome sans tête**, le portail construit et servi par la Gateway sous `/portal/` montre l'activité et le profil d'Alice, en lecture seule. Ce test attend que les événements aient 10 s, la marge de la période : c'est le comportement qu'un utilisateur constate.
  - **Contre-épreuves** : quatre défauts introduits font échouer le test. Ce sont une Gateway qui n'envoie pas le nom de connexion, un Audit Service qui compare les noms sans la casse, une Gateway qui sert un compte désactivé, et un portail qui lit une autre route.
