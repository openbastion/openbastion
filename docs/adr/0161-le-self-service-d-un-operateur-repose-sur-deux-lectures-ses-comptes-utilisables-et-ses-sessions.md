# ADR-0161 — Le self-service d'un opérateur repose sur deux lectures : ses comptes utilisables et ses propres sessions

**Statut** `Accepté` · 4 décembre 2026 · proposé le 4 décembre 2026 (#365), accepté par le propriétaire du projet le 4 décembre 2026 (« Accepté »). Mis en œuvre le 4 décembre 2026, incréments 2 à 4 (#366, #367 et #369).

**Contexte**

- **La demande.** Le backlog (§ 2.1, ligne « Reporting, User Portal et moteur de risque/anomalies ») demande de démarrer le User Portal par des ADR et des contrats. Le Reporting est livré (ADR-0160) ; le User Portal est le sujet suivant.
- **Ce qui existe déjà.**
  - [ADR-0075](0075-architecture-du-user-portal-et-socle-frontend-partage.md) décide l'application frontend `web/user-portal/`, ses domaines et ses lots UP-01 à UP-06. Il est `Proposé` depuis le 6 novembre 2026 et n'a jamais été accepté.
  - ADR-0075 § 9 pose une règle : « une capacité backend absente reste absente de l'interface jusqu'à livraison de son contrat public ».
  - Il ne dit pas quelles capacités manquent.
- **Ce qui manque, constaté sur `main` le 4 décembre 2026** (routes de `services/access/api-gateway/internal/interfaces/http.go`).
  - **« Sur quels comptes puis-je ouvrir une session ? »** Aucune route n'y répond pour un opérateur.
    - `GET /vault/accounts` exige `vault:account:list` sur `vault:account-admin:*`, une permission d'administration.
    - L'Admin UI crée une session à partir de la liste d'administration ; un opérateur sans cette permission doit connaître l'identifiant du compte.
  - **« Quelles sont mes sessions ? »** Aucune route ne liste les sessions d'un demandeur.
    - `GET /sessions` liste les demandes **que l'appelant peut décider** (ADR-0012, ADR-0138).
    - `GET /sessions/search` est la recherche d'audit (ADR-0080), sous `session-read:account:{id}`.
    - `GET /sessions/{id}` lit une session dont on connaît déjà l'identifiant.
  - Les lots UP-02 (ressources) et UP-04 (sessions et historique) d'ADR-0075 n'ont donc aucun contrat à consommer.
- **Les règles déjà posées que ces lectures doivent tenir.**
  - L'autorisation d'ouvrir une session est la décision `session:create` sur `vault:account:{id}` (ADR-0114), prise par l'Authorization Service. Aucun autre service ne réévalue les politiques.
  - Le demandeur d'une session la lit sans politique ni écriture d'audit : il n'y apprend rien de nouveau (`GetSession`, ADR-0021). Une lecture de la session d'un autre est autorisée et écrite avant d'être servie.
  - Une ligne de session non attestée n'est jamais servie (ADR-0116 § 8).
  - Les secrets, les adresses de cible et les identifiants de connexion ne vont jamais au navigateur (ADR-0003, ADR-0075 § 6).

**Décision**

1. **Mes comptes utilisables : `GET /me/accounts`.**
   - Elle rend les comptes actifs sur lesquels l'appelant peut créer une session. Pour chacun : `id`, `name`, `protocol`, `approvalRequired`.
   - **Exclus** : `targetHost`, `username`, épinglages, profil d'écran, Kerberos, état de rotation, secrets. Le portail n'en a pas besoin pour demander une session, et une liste d'adresses de cibles est une carte pour un jeton volé (renversable).
   - **Qui filtre : le Vault, avec la décision de l'Authorization Service, pas une réévaluation.**
     - Le Vault lit ses comptes actifs, puis demande à l'Authorization Service, par lots, la décision exacte `session:create` sur `vault:account:{id}` pour les rôles de l'appelant.
     - C'est la même décision que celle que le Broker demandera à la création : le catalogue ne peut pas promettre un compte que la création refusera pour une raison de politique.
     - Route interne : `GET /vault/v1/accounts/usable?actorRoles=…`, appelant mTLS `api-gateway` seul. Les rôles sont ceux du jeton, ajoutés par la Gateway comme pour la liste d'administration.
     - Interrogation par lots : `POST /authz/v1/capabilities`, questions exactes. Son appelant s'étend à `password-vault`. Un lot de 100 questions au plus. La réponse doit avoir autant de décisions que de questions, sinon `503`.
   - **Bornes de départ, à mesurer à l'incrément 2** : 5 000 comptes actifs lus au plus par requête, et 500 comptes rendus au plus. Au-delà de la première borne, `422 too_many_accounts` ; au-delà de la seconde, la liste est tronquée et `truncated: true` le dit.
   - **Fail-closed** : si l'Authorization Service est injoignable ou que sa réponse est incomplète, `503` et aucune liste partielle. Un compte dont la décision manque n'est jamais rendu.
   - **Pas d'écriture d'audit** : l'appelant n'apprend que les comptes sur lesquels il pourrait déjà demander une session, sans leur adresse. Le budget de requêtes par adresse de la Gateway s'applique (renversable si un exploitant veut ces lectures dans la chaîne).
   - Le catalogue ne dit pas qu'une session **sera** accordée : l'épinglage, l'approbation, le break-glass et les quotas restent décidés à la création, comme aujourd'hui.
2. **Mes sessions : `GET /me/sessions`.**
   - Elle rend les sessions dont l'appelant est le **demandeur**, la plus récente d'abord.
   - Paramètres : `limit` (1 à 100, 50 par défaut), `before` (curseur opaque rendu par la page précédente), `status` (un statut de session, facultatif). Tout autre paramètre donne `400`.
   - Champs : ceux que `GET /sessions/{id}` rend déjà au demandeur, avec le statut effectif à l'heure de la lecture. Aucun champ nouveau n'est exposé.
   - Route interne : `GET /sessions/v1/mine`, appelant mTLS `api-gateway` seul. Le demandeur est l'utilisateur du jeton, ajouté par la Gateway. Un `requestedBy` venu du client est refusé (`400`).
   - **Intégrité** : chaque ligne est vérifiée comme pour une lecture unitaire (ADR-0116 § 8). Une ligne non attestée ou dont la signature ne correspond pas rend la page indisponible (`503`) et le Broker le journalise. Une page n'omet jamais une session en silence.
   - **Pas d'écriture d'audit**, comme la lecture de sa propre session aujourd'hui : le demandeur ne reçoit rien qu'il ne sache déjà.
   - **Stockage** : un index `sessions (requested_by, created_at DESC, id)` dans le Broker, par une migration idempotente (`CREATE INDEX IF NOT EXISTS`), sans réécriture de ligne.
3. **Le préfixe `/me/`** désigne une ressource de l'appelant. L'identité vient toujours du jeton : aucune route sous `/me/` n'accepte un identifiant d'utilisateur.
4. **Ce que cet ADR ne décide pas.**
   - L'application frontend : ADR-0075 reste `Proposé`, et son acceptation revient au propriétaire. Les deux routes servent aussi bien `web/user-portal/` qu'un écran de l'Admin UI ; aucune ne dépend de ce choix.
   - Les demandes d'accès avec suivi (UP-03), l'activité personnelle et le profil (UP-06), et les transferts (UP-05) : chacun aura son contrat quand son lot viendra.
5. **Ce qui est refusé.**
   - Un catalogue calculé par la Gateway, ou dans le navigateur, à partir de la liste d'administration.
   - Une réévaluation des politiques hors de l'Authorization Service.
   - Une liste partielle présentée comme complète, que ce soit pour les comptes ou les sessions.
   - L'adresse ou l'identifiant de connexion d'une cible dans le catalogue.
   - Un identifiant d'utilisateur fourni par le client sous `/me/`.

**Incréments**

1. Cet ADR. Les contrats publics entrent dans `openapi.yaml` avec leur code (`.agents/rules/api-contracts.md`, règle 7).
2. Authorization (appelant `password-vault` sur `/authz/v1/capabilities`), Vault (`/vault/v1/accounts/usable`), Gateway (`GET /me/accounts`). Mesure des bornes. *(Livré le 4 décembre 2026 ; route interne renommée, voir ci-dessous.)*
3. Broker (`/sessions/v1/mine`, index), Gateway (`GET /me/sessions`). *(Livré le 4 décembre 2026 ; route interne `/sessions/mine`, voir ci-dessous.)*
4. Bout en bout sur processus réels sous mTLS :
   - un opérateur voit exactement les comptes de ses politiques, et une politique `deny` en retire un ;
   - il voit ses sessions et pas celles d'un autre ;
   - une ligne de session altérée donne `503`. *(Livré le 4 décembre 2026 : sans mTLS pour pouvoir altérer la base du Broker ; le câblage mTLS est prouvé aux incréments 2 et 3.)*

**Incrément 2 — livré le 4 décembre 2026 (Authorization, Vault, Gateway)**

- **Route interne renommée** : `GET /vault/v1/usable-accounts`, et non `/vault/v1/accounts/usable`.
  - Sous `/vault/v1/accounts/`, la route aurait relevé de la règle d'appelants préfixée, qui admet aussi le Session Broker.
  - Elle serait aussi entrée en collision avec la lecture d'un compte dont l'identifiant serait `usable`.
  - La nouvelle route a sa règle exacte, `api-gateway` seul.
- **Authorization** : `password-vault` est admis sur `/authz/v1/capabilities`. Une demande compte au plus 100 questions (32 avant) et un corps de 64 Kio au plus (32 Kio avant). Une seule lecture des politiques sert toutes les questions d'un appel.
- **Vault** :
  - `ActiveSummaries` lit quatre colonnes (`id`, `name`, `protocol`, `approval_required`) dans `domain.AccountSummary`, un type sans champ de cible.
  - `UsableAccounts` interroge l'Authorization Service par lots de 100.
  - Une erreur ou une réponse d'une autre longueur donne `503`, sans liste partielle.
- **Gateway** :
  - `GET /me/accounts` refuse tout paramètre, transmet les rôles du jeton, et ne relaie que les champs du catalogue.
  - Une réponse du Vault portant un champ inconnu, par exemple `targetHost`, n'est pas relayée (`503`).
- **Mesure** (`TestMeasure_UsableAccounts`, opt-in ; PostgreSQL 16 en Docker sous WSL2, Authorization Service réel) :

  | Comptes actifs | Rôle | Lots demandés | Durée |
  |---|---|---|---|
  | 502 | droits sur tous | 6 (arrêt à 500) | 85 à 122 ms |
  | 502 | droits sur 10 | 6 | 50 à 118 ms |
  | 4 992 | droits sur tous | 6 (arrêt à 500) | 74 à 123 ms |
  | 4 992 | droits sur 10 | 50 | 181 à 298 ms, 1,42 s au premier appel |
  | 5 002 | — | 0 | `422` en 70 à 321 ms |

  Les bornes de départ (5 000 lus, 500 rendus) sont gardées : le pire cas reste sous 300 ms une fois les services chauds.
- **Tests** :
  - application : catalogue égal aux décisions, compte désactivé exclu, rôles et action exacts, lots de 100 au plus, troncature à 500 dans l'ordre des identifiants, erreur ou réponse courte sans liste, borne de lecture sans aucune question posée ;
  - HTTP du Vault : champs exacts, rien de la cible ;
  - client du Vault : questions exactes, réponse courte, longue, en erreur ou illisible refusée ;
  - Gateway : paramètres refusés, rôles du jeton, champs inconnus refusés ;
  - règles d'appelants du Vault et de l'Authorization Service ;
  - PostgreSQL : `ActiveSummaries` ;
  - mTLS sur processus réels : l'opérateur voit exactement son compte, l'auditeur aucun, et le Broker est refusé sur les deux routes.
- **Contre-épreuves** : 11 mutations, 11 tuées :
  - filtre d'autorisation retiré ;
  - contrôle de longueur retiré, dans le service et dans le client ;
  - erreur d'autorisation ignorée ;
  - compte désactivé inclus ;
  - borne de lecture retirée ;
  - paramètres du Vault admis ;
  - rôles pris du client, ou paramètres admis, par la Gateway ;
  - champs inconnus relayés ;
  - Broker admis sur `capabilities`.

**Incrément 3 — livré le 4 décembre 2026 (Session Broker, Gateway)**

- **Route interne** : `GET /sessions/mine`, et non `/sessions/v1/mine`. Les routes du Broker n'ont pas de préfixe de version ; celle-ci relève de la règle d'appelants `/sessions/`, réservée à `api-gateway`. Un identifiant de session est toujours `session_<hex>`, donc `mine` ne peut pas en être un.
- **Broker** (`MySessions`) :
  - il réutilise la lecture de la recherche (ADR-0080), avec le demandeur pour seul filtre et toute la période ;
  - chaque ligne est vérifiée : demandeur identique, puis attestation ;
  - le filtre `status` porte sur le statut effectif. Une page filtrée examine au plus 500 sessions, puis `next` dit où reprendre.
  - Une ligne non attestée ou altérée, ou une session d'un autre demandeur rendue par le magasin, fait échouer la page. La réponse est `503` sans nom de session ; le journal du Broker la nomme.
- **Migration 009** : `CREATE INDEX IF NOT EXISTS sessions_requester_created_idx ON sessions (requested_by, created_at DESC, id DESC)`. Aucune ligne réécrite.
- **Gateway** :
  - `GET /me/sessions` n'accepte que `limit`, `status` et `before`, une fois chacun et bornés ; `callerId` est l'utilisateur du jeton ;
  - la page n'est relayée que si chaque session a ce demandeur, et qu'elle a la forme `{sessions, next}`.
- **Tests** :
  - application : sessions du demandeur seul (pas celles qu'il a décidées), statut effectif, filtre, pagination, bornes, aucune politique ni écriture d'audit, ligne jamais attestée, ligne altérée, session d'un autre rendue par le magasin, magasin en panne ;
  - HTTP du Broker ;
  - règles d'appelants ;
  - Gateway : paramètres refusés, demandeur du jeton, page d'un autre refusée ;
  - PostgreSQL : index présent, lignes du demandeur, et après une modification directe d'une ligne en base, aucune page pour ce demandeur, alors que la page d'un autre reste servie ;
  - mTLS sur processus réels : l'opérateur retrouve sa vraie session SSH active, l'auditeur une liste vide, un `callerId` du client est refusé, et le Vault est refusé par le Broker.
- **Contre-épreuves** : 11 mutations, 11 tuées :
  - filtre sur le demandeur retiré ;
  - attestation non vérifiée ;
  - contrôle du demandeur retiré, dans le Broker et dans la Gateway ;
  - statut stocké au lieu du statut effectif ;
  - borne de `limit` retirée ;
  - statut inconnu admis ;
  - paramètres admis, dans le Broker et dans la Gateway ;
  - demandeur pris du client ;
  - forme de la page non vérifiée.
- **Limite, voulue par l'ADR (§ 2) et renversable** : une ligne non attestée bloque toute la page de son demandeur, jusqu'à ce qu'un administrateur la traite. Le test PostgreSQL le confirme.

**Incrément 4 — livré le 4 décembre 2026 (bout en bout)**

- **Le test** : `TestSelfService_EndToEnd_TheCatalogueIsTheDecision_AndOnesSessionsAreOnesOwn`. Il fait tourner sur des processus réels l'Audit Service, l'Authorization Service, l'Authentication Service, le Vault, le Broker (sur PostgreSQL réel) et la Gateway, avec quatre comptes et quatre utilisateurs.
- **Le catalogue est la décision** :
  - les politiques donnent `session:create` à `ops` sur tous les comptes du test, sauf `b`, qu'une politique `deny` retire ;
  - le catalogue d'Alice (`ops`) vaut `[a c d]`, et une demande de session réussit exactement sur ces comptes (`b` : `403`) ;
  - Carol (`half`) a la ressource avec une autre action, et l'action ailleurs : son catalogue est vide, et ses demandes sont refusées ;
  - aucun catalogue ne contient l'adresse, l'identifiant de connexion, l'épinglage ni le secret.
- **Ses sessions sont les siennes** :
  - Alice voit ses quatre sessions, les plus récentes d'abord, dont la demande refusée sur `b`, enregistrée `denied` ;
  - Bob voit la sienne seule, Carol ses deux refus ;
  - le filtre `status=denied` rend la seule demande refusée.
- **L'identité n'est jamais celle du client** : `callerId`, `requestedBy` ou `actorRoles` dans la requête donnent `400`.
- **Ligne altérée en base** : la page d'Alice répond `503` sans rien nommer, celle de Bob reste servie, et la page revient une fois la ligne restaurée.
- **Authorization Service arrêté** : le catalogue répond `503`, sans aucun compte.
- **Contre-épreuves de bout en bout** : 4 mutations du code de production, 4 tuées par ce test :
  - filtre d'autorisation du catalogue retiré ;
  - erreur d'autorisation avalée ;
  - filtre sur le demandeur retiré ;
  - vérification de la signature des lignes retirée dans le magasin PostgreSQL.
  
  Une cinquième, l'ajout du rôle `vault-admin` par la Gateway, a survécu. Elle était équivalente : ce rôle n'a aucune politique `session:create`. Le cas « rôles pris du client » est tué au niveau unitaire (incrément 2).

**Après l'ADR — consommation par l'Admin UI (4 décembre 2026)**

Les deux routes sont affichées dans l'Admin UI existante, sans rien trancher d'ADR-0075, toujours `Proposé`. Ce choix est renversable : si `web/user-portal/` est accepté, ces écrans y seront repris.

- **Demander une session** : le formulaire propose le catalogue de l'appelant, et choisir un compte fixe son protocole. La saisie libre de l'identifiant reste possible, sur demande et quand le catalogue est vide, tronqué, indisponible ou mal formé.
- **« Mes sessions »** : un nouvel onglet de Sessions, adressable (`/sessions/mine`, ADR-0137). Il filtre par statut et pagine par curseur. Si une page suivante échoue, la liste déjà affichée disparaît : jamais de liste partielle.
- **Tests** : Vitest 396/396. 7 mutations, 7 tuées :
  - catalogue non validé ;
  - protocole non repris du compte ;
  - protocole modifiable ;
  - saisie libre impossible ;
  - page non validée ;
  - liste gardée après un échec ;
  - curseur perdu.

**Validation exigée**

- **Autorisation** : le catalogue est égal, compte par compte, à la décision de `session:create`. Cela inclut une politique `deny` et une politique qui donne la ressource sans l'action.
- **Divulgation** : aucune adresse, aucun identifiant de connexion, aucune session d'un autre demandeur.
- **Refus fermés** : Authorization injoignable ou réponse incomplète, ligne non attestée ; chacun donne `503` sans liste partielle.
- **Identité** : `requestedBy` ou `actorRoles` fournis par le client, ou un appelant mTLS autre que la Gateway, sont refusés.
- **Contre-épreuves** : retirer le filtre d'autorisation, la vérification d'attestation, ou le filtre sur le demandeur fait échouer un test nommé.

**Conséquences**

- (+) Les lots UP-02 et UP-04 d'ADR-0075 ont un contrat à consommer, quelle que soit l'application qui les affiche.
- (+) Le catalogue et la création de session partagent la même décision d'autorisation : ils ne peuvent pas diverger.
- (+) Aucune nouvelle permission à attribuer : ce que l'opérateur peut déjà faire suffit à ce qu'il voie.
- (−) Le catalogue coûte une lecture des comptes actifs et un appel d'autorisation par lot de 100 comptes, à chaque requête. Les bornes sont des valeurs de départ, non mesurées.
- (−) Le catalogue peut proposer un compte que la création refusera ensuite pour une autre raison qu'une politique : cible non épinglée, quota, approbation exigée.
- (−) Les lectures du catalogue et de ses propres sessions ne laissent pas de trace dans la chaîne d'audit.
- (−) L'Authorization Service gagne un appelant (`password-vault`) sur `/authz/v1/capabilities`.

**Alternatives envisagées**

- **L'Authorization Service rend les motifs de ressource accordés à des rôles, et le Vault les applique.** Écarté : la décision (motifs, préfixes, `deny`, précédence) serait réimplémentée dans le Vault, et deux évaluations finissent par diverger.
- **Le catalogue calculé par la Gateway** à partir de `/vault/v1/accounts` et de l'Authorization Service. Écarté : la Gateway lirait la liste complète des comptes avec leurs adresses pour n'en rendre qu'une partie. C'est une donnée d'administration dans le service exposé à Internet.
- **Une permission dédiée « voir le catalogue ».** Écarté : un opérateur qui peut demander une session sur un compte doit pouvoir le trouver. Une seconde permission n'ajoute qu'une configuration à oublier.
- **Élargir `GET /sessions` aux sessions du demandeur.** Écarté : cette route a déjà un sens (les décisions en attente, ADR-0138). Changer son contenu romprait un contrat public.
- **Accepter ADR-0075 d'abord, puis écrire ces contrats dans ses lots.** Écarté comme préalable : les deux décisions sont indépendantes, et ces contrats servent l'Admin UI même si le portail tarde.
