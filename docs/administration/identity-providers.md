# Fédération d'identité

**OIDC (ADR-0035) et annuaire LDAP/AD (ADR-0061).** ~~La connexion à un fournisseur OIDC se configure via `oidc.issuerUrl`, `oidc.clientId` et `oidc.clientSecretRef` (`docs/deployment/docker-compose.md`). Le mapping des claims vers `username`/`displayName` suit la convention standard OIDC (`preferred_username`, `name`) — personnalisable via `oidc.claimsMapping` si votre IdP diverge.~~ Ce qui existe réellement (ADR-0035) :

| Variable (Authentication Service) | Rôle |
|---|---|
| `OIDC_ISSUER` | L'émetteur, **exactement** tel que le fournisseur le dit dans `/.well-known/openid-configuration` ; `https` (ou `http` vers une adresse de boucle locale) |
| `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` | Le client déclaré chez le fournisseur ; **le secret n'est jamais journalisé** |
| `OIDC_REDIRECT_URL` | L'URL de retour déclarée chez le fournisseur : la page qui reçoit `code` et `state` et les renvoie à `POST /auth/oidc/callback` ; celle de l'Admin UI, `https://<gateway>/ui/oidc/callback` |
| `OIDC_PORTAL_REDIRECT_URL` | Facultative (ADR-0169) : l'URL de retour du User Portal, `https://<gateway>/portal/oidc/callback`, à déclarer chez le fournisseur **à côté** de la première. Absente, le fournisseur n'est offert que dans l'Admin UI. Hors de l'ensemble « tout ou rien » ; validée comme `OIDC_REDIRECT_URL`. Renseignée sans les autres variables : refus de démarrer |
| `OIDC_ROLE_MAP_FILE` | La table des groupes vers les rôles, JSON : `{"bastion-admins": ["platform-admin", "vault-admin"], "dbas": ["dba"]}` |
| `OIDC_GROUPS_CLAIM` | Le claim des groupes (`groups` par défaut) |

- **Tout ou rien** : une partie seulement des cinq premières variables, une table illisible ou mal formée, un fournisseur injoignable ou qui donne un autre émetteur — **refus de démarrer**. Sans aucune : connexion fédérée désactivée, annoncé au démarrage.
- **Le fournisseur ne décide pas des rôles** : un groupe absent de la table ne donne rien, même s'il porte le nom d'un rôle ; une identité sans rôle est refusée (`403`) et aucun compte n'est créé. Les rôles sont recalculés à chaque connexion : retirer quelqu'un d'un groupe chez le fournisseur lui retire le rôle **à sa prochaine connexion** — le jeton déjà émis vaut jusqu'à son expiration (1 h).
- **Une connexion finit dans l'onglet qui l'a commencée (ADR-0243)** : l'onglet garde un secret, et le retour n'est accepté qu'avec lui. Un lien de retour reçu d'un tiers, ou ouvert dans un autre onglet, ne connecte personne : la page dit de recommencer. Rien à configurer.
- **Le compte** s'appelle `oidc:<sub>` (jamais le nom choisi chez le fournisseur, qui pourrait être celui d'un compte local) ; il n'a pas de mot de passe ici. Les politiques visent des rôles : rien à créer par utilisateur.
- **Chaque connexion fédérée compte deux fois** dans le budget de connexion par adresse de la Gateway (`/auth/oidc/start` puis `/auth/oidc/callback`, ADR-0014) : derrière un proxy, déclarer `TRUSTED_PROXY_CIDRS`, sinon tous les utilisateurs partagent le budget du proxy.

## Annuaire LDAP ou Active Directory (ADR-0061)

