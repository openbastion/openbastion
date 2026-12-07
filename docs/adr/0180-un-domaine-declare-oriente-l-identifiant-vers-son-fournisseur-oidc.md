# ADR-0180 — Un domaine déclaré oriente l'identifiant vers son fournisseur OIDC ; la réponse ne dépend que de la configuration

**Statut** `Accepté` · 7 décembre 2026 · contrat serveur demandé par le propriétaire du projet le 7 décembre 2026 (« Tu dois reprendre ces éléments avec contrat serveur : […] détection SSO par domaine […] »). Reprend les points 6 et 7 d'ADR-0168. Accepté sur son go du 7 décembre 2026 (« Ces ADR, acceptés »).

**Contexte**

- La page de connexion montre un bouton par fournisseur OIDC (ADR-0035, ADR-0076) au premier pas d'`AuthFlow` (ADR-0168 §4). Le titulaire doit savoir lequel est le sien.
- La détection par domaine oriente l'identifiant saisi (`alice@example.com`) vers le fournisseur du domaine `example.com`, sans choix à faire.
- Le danger d'une telle route est l'**énumération des comptes** : si sa réponse dépend de l'existence d'un compte, elle dit qui a un compte.
- La liste des fournisseurs est déjà publique (`GET /auth/oidc`).

**Décision**

1. **Les domaines se déclarent**, par fournisseur :
   - dans le fichier des fournisseurs (ADR-0076) : `"domains": ["example.com"]` sur une entrée `oidc` ;
   - en mode variables : `OIDC_DOMAINS=example.com,example.org`.

   Chaque domaine est en minuscules, en ASCII (un nom internationalisé s'écrit en Punycode), sans joker. Au plus 32 par fournisseur. Un domaine déclaré deux fois, une syntaxe invalide ou un joker : le service refuse de démarrer. Sans domaine déclaré, rien ne change.
2. **La route** : `POST /auth/discover` `{identifier}` → `200`, toujours :
   - `{"method": "oidc", "provider": "<id>"}` quand l'identifiant a la forme `local@domaine` et que le domaine, mis en minuscules, est **exactement** un domaine déclaré (pas de sous-domaine implicite) ;
   - `{"method": "password"}` sinon.

   La réponse ne dépend que de l'identifiant et de la configuration : aucune base n'est lue, aucun compte n'est cherché. Un identifiant de plus de 256 octets donne `400`.
3. **Son budget** : celui des requêtes par adresse de la Gateway, pas celui des connexions (ADR-0014) : elle ne prouve rien et ne doit pas épuiser les essais de connexion.
4. **L'orientation est une indication, pas une autorisation** :
   - l'interface, sur `oidc`, démarre `POST /auth/oidc/start` avec ce fournisseur et l'identifiant en `loginHint`. La Gateway le transmet au fournisseur comme `login_hint` (OIDC Core §3.1.2.1), borné à 256 octets ;
   - le compte connecté reste celui que le fournisseur garantit, retrouvé par son émetteur et son `sub` (ADR-0076). L'identifiant saisi ne le désigne pas.
5. **Rien n'est imposé** : un identifiant d'un domaine déclaré peut encore se connecter par mot de passe si un compte local ou d'annuaire porte ce nom. Imposer l'OIDC à un domaine serait une décision de plus.
6. **Rien n'est écrit** : ni à l'audit (rien n'est prouvé ni accordé), ni dans un journal (l'identifiant saisi peut être un mot de passe tapé dans le mauvais champ).

**Conséquences**

- (+) Le titulaire tape son adresse, et la page le mène à son fournisseur.
- (+) Pas d'énumération : la réponse est la même pour un compte qui existe et pour un compte qui n'existe pas.
- (−) La route dit quels domaines ont un fournisseur. C'est déjà presque public par `GET /auth/oidc` ; une installation qui veut le taire ne déclare aucun domaine.
- (−) Pas de détection pour les annuaires LDAP (ADR-0061) : leur choix reste un bouton radio (ADR-0168 §4).
- (−) Un domaine de messagerie public (`gmail.com`) déclaré par erreur enverrait tout le monde vers ce fournisseur ; c'est une erreur de configuration, que le démarrage ne peut pas reconnaître.

**Alternatives envisagées**

- **Chercher le compte et renvoyer son fournisseur** : écarté ; c'est l'énumération des comptes.
- **Faire correspondre les sous-domaines** (`*.example.com`) : écarté pour ce premier pas ; chaque domaine se déclare, ce qui évite d'orienter un domaine qu'on ne voulait pas.
- **Imposer l'OIDC pour un domaine déclaré** : écarté pour cet ADR (point 5) ; c'est un choix du propriétaire, qui retirerait la connexion locale de secours.

**Mise en œuvre** (7 décembre 2026)

- Authentication : `application/discover.go` (`Discover`, `ValidateOIDCDomains`, `ParseDomainList`), `StartOIDCHinted` (le `login_hint` passe par `OIDCProvider.AuthorizeURL`), route interne `POST /auth/v1/discover` réservée au certificat `api-gateway` (`docs/api/grpc/README.md` § 22). Les domaines se lisent dans `OIDC_DOMAINS` et dans le champ `domains` d'une entrée `oidc` ; ils sont vérifiés avant que le fournisseur soit interrogé.
- Gateway : `POST /auth/discover`, budget de requêtes par adresse, corps reconstruit (`identifier`, `application`), réponse relue strictement (`503` sinon) ; `loginHint` ajouté au corps reconstruit de `/auth/oidc/start`, 256 octets au plus, sans caractère de contrôle.
- `@openbastion/auth-ui` : `AuthFlow` prend `discover` ; l'Admin UI et le portail le passent quand ils listent au moins un fournisseur.
- **Écarts et précisions** :
  - la requête prend aussi `application` (ADR-0169) : un fournisseur sans URL de retour pour cette application n'est pas proposé (`password`), sinon le portail démarrerait un fournisseur qui lui répond `404` ;
  - le fournisseur des variables `OIDC_*` a l'identifiant `""` : la réponse le nomme ainsi (`"provider": ""`), comme `GET /auth/oidc` ;
  - « en minuscules » se lit en ASCII : un domaine qui contient un octet non ASCII n'est jamais orienté (`strings.ToLower` changerait le signe kelvin U+212A en `k`) ; un domaine se déclare avec deux étiquettes au moins, sans point final ;
  - la page part chez le fournisseur dès que la réponse est `oidc` : un compte local ou d'annuaire nommé comme une adresse d'un domaine déclaré se connecte encore par mot de passe à l'API (point 5), mais plus depuis la page. Une orientation qui échoue mène au mot de passe.

