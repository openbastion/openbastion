# Configuration de la Gateway

## Snippets SSH personnels (ADR-0203)

Les snippets sont stockés côté serveur dans la base dédiée api_gateway ; le navigateur ne les conserve pas. La Gateway dérive toujours le propriétaire du jeton vérifié. Le quota est de 50 snippets par utilisateur, le titre est limité à 80 octets UTF-8 et le texte à 4096 octets UTF-8, sans caractère de contrôle ni retour à la ligne. Le texte peut contenir un secret : l'interface avertit l'utilisateur et ce mécanisme ne remplace jamais le Vault.

| Variable Gateway | Rôle |
|---|---|
| DATABASE_URL | Connexion TLS vérifiée à la base api_gateway ; absente, les routes snippets répondent 503 et aucun stockage local de repli n'est utilisé. |
| DB_POOL_MAX_OPEN_CONNS | Plafond du pool PostgreSQL ; défaut 10. |
| DB_POOL_MAX_IDLE_CONNS | Plafond de connexions inactives ; défaut 10. Si le plafond ouvert est abaissé, régler aussi cette variable à une valeur inférieure ou égale. |

Docker Compose configure cette base et son rôle dédié. AUDIT_URL doit désigner l'Audit Service mTLS : les écritures de snippets ne sont effectuées qu'après acceptation durable de leur événement d'audit ; si l'audit est indisponible, la mutation échoue fermée avec 503. Les événements contiennent l'identité vérifiée, l'action et l'identifiant du snippet, jamais son titre ni son texte. Pour une installation créée avant ADR-0203, ajouter d'abord PG_PASSWORD_API_GATEWAY avec deploy/docker-compose/init-api-gateway.sh (voir upgrades.md). La Gateway applique sa migration 001_snippets.sql au démarrage.

## Explorateur SFTP navigateur (ADR-0202)

La fonction est désactivée par défaut. Elle exige le terminal SSH navigateur et trois réglages cohérents :

| Service / build | Variable | Défaut | Rôle |
|---|---|---:|---|
| Gateway | `WEB_SSH_TERMINAL_ENABLED` | `false` | installe le rattachement SSH navigateur et son registre partagé Redis ; prérequis obligatoire |
| Gateway | `WEB_SSH_SFTP_ENABLED` | `false` | active la route SFTP navigateur ; exige `WEB_SSH_TERMINAL_ENABLED=true` |
| Gateway | `WEB_SCREEN_ATTACH_STORE` | `memory` | où sont gardées les ouvertures d'écrans et d'ateliers : `memory` pour **une seule** Gateway, `redis` dès qu'il y en a plusieurs (ADR-0241) ; toute autre valeur arrête le service |
| Gateway | `SCREEN_ATTACH_REDIS_ADDR`, `_USERNAME`, `_PASSWORD`, `_NAMESPACE`, `_TLS_SERVER_NAME`, `_TLS_CA_FILE`, `_TLS_CERT_FILE`, `_TLS_KEY_FILE`, `_ENCRYPTION_KEY` | — | obligatoires avec `redis`, mêmes règles que `SSH_TERMINAL_REDIS_*` ; identité, espace de noms, mot de passe et clé distincts de ceux des trois autres registres |
| SSH Proxy | `SSH_WEB_SFTP_ENABLED` | `false` | active le sous-système SFTP privé du proxy |
| SSH Proxy | `SSH_WEB_SFTP_MAX_BYTES_PER_SECOND` | `1048576` | débit maximal par direction, borné côté proxy |
| Build User Portal | `VITE_OPENBASTION_WEB_TERMINAL` | `false` | inclut le terminal web dans le build |
| Build User Portal | `VITE_OPENBASTION_WEB_SFTP` | `false` | inclut l'explorateur SFTP dans le build |

Le terminal web et SFTP sont deux opt-in distincts. Pour rendre l'explorateur visible et utilisable, activez les deux flags Gateway, le flag SSH Proxy et les deux flags de build, puis reconstruisez et redéployez le User Portal. La politique de compte SSH reste obligatoire : `uploadEnabled` et `downloadEnabled` sont indépendants et faux par défaut. Un bouton visible dans le portail ne remplace jamais l'autorisation vérifiée par le Vault et le SSH Proxy.

Les limites initiales sont de 100 Mio par fichier, 1 000 entrées par répertoire, 4 handles, 15 minutes par transfert, 30 minutes par rattachement et 256 octets par chemin (limite des détails d'audit). Les transferts passent exclusivement par le SSH Proxy ; l'intention et le résultat sont acquittés par l'Audit Service. Si l'audit n'est pas disponible, l'ouverture est refusée ou le canal est fermé. Le contenu n'est pas conservé ; le SHA-256 intégral n'est publié que pour un transfert complet.

Pour Docker Compose, voir [`../../deploy/docker-compose/README.md`](../../deploy/docker-compose/README.md) (initialisation Redis et exemple de configuration).

## Limitation de débit du Gateway (ADR-0014, ADR-0016, ADR-0067)

Le Gateway applique cinq limites, de natures différentes. **Aucune n'a de valeur « illimité ».**

| Quoi | Clé | Réglage | Comportement |
|---|---|---|---|
| `POST /sessions` | l'**utilisateur** vérifié (jamais l'adresse, jamais le corps) | `SESSION_REQUEST_BURST` : rafale, de 1 à 1000 (défaut **10**) ; `SESSION_REQUEST_RATE_PER_MINUTE` : débit soutenu, de 1 à 600 (défaut **6**) | Chaque tentative coûte un jeton, acceptée ou non, avant la lecture du corps. Une demande refusée ici **n'atteint pas le Broker** : ni ligne `sessions`, ni événement d'audit. |
| `approve`, `reject`, `connect` (ADR-0016), `DELETE /sessions/{id}` (ADR-0017) et `POST /sessions/terminate` (ADR-0224 : un jeton par tranche de 10 sessions entamée, jamais plus que la rafale) | l'**utilisateur** vérifié (jamais l'adresse, jamais le corps) — **un seul seau pour ces routes**, distinct de celui de `POST /sessions` | `SESSION_ACTION_BURST` : rafale, de 1 à 1000 (défaut **10**) ; `SESSION_ACTION_RATE_PER_MINUTE` : débit soutenu, de 1 à 600 (défaut **6**) | Chaque appel de l'une des quatre coûte un jeton **avant** que le Broker soit appelé. Ce sont les routes qui **écrivent à chaque appel** : un refus d'approbation, de rejet ou de terminaison écrit un événement d'audit, un `connect` crée un scope du Vault, un ticket du proxy et un événement d'audit. Une action refusée ici n'atteint ni le Broker, ni le Vault, ni le proxy, et n'écrit rien. Une méthode non permise (`405`) et la lecture d'une session (`GET`) ne coûtent rien. |
| `PUT /vault/accounts/{id}/approval` (ADR-0067) | l'**utilisateur** vérifié — seau distinct des actions de session | `VAULT_ACCOUNT_ACTION_BURST` : rafale, de 1 à 1000 (défaut **10**) ; `VAULT_ACCOUNT_ACTION_RATE_PER_MINUTE` : débit soutenu, de 1 à 600 (défaut **6**) | Chaque tentative de modification coûte un jeton avant la lecture du corps et l'appel du Vault. Une tentative refusée ici n'atteint pas le Vault et n'écrit aucun événement. |
| Requêtes authentifiées | l'**adresse du client** (voir plus bas) | `CLIENT_REQUEST_BURST` : rafale, de 1 à 10000 (défaut **60**) ; `CLIENT_REQUEST_RATE_PER_MINUTE` : de 1 à 6000 (défaut **60**) | Comptée avant même que le jeton soit regardé. Les défauts sont ce que le Gateway faisait déjà. |
| `/auth/login` | l'**adresse du client** (voir plus bas) | `CLIENT_LOGIN_BURST` : rafale, de 1 à 100 (défaut **5**) ; `CLIENT_LOGIN_RATE_PER_MINUTE` : de 1 à 60 (défaut **1**) | Protection contre la force brute ; volontairement stricte. Les défauts sont ce que le Gateway faisait déjà : rien n'est relâché tant que vous ne le demandez pas **par son nom**. |
| `/scim/v2/` (ADR-0244) | l'**adresse du client** | `SCIM_REQUEST_BURST` : rafale, de 1 à 10000 (défaut **100**) ; `SCIM_REQUEST_RATE_PER_MINUTE` : de 1 à 60000 (défaut **1500**) | Comptée avant que le secret soit regardé, et à part : un fournisseur qui annonce toute une entreprise n'entame pas le budget des autres. Au-delà, `429` avec `Retry-After`. |

Une valeur invalide de l'une de ces dix variables (texte, `0`, négatif, hors bornes) est une erreur fatale au démarrage qui **nomme la variable**. Au démarrage, le Gateway écrit ce qu'il applique réellement, une ligne par budget ; ce sont les lignes à relire après un changement de configuration. Les budgets par utilisateur se règlent **séparément**.

Les cinq limites répondent `429` avec un `Retry-After` **vrai** : le nombre de secondes (arrondi au-dessus, au moins 1) qui manque pour qu'un jeton se reforme. Les budgets du Gateway sont distincts du plafond de demandes en attente du Broker (ADR-0013).