Un utilisateur de l'annuaire se connecte avec **le mot de passe de l'annuaire**, par `POST /auth/ldap/login` (l'Admin UI propose « Annuaire de l'entreprise » dès que c'est activé). OpenBastion ne garde ni ne compare ce mot de passe : c'est l'annuaire qui le vérifie.

| Variable (Authentication Service) | Rôle |
|---|---|
| `LDAP_URL` | `ldaps://dc.example:636`, ou `ldap://dc.example:389` — **StartTLS toujours** : aucun mot de passe ne part en clair, même vers une adresse locale |
| `LDAP_CA_FILE` | Facultatif : l'autorité qui signe le certificat de l'annuaire (sinon, celles du système). La vérification n'est jamais désactivée |
| `LDAP_SCHEMA` | `ad` (Active Directory, Samba AD) ou `rfc` (OpenLDAP et compatibles) |
| `LDAP_BIND_DN` | Le compte de service qui **cherche** les utilisateurs et leurs groupes ; la lecture lui suffit |
| `LDAP_BIND_PASSWORD_FILE` | Son mot de passe, dans un fichier lisible par son seul propriétaire (`0600`), relu à chaque connexion : pour le changer, réécrivez le fichier |
| `LDAP_USER_BASE_DN`, `LDAP_GROUP_BASE_DN` | Où chercher les utilisateurs, et les groupes |
| `LDAP_ROLE_MAP_FILE` | La table des groupes vers les rôles, **par DN** : `{"CN=bastion-admins,CN=Users,DC=example,DC=com": ["platform-admin"]}` (casse et espaces indifférents) |

| `LDAP_SCHEMA` | Nom de connexion | Le compte OpenBastion | Groupes pris en compte |
|---|---|---|---|
| `ad` | `sAMAccountName` | `ldap:<objectGUID>` | directs **et imbriqués** ; un compte désactivé est refusé par l'annuaire |
| `rfc` | `uid` | `ldap:<entryUUID>` | `groupOfNames` (`member`) et `groupOfUniqueNames` (`uniqueMember`), directs seulement |

- **Tout ou rien** : une partie seulement des sept variables, une table illisible ou dont une clé n'est pas un DN, une URL qui n'est ni `ldaps` ni `ldap`, un fichier de mot de passe lisible par d'autres — **refus de démarrer**, sans le mot de passe dans le message. Sans aucune : désactivé, annoncé au démarrage.
- **Un annuaire qui ne répond pas au démarrage n'arrête pas le service** : la connexion locale, la porte de l'administrateur, doit rester ouverte. Le journal le dit (« the directory does not answer now »), et `/auth/ldap/login` répond `503` jusqu'à ce qu'il réponde. **Jamais** de repli sur un compte local.
- **L'annuaire ne décide pas des rôles** : un groupe absent de la table ne donne rien ; un utilisateur sans rôle est refusé (`403`) et aucun compte n'est créé. Les rôles sont recalculés à chaque connexion ; le jeton déjà émis vaut jusqu'à son expiration (1 h).
- **Le compte** s'appelle `ldap:<identifiant stable>`, jamais le nom de connexion (qui peut changer, ou être celui d'un compte local) ; il n'a pas de mot de passe ici et ne se connecte pas par `/auth/login`.
- **Chaque connexion compte dans le budget par adresse de la Gateway**, comme `/auth/login` ; chaque échec compte aussi pour **le verrouillage de l'annuaire** : réglez la politique de verrouillage de l'annuaire en le sachant.

Sur Active Directory, un compte de service en lecture seule suffit :

```text
LDAP_URL=ldaps://dc1.example.com:636
LDAP_SCHEMA=ad
LDAP_BIND_DN=CN=svc-bastion,OU=Service Accounts,DC=example,DC=com
LDAP_BIND_PASSWORD_FILE=/run/secrets/ldap-bind-password
LDAP_USER_BASE_DN=OU=People,DC=example,DC=com
LDAP_GROUP_BASE_DN=DC=example,DC=com
LDAP_ROLE_MAP_FILE=/etc/openbastion/ldap-roles.json
```

## Plusieurs fournisseurs à la fois (ADR-0076)

Les variables ci-dessus déclarent **un** émetteur OIDC et **un** annuaire. Pour en servir plusieurs en même temps (par exemple Active Directory, OpenLDAP et deux émetteurs OIDC), déclarez-les tous dans un fichier, `IDENTITY_PROVIDERS_FILE`, et retirez les variables `OIDC_*` et `LDAP_*` : **les deux ensemble, le service refuse de démarrer**.