**Où lire un refus.** Le Gateway écrit **une** ligne de journal par utilisateur et par épisode de refus (« the session requests of user "…" are refused: more than 10 at once, then one every 10s » ; « the session actions of user "…" are refused: … » pour le budget d'actions), jamais une par requête refusée, et jamais le jeton. Rien dans l'audit : le Gateway n'en est pas un émetteur autorisé (ADR-0010) et un événement par refus recréerait le flux d'écritures que la limite borne. Pour savoir **qui** sature son budget, cherchez cette ligne.

**Ce qui reste faux, et que vous devez savoir.**

- **Par processus.** Le seau vit dans la mémoire du Gateway : *N* réplicas accordent *N* fois le budget.
- **Seuls `POST /sessions`, les actions de session (`approve`, `reject`, `connect`, `DELETE /sessions/{id}`) et `PUT /vault/accounts/{id}/approval` sont limités par identité.** Les autres routes reposent sur la limite par adresse, ou leur propre contrôle.
- **Terminer une session coupe ce qui est déjà ouvert (ADR-0018), mais pas tout, et pas partout.** `DELETE` fait d'abord révoquer la session au SSH Proxy — connexions ouvertes fermées, tickets non consommés jetés, rien d'établi ensuite — puis change l'état dans le Broker. Ce que la révocation **ne** fait **pas** : elle ne révoque pas les octrois de portée du Vault (le jeton est à usage unique, réservé à l'identité du proxy, et abandonné avec le ticket), et elle n'atteint qu'**une** instance du proxy — ne déployez pas plusieurs réplicas du proxy SSH tant que le registre des proxys n'existe pas (voir `docs/deployment/high-availability.md`). Si le proxy ne répond pas, `DELETE` renvoie `503` et **la session reste active** : voyez « Terminer une session » plus bas.
- **Terminer en masse passe par `POST /sessions/terminate` (ADR-0224).** Avec les défauts (rafale 10, puis 6 par minute), 100 sessions partent d'un coup par lots de 50, puis 60 par minute. Une par une, par `DELETE`, dix sessions épuisent la rafale.
- **Les refus de lecture sont audités dans une limite (ADR-0020) ; les lectures servies à un titulaire de politique le sont toutes, avant d'être servies (ADR-0021).** `GET /sessions/{id}` est refusé (`403`) à qui n'est ni le demandeur, ni celui qui a décidé la session, ni titulaire d'une politique `session-read:account:<id>` : ce refus écrit un `session.read` en échec **sous le nom de l'appelant** (jamais celui du demandeur), pour chaque identité jusqu'à `SESSION_READ_AUDIT_BURST` (10) d'un coup puis `SESSION_READ_AUDIT_RATE_PER_MINUTE` (6) par minute. Au-delà, le refus est **le même** mais n'est plus écrit un par un : le Broker écrit **une** ligne de journal par épisode (« refused reads by user … are no longer written to the audit one by one »), et **le nombre exact de refus non écrits n'est pas enregistré**. Le budget est celui de l'**identité**, pas de la session : sonder dix sessions n'en épuise qu'un. Une lecture **servie à une personne qui détient une politique `session-read`** est, elle, un événement `session.read` en **succès**, écrit **avant** d'être servie, **sans budget** : chaque lecture en est un (une interface qui interroge toutes les cinq secondes en écrit un toutes les cinq secondes ; la borne est la limite par adresse du Gateway). **Si l'Audit Service ne répond pas, cette lecture n'est pas servie** (`503`) : un auditeur ne peut plus lire les sessions tant que l'audit est en panne, y compris pour enquêter sur la panne. Les lectures du **demandeur** et de **celui qui a décidé** la session n'écrivent rien et ne dépendent pas de l'audit. Une panne de l'audit ne change pas, en revanche, un **refus** : la cause est dans le journal du Broker. Le budget des refus est **par processus** (*N* répliques, *N* fois). La **liste des demandes en attente** (`GET /sessions?status=pending_approval`) l'est aussi (ADR-0023) : chaque demande de la page servie est un événement `session.listed` en succès sous le nom de l'approbateur, écrit avant d'être servi, sans budget (un approbateur dont l'interface interroge toutes les 30 secondes avec 3 demandes en attente en écrit 3 toutes les 30 secondes) ; si l'Audit Service ne répond pas, la liste est un `503` — **un approbateur ne voit plus les urgences en attente tant que l'audit est en panne** (il peut toujours décider une demande dont il a l'identifiant, par exemple reçu par la notification). Une liste vide n'écrit rien.
- **Chaque lecture d'un enregistrement est auditée, avant d'être servie (ADR-0022).** `GET /sessions/{id}/recording` (les commandes tapées dans la session) est servi par le Command Recorder à qui détient une politique `recording:session:read` ; chaque **page** servie est un événement `recording.read` en succès (ressource `session`, l'identifiant de la session), **sous le nom de l'utilisateur authentifié**, écrit **avant** d'être servi, **sans budget** (lire un enregistrement de 100 pages par pages de 20 en écrit 5 ; une interface qui interroge à intervalles réguliers en écrit un à chaque fois). Le Recorder écrit à l'Audit Service désigné par **`AUDIT_URL`** (défaut : sa socket, il n'existe pas de réglage pour s'en passer) ; **si l'Audit Service ne répond pas, l'enregistrement n'est pas servi** (`503`, corps générique ; la cause est dans le journal du Recorder : « reading the recording of session … not done »). L'écriture des commandes par le proxy n'en dépend pas. Une Authorization muette donne aussi `503` (plus `403`). Un **refus** (`403`) est un `recording.read` en échec sous le nom de l'appelant, **dans un budget par identité** (ADR-0024) : **`RECORDING_READ_AUDIT_BURST`** (10, de 1 à 1000) d'un coup puis **`RECORDING_READ_AUDIT_RATE_PER_MINUTE`** (6, de 1 à 600) par minute ; une valeur hors bornes arrête le Recorder en nommant la variable, et la ligne de démarrage dit le budget appliqué (« a burst of …, then … a minute »). Au-delà, le refus est le même mais n'est plus écrit un par un : une ligne de journal par épisode (« refused reads of recordings by user … are no longer written to the audit one by one »). Un identifiant de session vide, de plus de 256 octets ou qui n'est pas UTF-8 est un `400`.
- **Chaque création de politique est auditée (ADR-0225).** L'Authorization Service écrit `authz.policy_created` à l'Audit Service désigné par **`AUDIT_URL`** (défaut : sa socket, sous le certificat `authorization`). **À ajouter lors d'une mise à jour** : sans elle, hors d'une installation sur un seul hôte, aucun `allow` ne se crée (`503`). Un `deny`, lui, se crée ; le service démarre et répond aux contrôles d'accès sans l'audit. Mettre à jour l'Audit Service d'abord : une version d'avant refuse l'identité `authorization`.
- **Créer un `allow` (ADR-0232) et retirer un refus (ADR-0231) passent par le second facteur.** L'Authorization Service le fait vérifier par Authentication, à l'adresse **`AUTHENTICATION_URL`** (défaut : sa socket, sous le certificat `authorization`). **À ajouter lors d'une mise à jour**, avec l'ouverture réseau si Authentication est sur une autre machine : sans elle, hors d'une installation sur un seul hôte, créer un `allow` ou retirer un `deny` répond `503`, **même sans second facteur configuré** : seule Authentication peut dire qu'il n'y en a pas. Rien d'autre n'en dépend : ni le démarrage, ni les décisions, ni la création d'un `deny`, ni le retrait d'un `allow`. Sans `MFA_SECRET_KEY_HEX`, un `allow` se crée sans preuve et l'audit le dit ; un `deny` ne se retire pas.
- **Chaque connexion est auditée, avant que son jeton soit émis (ADR-0064).** L'Authentication Service écrit à l'Audit Service désigné par **`AUDIT_URL`** (défaut : sa socket, sous le certificat `authentication`) : `auth.login` (un jeton sans second facteur — local, annuaire `ldap:<id>` ou OIDC `oidc:<sub>`, la source se lit dans le nom du compte) ou `auth.login_mfa` (après le second facteur), sous l'identifiant du compte, ressource `account`/nom du compte. **Si l'Audit Service ne répond pas, personne ne se connecte** (`503` « the login cannot be recorded now », l'administrateur local compris) ; un mot de passe faux reste un `401`. Les gestes du second facteur sont écrits **avant** d'être faits, et ne le sont pas sans l'audit : `auth.mfa_enrollment_code_issued` (acteur : l'identité du certificat de l'appelant, `admin-cli`), `auth.mfa_enrolled`, `auth.mfa_reset`. Les **refus** (mot de passe faux, compte inconnu, annuaire qui refuse, code ou code d'enrôlement refusé) sont des `auth.login_refused` en échec, ressource `login`/le nom tapé (borné à 256 caractères, caractères de contrôle remplacés), **au mieux** et **dans un budget par nom de connexion** (10 d'un coup, puis 6 par minute, ceux de `pkg/refusalbudget`) ; au-delà, une ligne de journal par épisode. Ni mot de passe, ni code, ni défi, ni secret dans la chaîne.
- **Chaque requête authentifiée relit le compte dans la base d'Authentication (ADR-0229).** Un compte désactivé ou un jeton d'avant sa désactivation donne `401`. Si Authentication ou sa base ne répond pas, la Gateway répond `503` (« the token cannot be checked now »), et non plus `401`. Aucune variable à régler : dimensionnez et supervisez cette base comme une dépendance de toute l'API.
- **Le budget d'actions est celui de l'utilisateur, pas celui d'une session** : un script qui décide ou se connecte à vingt sessions d'un coup est ralenti. Les valeurs par défaut sont choisies, non mesurées sur un usage réel : relevez-les par leur nom si un usage légitime les dépasse.
- **En urgence, un jeton volé pèse plus.** Qui détient le jeton d'un approbateur ou d'un demandeur peut épuiser son budget d'actions pendant l'incident ; le remède est de révoquer le jeton.
- **La limite par adresse est celle de l'adresse que le Gateway sait lire.** Tant que `TRUSTED_PROXY_CIDRS` n'est pas réglé, c'est celle du pair TCP — **celle de Traefik pour tout le monde** : un seul seau pour toute la plateforme, et une rafale de login qu'un seul utilisateur peut épuiser pour tous. Voir la sous-section suivante.
- **Un jeton volé peut priver son titulaire de son budget** (un jeton se reforme toutes les 10 secondes avec les défauts ; il va à qui arrive le premier). Le remède est de **révoquer le jeton**, pas de relever la limite.
- **K identités compromises, K budgets.**
- Les limites du login et des requêtes authentifiées n'étaient pas ce que le code annonçait (le login faisait déjà « 5 puis une par minute », pas « 5 par minute » ; les requêtes authentifiées se vidaient en 60 puis une par minute). Le login **n'a pas été relâché** ; les requêtes authentifiées font désormais réellement 60 par minute.

## Session Broker : format du ticket d'approbation (ADR-0067)

`APPROVAL_TICKET_PATTERN` déclare le format exigé par les comptes dont le réglage d'approbation est actif. La valeur est une expression régulière RE2, ancrée automatiquement de bout en bout ; les ancres `^` et `$` peuvent donc être omises. Par exemple, `(INC|CHG)[0-9]{7}` accepte `INC0001234` ou `CHG0001234`, sans suffixe. Une expression invalide arrête le Broker au démarrage.

Si la variable est absente ou vide, le format par défaut accepte de 1 à 64 caractères parmi les lettres ASCII, les chiffres et `-`, `_`, `.`, `:`, `/`. Dans tous les cas, la limite absolue est de 128 octets. Le motif doit décrire une référence non secrète : les tickets acceptés figurent dans les détails des événements d'audit protégés par le hash v4 (ADR-0068).

## Derrière Traefik : déclarer le proxy (ADR-0015)

Les limites **par adresse** (login et requêtes authentifiées) ont besoin de l'adresse du **vrai client**. Le listener du Gateway est en HTTP derrière Traefik : sans réglage, l'adresse du pair est celle de Traefik, la même pour tous, et tous les utilisateurs partagent un seau.

| Variable | Effet |
|---|---|
| `TRUSTED_PROXY_CIDRS` | Adresses ou réseaux CIDR (séparés par des virgules) des proxys inverses qui précèdent le Gateway, par exemple `10.42.0.0/16` ou `172.18.0.5, 172.18.0.6`. **Absente : personne n'est de confiance** et l'adresse du client est celle du pair (le comportement d'avant). **`none`** : il n'y a aucun proxy inverse devant le Gateway, et l'adresse du pair est bien celle du client. |

**Une politique limitée à un réseau (ADR-0236) exige cette variable.** Absente, le Gateway ne sait pas si l'adresse du pair est celle du client ou celle d'un proxy : il n'en donne aucune, et une telle politique n'ouvre rien. Il le dit au démarrage. N'écrivez `none` que si les clients joignent le Gateway directement : derrière un proxy non déclaré, tout le monde aurait l'adresse de ce proxy, souvent dans le réseau que vous autorisez.

**Ce que fait le Gateway.** L'en-tête `X-Forwarded-For` n'est lu que si le **pair TCP immédiat** est dans cette liste ; venant de tout autre pair, il est ignoré. Il est lu **de droite à gauche** : une adresse de la liste est un proxy de plus à franchir, et la **première adresse qui n'y est pas est le client**. Ce que le client a écrit à gauche n'est jamais lu tant que l'adresse ajoutée par votre proxy est à sa droite. Au moindre doute (en-tête absent d'un proxy, élément illisible, plus de 32 sauts, tout est proxy), la clé est l'adresse du pair — jamais une valeur choisie par le client. Une adresse IPv4 écrite en IPv6 est ramenée à l'IPv4, une adresse IPv6 à son **/64** (un abonné en possède 2⁶⁴) ; le port et la zone sont retirés.

**Une valeur douteuse empêche le Gateway de démarrer**, en nommant la variable et l'entrée : entrée vide (`a,,b`), ni adresse ni CIDR, bits d'hôte non nuls (`192.168.1.5/24` : écrivez `192.168.1.0/24` ou l'adresse seule), et tout réseau de longueur 0 (`0.0.0.0/0`, `::/0` : faire confiance à tout pair revient à laisser chacun choisir sa clé). De même `none` avec une autre valeur. Il n'existe pas de valeur « tout le monde ». Au démarrage, le Gateway écrit ce qu'il fait : « client address: X-Forwarded-For is believed only from … » ou « the address of the peer (TRUSTED_PROXY_CIDRS is not set) ». **Relisez cette ligne après chaque changement.**

**Ce que vous devez faire de votre côté.**

1. **Déclarer l'adresse de Traefik** telle que **le Gateway la voit** (l'adresse source de la connexion : adresse du pod ou du conteneur de Traefik, ou réseau qui les contient). Ce n'est pas l'adresse publique. Prenez le réseau **le plus étroit** qui convient : un réseau trop large (tout un VPC) laisse n'importe quel hôte qu'il contient choisir sa clé.
2. **Faire en sorte que Traefik n'ajoute que ce qu'il a vu.** Le proxy doit **ajouter l'adresse dont il a reçu la connexion** à `X-Forwarded-For`, comme font les proxys usuels, et ne pas croire les `X-Forwarded-*` d'un client qui n'est pas de confiance (réglage `forwardedHeaders` de l'entrypoint Traefik : voir la documentation de **votre** version). Un proxy qui transmet l'en-tête du client sans rien ajouter rend la valeur forgeable à travers lui. **Ce réglage de Traefik n'a pas été essayé ici** : les tests tiennent le rôle du proxy.
3. **Vérifier.** Depuis une machine, envoyez à la suite plus de tentatives de login que la rafale (6 avec les défauts) avec à chaque fois un `X-Forwarded-For` différent (`curl -H 'X-Forwarded-For: 6.6.6.N' …`) : la **sixième doit être refusée** (`429`). Si elle ne l'est pas, le proxy n'ajoute pas l'adresse qu'il voit, ou la liste est trop large : **ne mettez pas en production**.
4. **Ne pas exposer le listener du Gateway autrement que par le proxy** : un client qui l'atteint directement n'est pas de confiance et son en-tête est ignoré, mais il n'a alors aucune raison d'y avoir accès.

**Ce qui reste faux.**

- **Une adresse n'est pas une personne.** Derrière un NAT d'entreprise ou d'opérateur, de nombreux utilisateurs partagent une adresse et un seau, même bien résolue ; à l'inverse, qui possède beaucoup d'adresses a beaucoup de seaux : la limite par adresse **ne borne pas une force brute distribuée**. Aucune limite par compte n'est ajoutée ici.
- **Le /64 IPv6 est un choix, non réglable** : les utilisateurs d'un même /64 (un réseau local) partagent un seau.
- **Par processus** : *N* réplicas, *N* fois le budget.
- **Les refus par adresse ne sont ni dans l'audit ni dans le journal du Gateway** (une ligne par refus serait une ligne par requête pour qui change d'adresse) ; ils sont dans le **journal d'accès de Traefik**, qui connaît l'adresse.

## Plusieurs instances du proxy SSH (ADR-0046)

| Service | Variable | Rôle |
|---|---|---|
| SSH Proxy | `SSH_PUBLIC_ENDPOINT` | L'adresse (`hôte:port`) où les opérateurs joignent **cette** instance ; elle est rendue avec chaque ticket. Absente : `127.0.0.1:SSH_PORT`. Illisible, ou port hors de 1 à 65535 : le proxy refuse de démarrer. |
| SSH Proxy | `SSH_WEB_TERMINAL_MAX_BYTES_PER_SECOND` | Débit de chaque rattachement SSH depuis le navigateur, par sens (ADR-0201). Absente : 1048576 octets/s (1 Mio/s). Sinon, entier de 65536 à 10737418240 ; `0` et toute valeur invalide **arrêtent le proxy**. Chaque rattachement a ses propres budgets et la limite est inscrite dans son enregistrement avant l’ouverture du shell. |
| SSH Proxy | `SSH_SESSION_MAX_BYTES_PER_SECOND` | Le débit maximal de chaque session, dans chaque sens, en octets par seconde, pour tous les modes (shell, SFTP, scp, rsync) (ADR-0172). Absente ou `0` : aucune limite. Sinon, un entier de 65536 (64 Kio/s) à 10737418240 (10 Gio/s) ; toute autre valeur **arrête le proxy**. La limite est écrite dans l'enregistrement de chaque session, à son ouverture. |
| Session Broker | `SSH_PROXY_URLS` | Les URL de contrôle de toutes les instances (`https://ssh-proxy-0:8085,https://ssh-proxy-1:8085`), chacune adressée directement, 1 à 16, sans doublon. Remplace `SSH_PROXY_URL` (une instance) ; les deux ensemble : le Broker refuse de démarrer. |

Un ticket ne vaut que sur l'instance qui l'a émis : **ne mettez pas d'équilibreur TCP devant les ports SSH**, donnez à chaque instance son adresse. Le Broker choisit l'instance d'une session d'après son identifiant, toujours la même, sans repli : si elle ne répond pas, la connexion est refusée (`503`). Une terminaison doit être confirmée par **toutes** les instances : une seule injoignable, et `DELETE /sessions/{id}` répond `503` sans rien terminer. Une instance définitivement arrêtée se retire de `SSH_PROXY_URLS`, Broker redémarré : c'est à vous de savoir qu'elle est arrêtée, le Broker ne peut pas le distinguer d'une coupure réseau.

## Arrêter un proxy sans couper les sessions ouvertes (ADR-0241)

| Service | Variable | Défaut | Rôle |
|---|---|---|---|
| SSH, RDP/VNC, Database et Kubernetes Proxy, Agent Control | `PROXY_DRAIN_SECONDS` | `0` | Le temps, en secondes, laissé aux sessions ouvertes quand le proxy reçoit `SIGTERM` ou `SIGINT` : un entier de 0 à 3600. Toute autre valeur arrête le proxy au démarrage. À `0`, il coupe tout de suite. |

Pendant ce délai, le proxy refuse toute nouvelle session, même si son ticket est déjà émis. Une session ouverte continue, et peut ouvrir un autre onglet ou un autre tunnel. Une terminaison reste immédiate. Le proxy part avec la dernière session, ou à la fin du délai : il coupe alors ce qui reste, et l'opérateur lit que le bastion redémarre. L'audit porte `session.terminate` en échec, sans `session.revoked`. **Un second signal met fin à l'attente.**

- **Donnez à l'orchestrateur plus de temps que ce délai**, au moins 30 s de plus, sinon il tue le proxy avant la fin. Docker Compose : `PROXY_STOP_GRACE_PERIOD=330s` avec `PROXY_DRAIN_SECONDS=300`. systemd : `TimeoutStopSec`. Kubernetes : `terminationGracePeriodSeconds`.
- **Agent Control** ne prend plus de connexion et ferme les liaisons qui attendent : les agents vont sur les autres instances. Les sessions des sites qui passent par lui finissent ; une révocation les coupe toujours.
- **Une session attribuée à ce proxy ne peut pas s'ouvrir ailleurs** : elle est refusée (`503`) jusqu'à son retour. Une nouvelle demande peut tomber sur une autre instance.
- **Une connexion SSH sans rien d'ouvert ne retient pas le proxy** : un `ssh -N` dont aucun tunnel ne sert est coupé.

## Adresses internes : port ou socket Unix (ADR-0235)

Les services d'une même machine se parlent par sockets Unix. Le mTLS, les identités et les règles d'appelants sont ceux d'un port. **C'est le défaut** : sans réglage, chaque service écoute sur `/run/openbastion/<service>/internal.sock` et cherche les autres au même endroit. Docker Compose le fait pour vous.

**Le port se demande, avec `PORT`**, dans trois cas : des services sur plusieurs machines, Kubernetes, ou un outil de métriques qui ne sait lire `/metrics` que par TCP. Donnez alors aussi à chaque appelant l'adresse `https://hôte:port`. Un service n'ouvre jamais un port à la place d'une socket inutilisable : il refuse de démarrer.

| Variable | Rôle |
|---|---|
| `INTERNAL_LISTEN` | Où un service interne écoute : une ou plusieurs adresses séparées par des virgules, `unix:///chemin` ou `tcp://hôte:port` (`tcp://:8081` pour toutes les interfaces). Par défaut, la socket du service. Avec `PORT` en même temps, le service refuse de démarrer. Sans effet sur la Gateway, dont l'écoute est publique. |
| `GRPC_LISTEN` | La même chose pour l'écouteur gRPC du Video Recorder, avec `GRPC_PORT` à la place de `PORT`. |
| `PORT`, `GRPC_PORT` | Un port TCP à la place de la socket. Le Video Recorder a deux écouteurs : donner les deux. Pour la Gateway, `PORT` est son port public. |
| `VAULT_URL`, `AUDIT_URL`, `AUTHORIZATION_URL`, `AUTHENTICATION_URL`, `SESSION_BROKER_URL`, `WORKFLOW_SERVICE_URL`, `COMMAND_RECORDER_URL`, `RECORDER_URL`, `SSH_PROXY_URL(S)`, `RDP_VNC_PROXY_URL(S)`, `DATABASE_PROXY_URL(S)`, `KUBERNETES_PROXY_URL(S)`, `VIDEO_RECORDER_GRPC_URL` | L'adresse d'un pair : `unix:///chemin`, `tcp://hôte:port` ou `https://hôte:port` (les deux dernières sont équivalentes). `openbastion-cli` accepte les mêmes dans `-authn` et `-audit`. |
| `INTERNAL_SOCKET_DIR` | Le répertoire qui contient les sockets des services de la machine, `/run/openbastion` par défaut. Même valeur pour tous les services : les adresses par défaut en partent, et la Gateway refuse un proxy dont la socket est ailleurs. |
| `RDP_VNC_PROXY_PUBLIC_ENDPOINT` | Où la Gateway joint ce proxy RDP/VNC : `hôte:port` ou `unix:///chemin`. Par défaut, la première adresse où il écoute. |

Hors de Docker Compose, un répertoire par service suffit :

```sh
install -d -o openbastion -g openbastion -m 0750 /run/openbastion/password-vault   # et ainsi de suite
```

Pour garder un port :

```sh
PORT=8081                                # le Vault
VAULT_URL=https://password-vault:8081    # ses appelants
```

- **Le répertoire est créé par vous**, un par service. Le service refuse de démarrer s'il manque, ou si d'autres que son propriétaire et son groupe peuvent y écrire. `/run` est vidé à chaque redémarrage de la machine : le recréer avec `tmpfiles.d` ou `RuntimeDirectory=` de systemd.
- **Un appelant d'un autre utilisateur Unix** doit être dans le groupe de la socket (mode `0660`). Cela ouvre la socket, pas le service : le certificat décide toujours.
- **Pour passer d'un port à une socket sans coupure**, écouter sur les deux (`unix://…,tcp://:8081`), changer les appelants un par un, puis retirer le port.
- **Refusés au démarrage** : un autre schéma, un chemin relatif ou non canonique, un chemin de plus de 107 octets, `unix://` avec `INTERNAL_TLS=disabled`, une socket déjà tenue par une instance vivante. Une socket laissée par un arrêt brutal est remplacée. Le fichier voisin `….lock` reste en place, c'est voulu.
- **Les ports qui restent** : celui de la Gateway et celui du protocole SSH, où les personnes se connectent, et ceux de PostgreSQL, de Redis et du stockage S3.
- **Changer l'adresse d'un proxy** peut attribuer une session ouverte à un autre proxy quand il y en a plusieurs : terminer les sessions avant. La Gateway et le Broker se mettent à jour ensemble : une Gateway plus ancienne refuse une socket donnée par le Broker.

## Adresses que les cibles peuvent avoir (ADR-0222)

Le proxy SSH, le proxy RDP/VNC, le Database Proxy, le Kubernetes Proxy et le Password Vault ne se connectent pas à n'importe quelle adresse. L'adresse est jugée après la résolution DNS, au moment de se connecter.

| Adresse de la cible | Par défaut | Peut être ouverte |
|---|---|---|
| Privée (RFC 1918, `fc00::/7`) ou publique | permise | — |
| Boucle locale, lien local, `100.64.0.0/10` (Tailscale, certains opérateurs), plages de documentation et de test | **refusée** | oui, par `TARGET_ALLOWED_CIDRS` |
| Non spécifiée, multicast, `240.0.0.0/4`, métadonnées cloud (`169.254.169.254`, `168.63.129.16`, `100.100.100.200`, `fd00:ec2::254`) | **refusée** | non |

| Variable | Rôle |
|---|---|
| `TARGET_ALLOWED_CIDRS` | Exceptions, séparées par des virgules : `100.64.0.0/10,127.0.0.0/8`. Les tunnels SSH n'en bénéficient pas. |
| `TARGET_DENIED_CIDRS` | Plages à refuser en plus. Elle l'emporte sur l'autre, et vaut aussi pour les tunnels. |
| `TARGET_CLUSTER_SERVICES` | Services d'un cluster Kubernetes ouverts un par un malgré `TARGET_DENIED_CIDRS` : `db.shop.svc.cluster.local:5432=10.43.7.9`, séparés par des virgules, 64 au plus (ADR-0242). Seuls ce nom entier et ce port sont ouverts, et seulement si le nom répond cette adresse. Les tunnels SSH n'en bénéficient pas. Le chart l'écrit depuis `network.clusterServices`. |

- **Donnez les mêmes valeurs aux cinq services** : `ssh-proxy`, `rdp-vnc-proxy`, `database-proxy`, `kubernetes-proxy` et `password-vault`. Le `docker-compose.yml` livré le fait à partir de votre `.env`.
- **Déclarez dans `TARGET_DENIED_CIDRS` les réseaux de la plateforme** (services OpenBastion, PostgreSQL, API Kubernetes) : ce sont des adresses privées, donc permises sinon. Ne le faites pas si une cible se trouve sur le même réseau.
- 32 préfixes au plus dans chacune. Un préfixe illisible ou mal aligné (`10.0.0.1/8`), ou une exception qui ouvrirait une plage toujours refusée, **arrête le service** au démarrage.
- Les valeurs en vigueur sont dans le journal de démarrage et à l'audit (`proxy.target_policy_loaded`, `vault.target_policy_loaded`).
- Un refus écrit `session.target_refused` ou `vault.target_refused`, avec l'adresse résolue (`address`) et la raison (`category`). `cluster_service_moved` : un service ouvert du cluster ne répond plus à l'adresse que vous aviez relevée. L'opérateur lit seulement que la cible est injoignable.
- Les adresses des KDC Kerberos d'un compte RDP suivent la même règle.

## Database Proxy (ADR-0237)

Il sert l'atelier de bases de données de la console. Au Session Broker, `DATABASE_PROXY_URL` (ou `DATABASE_PROXY_URLS` pour plusieurs instances) donne son adresse ; sur la même machine, c'est par défaut sa socket. Avec `PORT`, son port habituel est 8092, à ne jamais publier.

| Variable du Database Proxy | Rôle |
|---|---|
| `DATABASE_ENGINES` | Moteurs servis, séparés par des virgules. **Vide : aucun.** Valeurs connues : `postgresql`, `mysql`, qui sert MySQL et MariaDB, `redis`, qui sert Redis et Valkey, `mongodb` et `sqlserver`. |
| `TARGET_TLS_ROOTS_FILE` | Autorités (PEM) qui signent les certificats des bases. **Obligatoire** dès qu'un moteur est servi. |
| `VAULT_URL`, `AUDIT_URL`, `COMMAND_RECORDER_URL` | Services appelés. Sans le Command Recorder ou l'Audit Service, aucune requête ne part. |
| `DATABASE_PROXY_PUBLIC_ENDPOINT` | Où la Gateway joint cette instance : `hôte:port` ou `unix:///chemin`. Par défaut, la première adresse où elle écoute. |
| `TARGET_ALLOWED_CIDRS`, `TARGET_DENIED_CIDRS` | Voir ci-dessus. |

| Borne | Défaut | De – à |
|---|---|---|
| `DATABASE_CONNECT_TIMEOUT_SECONDS` | 10 | 1 – 15 |
| `DATABASE_MAX_ROWS` | 1000 | 1 – 10000 |
| `DATABASE_STATEMENT_TIMEOUT_SECONDS` | 60 | 1 – 900 |
| `DATABASE_STATEMENT_TIMEOUT_MAX_SECONDS`, ce que l'opérateur peut choisir | 900 | 1 – 900 |
| `DATABASE_IDLE_TRANSACTION_SECONDS` | 300 | 1 – 3600 |
| `DATABASE_MAX_CONNECTIONS`, `DATABASE_MAX_CONNECTIONS_PER_TARGET`, `DATABASE_MAX_CONNECTIONS_PER_USER` | 256, 32, 8 | par instance |
| `DATABASE_RESULT_MEMORY_MIB`, résultats en cours de lecture | 512 | 16 – 16384 |

**Un compte par session (ADR-0240).** Éteint par défaut, PostgreSQL 16 ou plus récent. Chaque connexion d'une session a son propre compte sur la base, créé par le Vault et supprimé à la fin de la session. Le Vault doit donc pouvoir joindre les bases. Mettez à jour le Vault, le Session Broker et le Database Proxy ensemble avant de l'allumer. Le réglage de chaque compte est décrit dans [Comptes privilégiés](../administration/privileged-accounts.md#un-compte-par-session-postgresql-adr-0240). Un compte réglé ainsi ne redevient pas partagé. Une session ouvre au plus 50 connexions, fermées comprises. Avec Docker Compose, ajoutez `docker-compose.database-accounts.yml`. Une fois l'option employée, ne l'éteignez que quand aucun compte de session ne reste : éteinte, elle arrête aussi leur suppression (le Vault le dit à son démarrage).

| Variable du Password Vault | Rôle |
|---|---|
| `DATABASE_PER_SESSION_ACCOUNTS` | `true` permet de faire d'un compte PostgreSQL le créateur des comptes de session. **Défaut : `false`.** Toute autre valeur arrête le service. |
| `TARGET_TLS_ROOTS_FILE` | Autorités (PEM) qui signent les certificats des bases. Obligatoire avec l'option précédente. Mêmes autorités que le Database Proxy. |

**Clients natifs (ADR-0139).** Éteints par défaut. Ils ouvrent un port de plus, le seul du proxy à publier vers les postes.

| Variable du Database Proxy | Rôle |
|---|---|
| `DATABASE_NATIVE_LISTEN` | Où il écoute, par moteur : `postgresql=0.0.0.0:5432,mysql=0.0.0.0:3306,redis=0.0.0.0:6379,mongodb=0.0.0.0:27017,sqlserver=0.0.0.0:1433`. Servis aujourd'hui : `postgresql`, `mysql` (MySQL et MariaDB), `redis` (Redis et Valkey), `mongodb` et `sqlserver` ; `DATABASE_ENGINES` doit les nommer aussi. **Vide : aucun client natif.** |
| `DATABASE_NATIVE_PUBLIC_ENDPOINT` | L'adresse que les personnes utilisent, sous la même forme : `postgresql=db.bastion.example.com:15432`. Un nom ou une adresse **propre à cette instance** : un ticket ne vaut que sur celle qui l'a émis. |
| `DATABASE_NATIVE_TLS_CERT_FILE`, `DATABASE_NATIVE_TLS_KEY_FILE` | Le certificat présenté (avec sa chaîne) et sa clé, en PEM. Il doit porter le nom ci-dessus et venir d'une autorité que les postes connaissent, pas de la PKI interne. Pour `redis-cli`, qui ne vérifie pas le nom, préférez une autorité à vous à une autorité publique. Renouvelé : redémarrez le proxy. |

Un réglage incomplet ou faux arrête le service. Le proxy accepte 128 connexions pas encore authentifiées, 16 par adresse, et leur laisse 15 secondes.

Une valeur hors bornes arrête le service. Les limites de connexions valent **par instance** : deux instances en acceptent deux fois plus.

## Kubernetes Proxy (ADR-0238)

Il ouvre un shell enregistré dans un pod, depuis le terminal web des deux consoles. Au Session Broker, `KUBERNETES_PROXY_URL` (ou `KUBERNETES_PROXY_URLS` pour plusieurs instances) donne son adresse ; sur la même machine, c'est par défaut sa socket. Avec `PORT`, son port habituel est 8093, à ne jamais publier.

**La Gateway doit aussi avoir `WEB_SSH_TERMINAL_ENABLED=true`**, avec son registre Redis : malgré son nom, cette variable commande tous les terminaux web.

| Variable du Kubernetes Proxy | Défaut | Rôle |
|---|---|---|
| `KUBERNETES_ENABLED` | `false` | Ouvre des sessions. Autre chose que `true` ou `false` arrête le service au démarrage. |
| `KUBERNETES_MAX_SESSIONS` | 100 | Shells ouverts à la fois sur cette instance, de 1 à 1000. |
| `KUBERNETES_TERMINAL_MAX_BYTES_PER_SECOND` | 1048576 | Débit par session, dans chaque sens. |
| `KUBERNETES_PROXY_PUBLIC_ENDPOINT` | son écoute | Où la Gateway joint cette instance : `hôte:port` ou `unix:///chemin`. |
| `VAULT_URL`, `AUDIT_URL`, `COMMAND_RECORDER_URL` | leurs sockets | Services appelés. Sans le Command Recorder ou l'Audit Service, aucun shell ne s'ouvre. |
| `TARGET_ALLOWED_CIDRS`, `TARGET_DENIED_CIDRS` | | Voir plus haut. |

L'autorité du cluster n'est pas ici : elle est dans chaque compte.

## Host Telemetry et le Security Agent (ADR-0251)

Pour savoir qui entre sur un hôte sans passer par OpenBastion. **Éteint par défaut** : sans `HOST_TELEMETRY_URL`, la Gateway répond `501` sur `/hosts` et `/host-events`. Avec [Docker Compose](../../deploy/docker-compose/README.md#monitored-hosts-adr-0251) ou [Kubernetes](kubernetes.md#12-hôtes-surveillés), suivez leur guide : ils posent ce qui suit.

1. Mettez d'abord à jour `authorization`, `audit-service`, `session-broker` et `api-gateway`.
2. Émettez le certificat `host-telemetry` : `openbastion-pki all` le fait avec les autres.
3. Donnez au service sa base PostgreSQL, et lancez-le.
4. Donnez son adresse interne à la Gateway, dans `HOST_TELEMETRY_URL`.
5. Publiez **seulement** `HOST_AGENT_LISTEN`, en TCP : un répartiteur ne doit pas terminer le TLS.
6. Suivez [le guide](../administration/host-monitoring.md).

| Variable de Host Telemetry | Défaut | Rôle |
|---|---|---|
| `HOST_AGENT_PUBLIC_ENDPOINT` | **obligatoire** | `hôte:port` que les agents appellent. Donné à chaque enrôlement. |
| `HOST_AGENT_LISTEN` | `:8444` | Où il attend les agents. |
| `HOST_TELEMETRY_RETENTION_DAYS` | `30` | Jours de conservation, de 1 à 365. Toute autre valeur arrête le service au démarrage. La réduire efface ce qui dépasse, dans l'heure. |
| `HOST_TELEMETRY_BASTION_ADDRESSES` | vide | **À renseigner.** Les adresses d'où OpenBastion se connecte à vos cibles, telles qu'elles les voient : celles du SSH Proxy, ou de la traduction d'adresses. Adresses ou réseaux, séparés par des virgules. Pour les hôtes d'un site isolé, `site=adresse` : celle de son agent. Exemple : `10.0.0.2,10.1.0.0/24,lyon=10.60.0.5`. Vide, toute session sans certificat éphémère est dite hors du bastion ; le service le rappelle au démarrage. Un réseau plus large que `/8` (`/32` en IPv6) arrête le service : tout y passerait pour OpenBastion. |
| `SESSION_BROKER_URL` | son socket | Confirme les numéros de session. S'il ne répond pas, ces connexions restent « en attente ». |
| `DATABASE_URL` | mémoire | Sa base. Sans elle, tout est perdu à l'arrêt : développement seulement. Ce sont des données personnelles : donnez-lui la sienne. |
| `AUTHORIZATION_URL`, `AUDIT_URL` | leurs sockets | Services appelés. Sans l'Audit Service, rien n'est lu ni administré, mais les agents sont reçus. |
| `PORT` | aucun | Port interne, 8095 d'habitude, à ne jamais publier. |

`INTERNAL_TLS=disabled` l'empêche de démarrer. Plusieurs instances partagent une base, sans réglage. Comptez 400 à 450 octets par événement dans PostgreSQL, index compris : un hôte de 1 000 connexions par jour prend 13 Mo pour 30 jours. Une instance a reçu 99 000 événements par seconde en paquets pleins et 2 300 envoyés un par un, avec sa base sur la même machine à 4 cœurs : ce n'est pas elle qui limite. La limite est celle de chaque hôte, 10 par seconde après 20 000 d'avance.

**Si vous remplacez l'autorité de l'installation**, donnez la nouvelle à chaque agent avant de retirer l'ancienne, dans `authority` de `/etc/openbastion-security-agent/agent.json`, puis redémarrez-le.

## Agent Control et l'agent (ADR-0250)

Pour joindre des cibles dans des sites isolés. **Éteint par défaut** : sans `AGENT_CONTROL_URL`, la Gateway répond `501` sur `/sites`, et aucun compte ne peut nommer de site. Avec [Docker Compose](../../deploy/docker-compose/README.md#remote-sites-adr-0250) ou [Kubernetes](kubernetes.md#11-sites-isolés), suivez leur guide : ils posent tout ce qui suit.

1. Émettez le certificat `agent-control` : `openbastion-pki all` le fait avec les autres.
2. Donnez au service sa base PostgreSQL, et lancez-le.
3. Donnez son adresse interne à la Gateway, au Password Vault et à chaque proxy qui sert des cibles de sites.
4. Publiez **seulement** `AGENT_LISTEN`, en TCP : un répartiteur ne doit pas terminer le TLS, ni envoyer toujours un même agent à la même instance.

| Variable d'Agent Control | Défaut | Rôle |
|---|---|---|
| `AGENT_PUBLIC_ENDPOINT` | **obligatoire** | `hôte:port` que les agents appellent. Donné à chaque enrôlement. |
| `AGENT_LISTEN` | `:8443` | Où il attend les agents. |
| `DATABASE_URL` | mémoire | Sa base. Sans elle, tout est perdu à l'arrêt : développement seulement. |
| `AGENT_CONTROL_INSTANCE` | nom de l'hôte | Nom de cette instance. Deux instances ont deux noms. |
| `AUTHORIZATION_URL`, `AUDIT_URL` | leurs sockets | Services appelés. Sans l'Audit Service, aucun tunnel ne s'ouvre. |
| `PORT` | aucun | Port interne, 8094 d'habitude, à ne jamais publier. |
| `PROXY_DRAIN_SECONDS` | `0` | Comme pour un proxy, [plus haut](#arrêter-un-proxy-sans-couper-les-sessions-ouvertes-adr-0241). |

`INTERNAL_TLS=disabled` l'empêche de démarrer : les agents le reconnaissent à son certificat.

| `AGENT_CONTROL_URL`, adresse interne d'Agent Control, donnée à | Sans elle |
|---|---|
| Gateway | `501` sur `/sites`, et aucun compte ne peut nommer de site |
| SSH Proxy, RDP/VNC Proxy, Database Proxy, Kubernetes Proxy | Ce proxy refuse les sessions des comptes qui ont un site |
| Password Vault | Ni rotation, ni compte par session, pour un compte qui a un site (`400`) |

Les agents gardent une copie de l'autorité de l'installation. **Si vous la remplacez, donnez la nouvelle à chaque agent avant de retirer l'ancienne**, dans `authority` de son `agent.json`, puis redémarrez-le.

| Variable de l'agent | Rôle |
|---|---|
| `TARGET_ALLOWED_CIDRS`, `TARGET_DENIED_CIDRS` | Voir plus haut. Jugées en plus de sa liste `allowed-targets`, qui ne peut que restreindre. |

La garde d'adresse des proxies ne juge pas l'adresse d'une cible de site : c'est l'agent qui le fait.

## Cibles déclarées dans Kubernetes (ADR-0242)

Éteint par défaut, et pour une installation sur Kubernetes seulement. Le chart pose toutes ces variables à partir de `targetDiscovery` : partez du [guide](kubernetes.md#9-déclarer-les-cibles-depuis-kubernetes).

| Variable du Password Vault | Rôle |
|---|---|
| `TARGET_DISCOVERY_NAMESPACES` | Espaces de noms autorisés à déclarer des cibles, séparés par des virgules, 64 au plus, sans joker. **Vide : aucun.** |
| `TARGET_DISCOVERY_CLUSTER_ADDRESS` | API du cluster, `hôte:port`, pour les déclarations qui visent des pods. Sans elle, ces déclarations sont refusées. |
| `TARGET_DISCOVERY_CLUSTER_CA_FILE`, `TARGET_DISCOVERY_CLUSTER_SERVER_NAME` | Autorité (PEM) et nom du certificat de cette API. Les trois vont ensemble. |

| Variable de `target-discovery` | Défaut | Rôle |
|---|---|---|
| `TARGET_DISCOVERY_NAMESPACES` | — | La même liste qu'au Vault. Obligatoire. |
| `TARGET_DISCOVERY_INTERVAL_SECONDS` | `30` | Temps entre deux lectures, de 5 à 3600. |
| `TARGET_DISCOVERY_API_URL` | `https://kubernetes.default.svc` | API du cluster où il tourne, en HTTPS. |
| `TARGET_DISCOVERY_TOKEN_FILE`, `TARGET_DISCOVERY_API_CA_FILE` | ceux d'un pod Kubernetes | Son jeton et l'autorité de cette API, relus à chaque lecture. |
| `VAULT_URL` | | Le Password Vault, qu'il joint avec son certificat `target-discovery`. |

`target-discovery` n'ouvre aucun port et n'a pas de sonde : s'il ne lit plus, l'onglet **Cibles déclarées** le dit, avec la date de la dernière lecture.

Une valeur illisible arrête le Vault ou `target-discovery`. L'adresse déclarée suit les mêmes règles que celle d'un compte ([ci-dessus](#adresses-que-les-cibles-peuvent-avoir-adr-0222)). Changer le cluster change l'empreinte des déclarations de pods : une adoption commencée avant est refusée (`409`).

## Réévaluation des sessions ouvertes (ADR-0223)

Le Session Broker vérifie de nouveau, à chaque connexion, à l'approbation d'une demande, puis régulièrement pendant la session, que l'utilisateur est actif, que le compte n'est pas désactivé et que les politiques permettent toujours la session et ses capacités (tunnel, presse-papiers). Sinon il la coupe.

| Variable du Session Broker | Rôle |
|---|---|
| `SESSION_REEVALUATION_SECONDS` | Intervalle entre deux vérifications d'une session. 60 par défaut, de 10 à 3600. |
| `SESSION_REEVALUATION_GRACE_SECONDS` | Durée pendant laquelle une session ordinaire reste ouverte si Authentication, Authorization ou le Vault ne répond pas. 300 par défaut, de 60 à 3600. |
| `AUTHENTICATION_URL` | Adresse du service Authentication. **Nécessaire** : sans réponse de ce service, `connect` répond `503`. |

| Variable d'Authentication, d'Authorization et du Password Vault | Rôle |
|---|---|
| `SESSION_BROKER_URL` | Adresse du Session Broker (sa socket par défaut), à qui chacun signale ce qui peut retirer un droit : politique `deny`, rôles changés à la connexion, compte désactivé. La vérification a alors lieu aussitôt, sans attendre l'intervalle. |

| Variable du SSH Proxy et du Kubernetes Proxy | Rôle |
|---|---|
| `SESSION_BROKER_URL` | Adresse du Session Broker (sa socket par défaut), à qui le proxy demande l'approbation d'une ligne de commande (ADR-0228). Sans réponse, une ligne sous `review` est refusée ; le reste de la session continue. |

- Une valeur hors bornes arrête le Broker au démarrage. Il n'y a pas de valeur « désactivé ».
- **Une panne d'un de ces trois services plus longue que la grâce coupe toutes les sessions ordinaires.** Les sessions break-glass n'y cèdent pas ; seul un refus les coupe. L'alerte `session.reevaluation_unavailable` part au premier échec.
- Le signalement n'est pas nécessaire au service : Broker injoignable, il est représenté toutes les 5 secondes pendant une heure, et le balayage coupe de toute façon. Il demande `DATABASE_URL` ; en mémoire, seul le balayage agit.
- `openbastion_session_reevaluation_requests_total` compte les changements signalés (`recorded`) et répétés (`replayed`).
- `/metrics` donne les réévaluations par issue (`openbastion_session_reevaluations_total`), le retard du balayage (`openbastion_session_reevaluation_lag_seconds`) et les sessions en attente d'une réponse (`openbastion_sessions_in_reevaluation_grace`).

## Clés de sécurité WebAuthn (ADR-0065)

`WEBAUTHN_RP_ID` et `WEBAUTHN_ORIGINS` vont ensemble ; `MFA_PHISHING_RESISTANT_ROLES` les exige. Détail : [`../administration/second-factor.md`](../administration/second-factor.md).

## Connexion par passkey (ADR-0176)

`WEBAUTHN_PASSKEY_LOGIN=on` permet à une passkey — un identifiant WebAuthn découvrable, enrôlé avec la vérification de l'utilisateur exigée — de connecter sans mot de passe, rôles stricts compris. **Désactivé par défaut** (vide ou `off`) ; toute autre valeur, ou `on` sans `WEBAUTHN_RP_ID` et `WEBAUTHN_ORIGINS`, empêche le service de démarrer. La migration `015_passkeys.sql` ajoute le genre et les drapeaux de sauvegarde des clés, et la table des défis. Détail : [`../administration/second-factor.md`](../administration/second-factor.md).

## Codes de récupération (ADR-0177)

`MFA_RECOVERY_CODES=on` permet à un titulaire de générer dix codes à usage unique, chacun valable pour une connexion à la place de son second facteur. **Désactivé par défaut** (vide ou `off`) ; toute autre valeur, ou `on` sans second facteur configuré (`MFA_REQUIRED_ROLES` et `MFA_SECRET_KEY_HEX`), empêche le service de démarrer. La clé des empreintes dérive de `MFA_SECRET_KEY_HEX` : pas de secret de plus. Jamais pour un rôle de `MFA_PHISHING_RESISTANT_ROLES`. Détail : [`../administration/second-factor.md`](../administration/second-factor.md).

`MFA_TRUST_DEVICE_DAYS` (Authentication Service) autorise un titulaire à faire confiance à son profil de navigateur après une preuve TOTP ou WebAuthn : `0` désactive la fonction (défaut), `1` à `30` fixe la durée en jours. Toute autre valeur, ou une valeur positive sans MFA natif configuré, empêche le service de démarrer. La dispense ne s'applique jamais à un rôle de `MFA_PHISHING_RESISTANT_ROLES` ni à OIDC ; le mot de passe reste requis. Le cookie est HttpOnly, SameSite Strict et Secure en HTTPS. Détail : [`../administration/second-factor.md`](../administration/second-factor.md).

`MFA_PUSH_APPROVAL=on` (Authentication Service) ajoute le facteur d'approbation depuis une session déjà ouverte, avec recopie d'un nombre à deux chiffres. **Désactivé par défaut** (`off`) ; exige `MFA_REQUIRED_ROLES` et le MFA natif configuré ; les rôles stricts n'y ont jamais accès. Une demande dure deux minutes, trois demandes au plus par défi, une seule en attente par compte ; la page de connexion interroge le résultat au plus une fois par seconde. L'Admin UI et le User Portal recherchent les demandes toutes les dix secondes. Détail : [`../administration/second-factor.md`](../administration/second-factor.md).

## Verrou d'un identifiant de connexion (ADR-0181)

L'Authentication Service verrouille un identifiant après `LOGIN_LOCKOUT_THRESHOLD` échecs (défaut **10**, de 3 à 100 ; `0` le désactive) dans `LOGIN_LOCKOUT_WINDOW` (défaut **15m**), pendant `LOGIN_LOCKOUT_DURATION` (défaut **15m**, au plus 24 h). Il est **actif par défaut**, que l'identifiant porte un compte ou non. Une valeur hors bornes empêche le service de démarrer. La clé de l'empreinte des identifiants dérive de `TOKEN_SIGNING_KEY_HEX` : il n'y a pas de secret de plus à déployer. Détail et levée du verrou : [`../administration/login-lockout.md`](../administration/login-lockout.md).

## Second facteur TOTP (ADR-0062)

`MFA_REQUIRED_ROLES` (les rôles qui l'exigent) et `MFA_SECRET_KEY_HEX` (64 chiffres hexadécimaux, hors de la base) vont ensemble. Enrôlement, remise à zéro et règles : [`../administration/second-factor.md`](../administration/second-factor.md).

## Connexion par annuaire LDAP ou Active Directory (ADR-0061)

L'Authentication Service peut laisser un annuaire vérifier le mot de passe de ses utilisateurs : `LDAP_URL`, `LDAP_SCHEMA` (`ad` ou `rfc`), `LDAP_BIND_DN`, `LDAP_BIND_PASSWORD_FILE` (fichier `0600`), `LDAP_USER_BASE_DN`, `LDAP_GROUP_BASE_DN` et `LDAP_ROLE_MAP_FILE` vont ensemble, `LDAP_CA_FILE` en option. Toujours sur TLS. La table des rôles, les deux schémas et les refus sont décrits dans [`../administration/identity-providers.md`](../administration/identity-providers.md).

`DIRECTORY_RESYNC_INTERVAL` (défaut **15m**, de `5m` à `24h`) dit tous les combien les comptes de chaque annuaire sont relus (ADR-0229). Une valeur hors bornes empêche le service de démarrer, et il n'y a pas de valeur pour l'arrêter. Il n'est pas utilisé sans annuaire. Une seule réplique relit un annuaire à la fois ; donnez la même valeur à toutes.

## Plusieurs fournisseurs d'identité (ADR-0076)

`IDENTITY_PROVIDERS_FILE` déclare plusieurs émetteurs OIDC et plusieurs annuaires à la fois, à la place des variables `OIDC_*` et `LDAP_*` (les deux ensemble : refus de démarrer). Le fichier, vérifié en entier, ne contient aucun secret mais ne doit être modifiable que par son propriétaire. Son format, la reprise des comptes existants et les refus sont décrits dans [`identity-providers.md`](../administration/identity-providers.md#plusieurs-fournisseurs-à-la-fois-adr-0076).

## Fournisseur SAML 2.0 (ADR-0243)

La liste `saml` de `IDENTITY_PROVIDERS_FILE`. Aucune nouvelle variable. Chaque entrée nomme un fichier de certificat (`certificate_file`). Sur Kubernetes, ce fichier et les autres que nomme `IDENTITY_PROVIDERS_FILE` se déclarent dans les valeurs du chart : [`kubernetes.md`](kubernetes.md#10-brancher-vos-fournisseurs-didentité). L'Authentication Service n'appelle jamais le fournisseur ; seul le navigateur doit le joindre. Voir [`identity-providers.md`](../administration/identity-providers.md#un-fournisseur-saml-20-adr-0243).

## SCIM (ADR-0244)

`"scim": {}` dans une entrée `oidc` ou `saml` de `IDENTITY_PROVIDERS_FILE` ouvre `/scim/v2/` à ce fournisseur. Les variables `OIDC_*` ne le permettent pas. La Gateway a un budget à part (`SCIM_REQUEST_BURST`, `SCIM_REQUEST_RATE_PER_MINUTE`, plus haut). Le secret se crée par la CLI, jamais par un fichier. Le fournisseur appelle la Gateway : elle doit lui être joignable en HTTPS, au moins sur `/scim/v2/`. Voir [`identity-providers.md`](../administration/identity-providers.md#recevoir-les-départs-par-scim-adr-0244).

## Microsoft Entra ID (ADR-0079)

Une entrée `oidc` de `IDENTITY_PROVIDERS_FILE` de profil `entra` (`"profile": "entra"`, `"tenant_id": "<GUID>"`) est liée à un seul tenant : son émetteur doit être exactement `https://login.microsoftonline.com/<tenant_id>/v2.0`, et chaque jeton doit porter ce tenant (`tid`). Aucune nouvelle variable. L'Authentication Service doit joindre `login.microsoftonline.com` en HTTPS (par `HTTPS_PROXY` si la sortie passe par un proxy). Voir [`identity-providers.md`](../administration/identity-providers.md#microsoft-entra-id-adr-0079).

## L'émetteur de chaque fournisseur OIDC (ADR-0078)

L'Authentication Service retient l'émetteur de chaque fournisseur OIDC (table `identity_provider_bindings`), et refuse de démarrer si un fournisseur est configuré avec un autre. `OIDC_PREVIOUS_ISSUER` (avec les variables `OIDC_*`) et le champ `previous_issuer` d'une entrée de `IDENTITY_PROVIDERS_FILE` déclarent un changement : l'ancien émetteur, exactement. Le changement est écrit à l'audit avant d'être retenu, et demande donc que l'Audit Service réponde à ce démarrage. `OIDC_PREVIOUS_ISSUER` sans OIDC, ou avec `IDENTITY_PROVIDERS_FILE` : refus de démarrer. Voir [`identity-providers.md`](../administration/identity-providers.md#chaque-fournisseur-oidc-garde-son-émetteur-adr-0078).

## Les domaines d'un fournisseur OIDC (ADR-0180)

`OIDC_DOMAINS` (avec les variables `OIDC_*`, liste séparée par des virgules) et le champ `domains` d'une entrée `oidc` de `IDENTITY_PROVIDERS_FILE` déclarent les domaines dont l'identifiant est orienté vers ce fournisseur : la page de connexion envoie `alice@example.com` chez le fournisseur de `example.com`. Chaque domaine en minuscules ASCII (Punycode pour un nom internationalisé), au moins deux étiquettes, sans joker ni point final ; 32 au plus par fournisseur ; un domaine déclaré deux fois, une syntaxe invalide, `OIDC_DOMAINS` sans OIDC ou avec `IDENTITY_PROVIDERS_FILE` : refus de démarrer. Sans domaine déclaré, rien ne change. Voir [`identity-providers.md`](../administration/identity-providers.md#orienter-un-identifiant-par-son-domaine-adr-0180).

## Recherche dans les enregistrements (ADR-0080)

`SEARCH_AUDIT_KEY_FILE` (Command Recorder, facultatif) : un fichier `0600` qui contient 32 octets en hexadécimal (`openssl rand -hex 32`). Il active `GET /recordings/search` et sert à l'empreinte du texte cherché écrite à l'audit. Absent : la recherche répond `404`. Un fichier lisible par d'autres, ou qui ne contient pas 32 octets en hexadécimal : refus de démarrer. Voir [`audit-and-compliance.md`](../administration/audit-and-compliance.md#chercher-dans-les-commandes-enregistrées-adr-0080).

## Intégrité des métadonnées de session (ADR-0116)

`AUDIT_POINT_KEYS_FILE`, `AUDIT_POINT_INTERVAL_SECONDS`, `S3_*` et `TRANSIT_*` (Audit Service, facultatifs, tout ou rien) : points de contrôle signés et archives copiées dans un bucket verrouillé (ADR-0230). Absents : désactivés. Valeurs, droits et vérification : [`../administration/audit-and-compliance.md`](../administration/audit-and-compliance.md).

`AUDIT_FULL_CHECK_SECONDS` (Audit Service, facultatif) : délai entre deux vérifications complètes de la chaîne d'audit, 300 par défaut, de 60 à 3600 (ADR-0248). Hors bornes : refus de démarrer. Voir [`../administration/audit-and-compliance.md`](../administration/audit-and-compliance.md#vérification-complète-de-la-chaîne-en-continu-adr-0248).

`AUDIT_EXPORT_URL`, `AUDIT_EXPORT_NAME`, `AUDIT_EXPORT_START`, `AUDIT_EXPORT_CA_FILE`, `AUDIT_EXPORT_CERT_FILE`, `AUDIT_EXPORT_KEY_FILE` et `AUDIT_EXPORT_TOKEN_FILE` (Audit Service, facultatifs, tout ou rien) : export du journal vers un SIEM (ADR-0227). Absents : désactivé. Ouvrez à l'Audit Service le réseau vers le collecteur. Valeurs et surveillance : [`../administration/audit-and-compliance.md`](../administration/audit-and-compliance.md#export-du-journal-vers-un-siem-adr-0227).

`SESSION_METADATA_HMAC_KEY_FILE` (Session Broker, **obligatoire avec `DATABASE_URL`**) : un fichier `0600` qui contient 32 octets en hexadécimal (`openssl rand -hex 32`). Le Broker signe chaque ligne `sessions` (HMAC-SHA-256) sous cette clé, que PostgreSQL ne détient jamais ; une ligne dont le MAC ne se vérifie pas n'est jamais utilisée. `SESSION_METADATA_HMAC_KEY_ID` nomme la clé (`k1` par défaut), écrit avec chaque ligne. **Rotation** : mettre la nouvelle clé dans `SESSION_METADATA_HMAC_KEY_FILE` (avec un nouvel `SESSION_METADATA_HMAC_KEY_ID`) et l'ancienne dans `SESSION_METADATA_HMAC_PREVIOUS_KEY_FILE` et `SESSION_METADATA_HMAC_PREVIOUS_KEY_ID`. Le Broker re-signe alors, par lots de 200 chaque minute, toutes les lignes encore sous l'ancienne, après les avoir vérifiées sous elle et comparées à leur tête dans l'Audit Service : une ligne altérée ou revenue en arrière n'est jamais re-signée, elle reste refusée et le journal la nomme. Quand le journal dit « every session row is signed under the current key », l'ancienne clé peut être retirée. Au démarrage, le journal dit combien de lignes sont signées sous une clé que le processus ne détient pas (elles sont refusées). Absent, lisible par d'autres, ou qui ne contient pas 32 octets en hexadécimal : refus de démarrer. En Compose, le job `pki` la tire une seule fois dans `/pki/session-broker/session-metadata.key` et ne la régénère jamais : **une clé perdue rend toutes les sessions illisibles**. Voir [`upgrades.md`](upgrades.md) pour la fenêtre de maintenance qu'exige cette mise à jour.

## Clés de chiffrement : Transit (ADR-0049)

Le Password Vault et le Command Recorder peuvent faire garder leur clé maîtresse par le moteur Transit d'OpenBao (ou de HashiCorp Vault) plutôt que par `KMS_KEY_HEX` : `TRANSIT_ADDR`, `TRANSIT_KEY`, et soit `TRANSIT_TOKEN_FILE` (fichier `0600`), soit AppRole — `TRANSIT_ROLE_ID_FILE` et `TRANSIT_SECRET_ID_FILE` (fichiers `0600`, `TRANSIT_APPROLE_MOUNT` en option, ADR-0058) —, et en option `TRANSIT_MOUNT` et `TRANSIT_CA_FILE`. La mise en place, la politique minimale du jeton, la migration depuis la clé locale et le comportement en panne sont décrits dans [`../security/key-management.md`](../security/key-management.md).

`SSH_CA_MOUNT`, `SSH_CA_ROLE`, `SSH_CA_PUBLIC_KEY_FILE` (Password Vault, facultatifs, tout ou rien, avec `TRANSIT_*`), et en option `SSH_CA_TTL_SECONDS` (60, de 30 à 300) et `SSH_CA_SOURCE_ADDRESSES` : l'autorité qui signe les certificats SSH des comptes `certificate` (ADR-0226). Absents : ces comptes ne peuvent être ni créés ni convertis (`501`). Mise en place : [`../security/key-management.md`](../security/key-management.md#lautorité-des-certificats-ssh-adr-0226).


## Pools PostgreSQL (ADR-0135)

Chaque service PostgreSQL accepte `DB_POOL_MAX_OPEN_CONNS` (défaut 10, bornes 1–1 000) et `DB_POOL_MAX_IDLE_CONNS` (défaut `min(max_open, 10)`, bornes 0–max_open). Les valeurs sont des entiers décimaux stricts ; une variable présente mais vide ou mal formée fait échouer le démarrage. Les réglages sont propres à chaque service.

Dans Docker Compose, utilisez les variables hôte par service documentées dans [`postgresql-connection-budget.md`](../architecture/postgresql-connection-budget.md). Les valeurs par défaut restent 10/10. Si vous changez `max_open`, ajustez aussi `max_idle` pour qu'il ne le dépasse pas et mettez à jour `deploy/postgresql/capacity.yaml` avec le plafond d'instances réel. Avant déploiement, exécutez `make db-pool-budget-check` ; le workflow CI Go exécute le même contrôle.

Chaque service publie ses statistiques `database/sql` sur `GET /metrics`, uniquement via le listener interne protégé par mTLS, donc par la socket du service quand il n'a pas de `PORT`. Prometheus sait lire une socket depuis sa version 3.15.0 ; cela n'a pas été essayé ici. Ce endpoint n'est pas exposé par la Gateway. Voir le guide d'architecture pour les noms de métriques et les limites du contrôle statique.

## Nom de l'installation (ADR-0239)

`INSTALLATION_NAME`, vide par défaut, se donne à tous les services qui ont une base. Un service refuse de démarrer sur la base d'une autre installation. Mise en place et changement de nom : [`several-clients.md`](several-clients.md).