> **Avant de passer au fichier : les comptes existants.** Les comptes créés par les variables (`oidc:<sub>`, `ldap:<identifiant>`) **ne peuvent plus se connecter** après le passage, sauf si une entrée les reprend avec `"adopt_legacy_accounts": true` (une entrée de chaque type au plus, et seulement celle **du même fournisseur** qu'avant : ADR-0078 refuse le démarrage sinon). Le démarrage dit combien de comptes ne sont repris par aucune entrée. Détail ci-dessous.

```json
{
  "oidc": [
    {"id": "corp", "label": "Compte Corp", "issuer": "https://login.corp.example", "client_id": "openbastion",
     "client_secret_file": "/run/secrets/corp-oidc-secret", "redirect_url": "https://bastion.example/ui/oidc/callback",
     "portal_redirect_url": "https://bastion.example/portal/oidc/callback",
     "role_map_file": "/etc/openbastion/corp-roles.json", "groups_claim": "groups", "adopt_legacy_accounts": true}
  ],
  "directories": [
    {"id": "corp-ad", "label": "Active Directory", "url": "ldaps://dc1.example.com:636", "schema": "ad",
     "bind_dn": "CN=svc-bastion,OU=Service Accounts,DC=example,DC=com", "bind_password_file": "/run/secrets/ad-bind-password",
     "user_base_dn": "OU=People,DC=example,DC=com", "group_base_dn": "DC=example,DC=com", "role_map_file": "/etc/openbastion/ad-roles.json"},
    {"id": "labs", "label": "Annuaire des laboratoires", "url": "ldap://ldap.labs.example:389", "ca_file": "/etc/openbastion/labs-ca.pem",
     "schema": "rfc", "bind_dn": "cn=svc,dc=labs,dc=example", "bind_password_file": "/run/secrets/labs-bind-password",
     "user_base_dn": "ou=people,dc=labs,dc=example", "group_base_dn": "ou=groups,dc=labs,dc=example", "role_map_file": "/etc/openbastion/labs-roles.json"}
  ]
}
```

- **Avec Docker Compose**, un fichier de plus les monte sous `/etc/openbastion/identity/` : [comment faire](../../deploy/docker-compose/README.md#identity-providers).
- **Sur Kubernetes**, les chemins sont `/files/<nom>` et `/keys/<nom>` : [comment les déclarer](../deployment/kubernetes.md#10-brancher-vos-fournisseurs-didentité).
- **L'identifiant (`id`) lie les comptes à leur fournisseur** : `[a-z0-9-]`, 1 à 32 caractères, unique dans le fichier. **Ne le réutilisez jamais pour un autre fournisseur, et ne changez pas l'émetteur ou l'annuaire d'un identifiant existant** : les comptes de cet identifiant seraient ceux du nouveau. Pour un émetteur OIDC, le service le refuse au démarrage ([ci-dessous](#chaque-fournisseur-oidc-garde-son-émetteur-adr-0078)) ; pour un annuaire, rien ne l'en empêche. Pour un nouveau fournisseur, un nouvel identifiant. Le libellé (`label`, 1 à 64 caractères) est ce que l'écran de connexion affiche.
- **Les comptes** s'appellent `oidc:<id>:<sub>` et `ldap:<id>:<identifiant stable>` : le même `sub` chez deux émetteurs donne deux comptes. Les rôles viennent de la table de **ce** fournisseur seulement.
- **Les comptes existants** (créés par les variables) s'appellent `oidc:<sub>` et `ldap:<identifiant>`. En passant au fichier, **une entrée de chaque type au plus** peut les reprendre avec `"adopt_legacy_accounts": true`. Sans cette déclaration, ils ne peuvent plus se connecter, et le démarrage le dit (« made before ADR-0076 belong to no entry »). Ne reprenez les comptes qu'avec l'entrée **du même fournisseur** qu'avant.
- **Le fichier tout entier, ou rien** : une entrée invalide, un identifiant en double, deux entrées avec le même émetteur (ou le même annuaire et la même base), plus de 16 fournisseurs, une table illisible, un secret lisible par d'autres, un émetteur OIDC injoignable — **refus de démarrer**, sans aucun secret dans le message. Le fichier ne contient pas de secret, mais **il ne doit être modifiable que par son propriétaire** (`0644` au plus) : qui peut l'écrire peut déclarer un fournisseur qui donne `platform-admin`. Un annuaire injoignable, lui, n'arrête pas le service : ses connexions répondent `503`.
- **L'utilisateur choisit** : `POST /auth/oidc/start` prend `{"provider": "<id>"}` et `POST /auth/ldap/login` prend `"directory": "<id>"`, obligatoires dès qu'il y en a plusieurs (`400` sinon). OpenBastion n'essaie **jamais** les annuaires l'un après l'autre : le mot de passe d'un utilisateur ne part que vers l'annuaire qu'il a choisi. `GET /auth/oidc` et `GET /auth/ldap` donnent la liste `[{id, label}]` à l'écran de connexion (et, pour un fournisseur OIDC, ses `applications`), rien d'autre.
- **Le retour OIDC s'échange chez le fournisseur où la connexion a commencé**, jamais ailleurs : un code d'un autre fournisseur est refusé (`401`). Déclarez chez chaque fournisseur l'URL de retour de son entrée.
- **Le User Portal (ADR-0169)** : une entrée qui porte `portal_redirect_url` (facultatif) est offerte aussi dans le portail. Déclarez cette seconde URL chez le fournisseur. La tentative retient son application ; son code s'échange avec l'URL de retour de cette application, et la page de l'autre application ne la termine pas (`401`, la tentative est consommée). `GET /auth/oidc` donne, pour chaque fournisseur, `applications` : `["admin-ui"]`, ou `["admin-ui", "user-portal"]`. `POST /auth/oidc/start` prend `"application": "user-portal"` ; un fournisseur sans URL du portail répond `404`. Le journal `auth.login` d'une connexion fédérée nomme l'application.
- **Les refus sont écrits à l'audit (ADR-0186)** : chaque retour refusé donne `auth.login_refused`, au mieux et dans le budget des refus, avec `reason` (`malformed_callback`, `unknown_attempt`, `expired_attempt`, `wrong_browser`, `wrong_application`, `provider_removed`, `exchange_refused`, `id_token_refused`, `no_role`). Le nom de la ressource est `oidc` tant que la tentative est inconnue, `oidc:<fournisseur>` ensuite, et le nom du compte pour une identité sans rôle. Ni code, ni `state`, ni jeton, ni réponse du fournisseur n'y figurent. Une rafale de retours forgés s'écrit sous `oidc` et partage un seul budget.
- **Second facteur** : le code d'enrôlement d'un compte d'annuaire du fichier se donne pour son annuaire, `openbastion-cli mfa enrollment-code -authn … -directory alice -directory-id corp-ad` ([`second-factor.md`](second-factor.md)).

## Un fournisseur SAML 2.0 (ADR-0243)

Une entrée de la liste `saml` du fichier. Chaque fournisseur a son bouton sur la page de connexion de l'Admin UI, et sur celle du User Portal si `user_portal` est vrai.

```json
{"saml": [
  {"id": "corp", "label": "Connexion Corp",
   "entity_id": "https://idp.example/realms/corp", "sso_url": "https://idp.example/realms/corp/protocol/saml",
   "certificate_file": "/etc/openbastion/corp-saml.pem",
   "sp_entity_id": "https://bastion.example", "acs_url": "https://bastion.example/auth/saml/corp/acs",
   "groups_attribute": "groups", "name_attribute": "displayName",
   "role_map_file": "/etc/openbastion/corp-roles.json", "user_portal": true}
]}
```

| Champ | Ce qu'il dit |
|---|---|
| `entity_id`, `sso_url` | Le nom du fournisseur, exactement, et l'adresse où envoyer le navigateur (`https`) |
| `certificate_file` | Son certificat de signature, un seul, en PEM. Ni son groupe ni les autres ne doivent pouvoir écrire le fichier : qui l'écrit peut signer pour n'importe qui |
| `next_certificate_file` | Facultatif : le certificat suivant, accepté dès maintenant |
| `sp_entity_id` | Le nom d'OpenBastion chez le fournisseur (son « audience ») |
| `acs_url` | L'adresse de la Gateway suivie de `/auth/saml/<id>/acs`, à déclarer chez le fournisseur |
| `subject_attribute` | L'attribut qui identifie une personne pour toujours. Absent : le `NameID`, qui doit alors être **persistant** |
| `groups_attribute`, `role_map_file` | L'attribut qui porte les groupes, et la table qui en fait des rôles |
| `name_attribute` | Facultatif : le nom affiché |
| `user_portal` | Offre aussi ce fournisseur au User Portal |
| `previous_entity_id` | Déclare un changement d'`entity_id`, comme `previous_issuer` pour OIDC ([ci-dessous](#chaque-fournisseur-oidc-garde-son-émetteur-adr-0078)) |

**À régler chez le fournisseur** : signer **l'assertion** (la signature de la réponse seule ne suffit pas), en RSA ou ECDSA avec SHA-256 ou mieux ; ne pas la chiffrer ; répondre par `POST`. La demande d'OpenBastion n'est pas signée.

- **La connexion commence toujours chez OpenBastion.** Une tuile qui part du portail du fournisseur est refusée.
- **Une adresse e-mail, un nom ou un UPN n'identifie pas un compte** : ils changent de main. Ces attributs, et tout `NameID` non persistant, sont refusés.
- **Renouveler le certificat** : mettez le nouveau dans `next_certificate_file` et redémarrez, changez-le chez le fournisseur, puis remplacez l'ancien. Le journal prévient au démarrage quand le dernier certificat finit dans moins de 30 jours. Un certificat fini ne bloque pas le démarrage, mais toutes ses connexions sont refusées.
- **Les comptes** s'appellent `saml:<id>:<identifiant>`. Comme avec OIDC, le second facteur est celui du fournisseur, et un compte désactivé ici reste refusé.
- **Une connexion compte trois fois** dans le budget de connexion par adresse (départ, réponse, fin).
- **Les refus à l'audit** : `auth.login_refused`, avec les raisons d'OIDC et `response_malformed`, `signature_refused`, `certificate_expired`, `assertion_refused`, `provider_refused`. Le détail, sans un mot de la réponse, est dans le journal du service.
- **Orienter par domaine** (ci-dessous) ne vaut pas encore pour SAML.

- **Une personne reconnue mais sans rôle** le lit sur la page de retour ; pour tout autre refus, la page ne dit pas pourquoi : la raison est à l'audit.

### Régler Keycloak

Essayé avec Keycloak 26.5, dans un vrai navigateur. Un client SAML :

- **Client ID** : la valeur de `sp_entity_id`. **Valid redirect URIs** et **Assertion Consumer Service POST Binding URL** : la valeur d'`acs_url`.
- `Name ID format` à `persistent`, avec `Force name ID format` ; `Force POST binding` allumé.
- `Sign assertions` allumé, en `RSA_SHA256` ; `Client signature required` éteint ; pas de chiffrement des assertions.
- Un mapper `Group list` nommé `groups`, sans chemin complet, et un mapper `User Property` pour `displayName`.
- `entity_id` : `https://<hôte>/realms/<royaume>` ; `sso_url` : la même adresse suivie de `/protocol/saml`. Le certificat est celui de la clé de signature du royaume (`RS256`).

### Régler Microsoft Entra ID

**Non essayé** : écrit d'après la documentation de Microsoft. Entra ID parle aussi OIDC, et le [profil `entra`](#microsoft-entra-id-adr-0079) est à préférer ; SAML ne sert que si votre organisation l'impose. Une application d'entreprise hors galerie :

- **Identifier (Entity ID)** : `sp_entity_id`. **Reply URL** : `acs_url`. Laissez *Sign on URL* vide ou mettez-y la page de connexion d'OpenBastion.
- `entity_id` est l'*identificateur Microsoft Entra* que montre l'écran (`https://sts.windows.net/<tenant>/`, barre finale comprise), `sso_url` son *URL de connexion*, et le certificat celui qu'il propose en Base64.
- **Option de signature** : `Sign SAML assertion` ou `Sign SAML response and assertion`, jamais la réponse seule ; algorithme SHA-256.
- `subject_attribute` : `http://schemas.microsoft.com/identity/claims/objectidentifier`. Le `NameID` proposé par défaut est l'UPN, qui est refusé.
- **Groupes** : ajoutez une revendication de groupes limitée aux *groupes affectés à l'application*. Au-delà de 150 groupes, imbriqués compris, Entra ID ne les envoie plus et la connexion est refusée. `groups_attribute` : `http://schemas.microsoft.com/ws/2008/06/identity/claims/groups` ; la table des rôles porte les identifiants d'objet des groupes, pas leurs noms.

```json
{"id": "entra-saml", "label": "Microsoft", "entity_id": "https://sts.windows.net/<tenant>/",
 "sso_url": "https://login.microsoftonline.com/<tenant>/saml2", "certificate_file": "/etc/openbastion/entra-saml.pem",
 "sp_entity_id": "https://bastion.example", "acs_url": "https://bastion.example/auth/saml/entra-saml/acs",
 "subject_attribute": "http://schemas.microsoft.com/identity/claims/objectidentifier",
 "groups_attribute": "http://schemas.microsoft.com/ws/2008/06/identity/claims/groups",
 "role_map_file": "/etc/openbastion/entra-roles.json"}
```

### Régler AD FS

**Non essayé** : comparez ce qu'AD FS envoie avec ce qui suit à la première connexion. Une approbation de partie de confiance (*relying party trust*), saisie à la main :

- **Identificateur** : `sp_entity_id`. **Point de terminaison SAML** : *Assertion Consumer*, liaison `POST`, `acs_url`. Aucun certificat de chiffrement.
- `entity_id` : l'identificateur du service de fédération (`Get-AdfsProperties`, champ `Identifier` ; en général `http://<hôte>/adfs/services/trust`), exactement, `http` compris. `sso_url` : `https://<hôte>/adfs/ls/`.
- **La signature**, à poser explicitement :

```powershell
Set-AdfsRelyingPartyTrust -TargetName "OpenBastion" -SamlResponseSignature AssertionOnly `
  -SignatureAlgorithm "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"
```

- **Une règle d'émission personnalisée**, qui donne l'`objectGUID`, les noms de groupes et le nom affiché :

```text
c:[Type == "http://schemas.microsoft.com/ws/2008/06/identity/claims/windowsaccountname", Issuer == "AD AUTHORITY"]
 => issue(store = "Active Directory",
          types = ("objectguid", "http://schemas.xmlsoap.org/claims/Group", "displayname"),
          query = ";objectGUID,tokenGroups,displayName;{0}", param = c.Value);
```

  Avec elle : `"subject_attribute": "objectguid"`, `"groups_attribute": "http://schemas.xmlsoap.org/claims/Group"`, `"name_attribute": "displayname"`.
- **Le certificat de signature change tout seul**, chaque année par défaut, quelques semaines ou jours avant sa fin. OpenBastion ne télécharge rien : mettez le nouveau dans `next_certificate_file` dès qu'il apparaît comme secondaire (`Get-AdfsCertificate -CertificateType Token-Signing`), et redémarrez avant qu'il devienne principal. Sinon, toutes les connexions AD FS sont refusées à partir de ce jour-là.

## Un annuaire est relu entre deux connexions (ADR-0229)

Chaque annuaire est relu toutes les 15 minutes, par `entryUUID` ou `objectGUID` et avec le compte de service. Ce que cela change pour un compte est dans [`user-accounts.md`](user-accounts.md). Ce que cela demande à l'annuaire :

- **Le compte de service voit tous les comptes et tous les groupes déclarés**, et les attributs qui désactivent un compte (`userAccountControl`, `pwdAccountLockedTime`, `nsAccountLock`). Un compte qu'il ne voit plus est traité comme parti.
- **Sur OpenLDAP, indexez `entryUUID`** (`olcDbIndex: entryUUID eq`). Mesuré avec 5 000 comptes : 4 secondes par passe, au lieu de 26.
- **Modifier la table de rôles vaut pour tous** à la passe qui suit le redémarrage, plus seulement à la connexion suivante.

## Orienter un identifiant par son domaine (ADR-0180)

Un fournisseur OIDC peut déclarer des domaines : la page de connexion (Admin UI et portail) envoie alors l'identifiant saisi chez lui, sans bouton à choisir. Avec le fichier, `"domains": ["example.com", "example.org"]` sur l'entrée `oidc` ; avec les variables, `OIDC_DOMAINS=example.com,example.org`.

- **La correspondance est exacte** : le domaine de `alice@Example.COM` (après le dernier `@`, mis en minuscules ASCII) doit être un domaine déclaré. `sub.example.com` n'est pas `example.com` : déclarez chaque domaine. Un domaine internationalisé se déclare et se tape en Punycode (`xn--…`).
- **Refus de démarrer** : un domaine en majuscules, avec un joker (`*.`), d'une seule étiquette ou avec un point final ; plus de 32 domaines pour un fournisseur ; un domaine déclaré deux fois, par un ou deux fournisseurs ; `OIDC_DOMAINS` sans OIDC.
- **Le portail** : un fournisseur sans `portal_redirect_url` n'est pas proposé au portail ; l'identifiant y va au mot de passe.
- **Une indication, pas une obligation.** Le fournisseur reçoit l'identifiant en `login_hint` pour préremplir sa page ; le compte connecté reste celui que le fournisseur garantit (son émetteur et son `sub`), jamais le nom tapé. Un compte local ou d'annuaire qui porte ce nom se connecte toujours par mot de passe par l'API ; la page, elle, part chez le fournisseur dès que le domaine est déclaré. Si l'orientation échoue (service indisponible), la page demande le mot de passe.
- **Aucune énumération** : la réponse ne dépend que de l'identifiant et de la configuration ; elle est la même qu'un compte existe ou non. Elle dit en revanche quels domaines ont un fournisseur ; pour le taire, ne déclarez aucun domaine.
- **Erreur à éviter** : un domaine de messagerie public (`gmail.com`) enverrait tous ses utilisateurs chez ce fournisseur. Le démarrage ne peut pas le reconnaître.
- Rien n'est écrit : ni à l'audit, ni dans le journal (l'identifiant saisi peut être un mot de passe tapé dans le mauvais champ).

## Chaque fournisseur OIDC garde son émetteur (ADR-0078)

Un `sub` n'est unique que chez son émetteur. Le service retient donc, au premier démarrage, l'émetteur de chaque fournisseur OIDC : celui de chaque `id` du fichier, et celui des variables `OIDC_*` (le fournisseur `''`). Le journal le dit (« bound to the issuer … »).

- **Un autre émetteur sous le même fournisseur fait refuser le démarrage.** Cela vaut pour `OIDC_ISSUER` changé, pour l'émetteur d'une entrée du fichier, et pour une entrée qui reprend les comptes des variables (`adopt_legacy_accounts`) sans être leur émetteur. Aucun compte n'est touché, et le message dit comment en sortir.
- **Un nouveau fournisseur prend un nouvel `id`.** Un `id` retiré du fichier n'est pas libéré : le redéclarer avec un autre émetteur est refusé.
- **Le même fournisseur sous une nouvelle URL** (un changement de nom de domaine, avec les mêmes `sub`) se déclare. Dans le fichier, ajoutez `"previous_issuer": "<l'émetteur retenu>"` à l'entrée ; avec les variables, `OIDC_PREVIOUS_ISSUER`. Le changement n'est accepté que si cet émetteur est **exactement** celui retenu. Il est écrit à l'audit (`auth.identity_provider_rebound`, avec les deux émetteurs) **avant** d'être retenu : **l'Audit Service doit répondre à ce démarrage-là**, sinon le service refuse de démarrer et rien ne change. Ensuite, retirez la déclaration (le journal le rappelle).
- **Déclarer un changement, c'est affirmer que le nouvel émetteur parle pour les mêmes personnes.** OpenBastion ne peut pas le vérifier ; il le consigne. Ne le déclarez pas pour un autre fournisseur.
- **Les annuaires ne sont pas concernés** : leurs comptes sont retrouvés par `objectGUID` ou `entryUUID`, uniques par construction, et leur adresse peut changer.
- **Le premier émetteur retenu est celui du premier démarrage avec cette version.** Un changement d'émetteur fait avant ne peut pas être détecté.

## Microsoft Entra ID (ADR-0079)

Entra ID est une entrée `oidc` du fichier, de profil `entra`, liée à **un** tenant déclaré. Le flux est celui d'OIDC (code d'autorisation, PKCE), avec les mêmes contrôles de jeton, le même verrou d'émetteur (ADR-0078) et une table de rôles propre à l'entrée.

```json
{"id": "corp-entra", "label": "Microsoft", "profile": "entra", "tenant_id": "11111111-2222-4333-8444-555555555555",
 "issuer": "https://login.microsoftonline.com/11111111-2222-4333-8444-555555555555/v2.0", "client_id": "<id de l'application>",
 "client_secret_file": "/run/secrets/entra-secret", "redirect_url": "https://bastion.example/ui/oidc/callback",
 "role_map_file": "/etc/openbastion/entra-roles.json"}
```

- **Un tenant, et son émetteur v2 exactement.** `tenant_id` est le GUID du tenant, en minuscules. `issuer` est `https://login.microsoftonline.com/<tenant_id>/v2.0`, au caractère près. `common`, `organizations`, `consumers`, un nom de domaine, l'émetteur v1 (`sts.windows.net`) ou celui d'un autre tenant : **refus de démarrer**. Un `tenant_id` sans `"profile": "entra"` aussi. Pour deux tenants, deux entrées : le même `sub` y donne deux comptes.
- **Chaque jeton doit porter ce tenant** (`tid`). Un jeton sans `tid`, ou d'un autre tenant, est refusé (`401`) avant toute création ou reprise de compte.
- **Les groupes viennent du jeton.** Déclarez-les dans l'application Entra (*Token configuration* → *Add groups claim*, ou `groupMembershipClaims` dans le manifeste) : OpenBastion ne demande pas de scope `groups`, et ne lit que le claim de groupes (`groups_claim`, `groups` par défaut). Les valeurs sont celles qu'Entra met dans le jeton, en général les identifiants (GUID) des groupes : ce sont eux que la table des rôles nomme.
- **Les rôles viennent de la table de l'entrée seulement.** Un claim `roles` ou un rôle d'application Entra ne donne rien. Un groupe absent de la table ne donne rien. Sans aucun groupe de la table : `403`, aucun compte.
- **Trop de groupes : refus.** Quand un utilisateur a plus de groupes qu'un jeton n'en porte, Entra remplace la liste par une référence à Microsoft Graph (`_claim_names` qui nomme les groupes, ou `hasgroups`). OpenBastion refuse alors la connexion (`401`) et **ne suit jamais** cette référence : aucune permission Graph n'est demandée. Réduisez les groupes émis (par exemple *Groups assigned to the application*) pour ces utilisateurs.
- **Les variables `OIDC_*` ne sont jamais Entra ID** : seul le fichier déclare ce profil.

## Recevoir les départs par SCIM (ADR-0244)

Sans SCIM, quelqu'un qui quitte l'entreprise garde sa session et son jeton, une heure au plus. Avec SCIM, le fournisseur annonce le départ : rôles retirés, jeton sans valeur, sessions coupées, connexion refusée.

**SCIM retire, il ne donne jamais.** Ni une personne annoncée ni un groupe annoncé ne crée un compte ou ne donne un rôle : le compte naît à la première connexion, et les rôles viennent de ce que le fournisseur y signe.

**Qui vole le secret peut couper des accès**, jusqu'à la moitié des comptes du fournisseur, sans pouvoir en ouvrir un. Gardez un compte local d'administration.

**Pas à pas pour Entra ID et Okta** : [`scim-entra-okta.md`](scim-entra-okta.md).

1. Déclarez-le dans l'entrée `oidc` ou `saml` du fichier, puis redémarrez l'Authentication Service :

   ```json
   "scim": {"require_provisioned": false}
   ```

2. Créez le secret. Il est montré une fois :

   ```sh
   openbastion-cli scim create-token -authn unix:///run/openbastion/authentication/internal.sock -provider corp -days 365
   ```

3. Chez le fournisseur : l'adresse `https://<gateway>/scim/v2`, et ce secret comme jeton (*Bearer*).
4. **Vérifiez l'`externalId`** : c'est lui qui relie la personne à son compte. Il doit être exactement ce que le fournisseur signe à la connexion, sinon un départ n'a **aucun effet** :

| Entrée | `externalId` à envoyer |
|---|---|
| OIDC, profil `entra` | l'`objectId` de la personne (l'`oid` du jeton) |
| OIDC | le `sub` du jeton |
| SAML | l'identifiant stable : le `NameID` persistant, ou `subject_attribute` |

Pour vérifier : connectez une personne d'essai et ouvrez son compte dans l'Admin UI (`Utilisateurs`, `Gérer`). « Chez son fournisseur » doit dire **active** ; **non annoncée** veut dire que son départ ne serait pas vu. Désactivez-la ensuite chez le fournisseur, et cherchez `auth.scim_user_revoked` dans l'audit.

5. **Annoncez aussi les groupes** qui valent un rôle. Le groupe est reconnu dans la table des rôles (`role_map_file`) par son `externalId` **ou** par son `displayName` : l'un des deux doit y être écrit, exactement comme à la connexion. Sinon, le journal de l'Authentication Service dit à sa création qu'il ne vaut aucun rôle, et le quitter ne retire rien.

| Le fournisseur annonce | Effet ici |
|---|---|
| une personne retirée d'un groupe, un groupe supprimé ou renommé | les rôles que **seul ce groupe** valait sont retirés, et ses sessions réévaluées ; s'il n'en reste aucun, tout est coupé |
| une personne ajoutée à un groupe | rien avant sa prochaine connexion |

Un rôle qui vient d'un groupe que le fournisseur signe sans l'annoncer reste, sauf si un groupe annoncé et quitté valait le même. Il revient alors à une connexion faite 15 minutes plus tard. Pendant ces 15 minutes, une connexion ne rend pas un rôle qui vient d'être retiré : elle peut avoir commencé avant.

### Voir si le fournisseur appelle toujours

`Paramètres`, onglet `Identités & SSO`, carte « Départs annoncés par SCIM ». Il faut le droit de lire les utilisateurs. Pour chaque fournisseur qui déclare `scim` :

- **la dernière requête** faite avec un secret valable, à la minute près. Une date qui n'avance plus n'est pas toujours une panne : Okta n'appelle que lorsqu'une personne ou un groupe change, et nous n'avons pas pu confirmer qu'Entra ID appelle à chaque cycle sans changement. Une [alerte](#un-fournisseur-qui-nappelle-plus) part quand le silence dure ;
- les personnes actives et inactives, et les groupes, qu'il annonce ;
- la fin du dernier secret, et les départs qui attendent un administrateur, avec la commande qui les laisse passer.

L'écran ne change rien : les secrets et la garde se gèrent par la CLI.

### Un fournisseur qui n'appelle plus

Deux [alertes](notifications.md) le disent (ADR-0252) : `auth.scim_provider_silent` au début, une fois par silence, et `auth.scim_provider_heard` au retour. La carte affiche alors `SILENCIEUX`, ou `SANS SECRET`.

| `reason` | Ce qui se passe | Que faire |
|---|---|---|
| `no_secret` | Plus aucun secret en vigueur depuis une heure : tout appel est refusé | Créer un secret et le donner au fournisseur |
| `secret_refused` | Un secret révoqué ou fini sert encore, et aucun valable depuis une heure | Donner le secret en vigueur au fournisseur. Si ce n'est pas lui, quelqu'un essaie l'ancien : `scim_token` dit lequel |
| `no_request` | Aucune requête depuis 7 jours. **C'est un soupçon** : une petite entreprise sous Okta peut se taire aussi longtemps | Désactiver chez lui une personne d'essai. Rien n'arrive : vérifier l'adresse, le pare-feu, et que l'approvisionnement tourne |

Le délai de `no_request` se règle par fournisseur, en heures, de 2 à 2160 ; `0` éteint ce soupçon seulement :

```json
"scim": {"silence_alert_hours": 720}
```

**Au retour, vérifiez les départs de la période** : rien ne garantit que le fournisseur les renvoie tous. Une personne partie pendant un silence garde un accès neuf heures au plus : son jeton une heure, puis ses sessions huit heures.

L'alerte ne coupe personne. Elle ne voit pas un fournisseur qui appelle sans annoncer ses départs : seul un essai le montre.

### Des départs trop nombreux attendent un administrateur

Quand un fournisseur a coupé **la moitié de ses comptes en une heure, et 10 au moins**, la coupure suivante n'est pas faite. Une seule demande qui dépasserait cette limite est annulée en entier. Le fournisseur reçoit `503` et réessaie ; une [alerte](notifications.md) part. **Attendre ne suffit pas** : tant que personne n'a décidé, les coupures de trop restent retenues. Un compte qui perd seulement une partie de ses rôles n'est pas compté.

Regardez chez le fournisseur, puis :

- **c'est une erreur** : corrigez-la chez lui, puis `-hours 0` ; la garde reste et recommence à compter de zéro ;
- **ce sont de vrais départs** : laissez-les passer, 2 heures par défaut, 24 au plus :

  ```sh
  openbastion-cli scim confirm-departures -authn unix:///run/openbastion/authentication/internal.sock -provider corp -hours 2
  ```

- **le secret est volé** : `scim revoke-token`, puis rendez leur accès aux personnes en leur demandant de se reconnecter.

Pour couper quelqu'un tout de suite pendant ce temps : `openbastion-cli user disable`.

### Bon à savoir

- **`require_provisioned: true`** refuse toute personne que le fournisseur n'a pas annoncée. Allumez-le **après** la première synchronisation complète, sinon personne n'entre.
- **Une désactivation faite ici l'emporte.** Une personne de nouveau active chez le fournisseur ne rouvre pas un compte désactivé par un administrateur.
- **Une personne supprimée** reste refusée jusqu'à ce qu'elle soit annoncée de nouveau.
- **Le délai est celui du fournisseur**, qui synchronise par cycles. Pour une urgence : `openbastion-cli user disable`.
- **Remplacer un secret** : créez le second, donnez-le au fournisseur, puis révoquez le premier (`scim tokens` les liste, `scim revoke-token -id …`). Deux au plus sont en vigueur. Une [alerte](notifications.md) part 30 jours avant la fin de chacun.
- **Ce qui est gardé** : d'une personne `externalId`, `userName`, `displayName`, `active` ; d'un groupe `externalId`, `displayName`, `members` (20 000 au plus). Un groupe dans un groupe et une personne inconnue sont passés. Le reste (adresses, mot de passe) est accepté et oublié.
- **Entra ID et Okta** : les formes de requête qu'ils documentent sont éprouvées (`Replace` avec `"False"` en texte, `replace` sans `path`, `PUT`, `members[value eq "…"]`), **mais rien n'a été essayé contre un vrai tenant**. Les réglages : [`scim-entra-okta.md`](scim-entra-okta.md).
