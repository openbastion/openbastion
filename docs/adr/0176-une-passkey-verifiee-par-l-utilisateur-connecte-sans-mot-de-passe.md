# ADR-0176 — Une passkey, vérifiée par son utilisateur, connecte sans mot de passe ; elle compte comme deux facteurs qui résistent à l'hameçonnage

**Statut** `Accepté` · 7 décembre 2026 · contrat serveur demandé par le propriétaire du projet le 7 décembre 2026 (« Tu dois reprendre ces éléments avec contrat serveur : passkey sans mot de passe […] »). Reprend le point 6 d'ADR-0168. Accepté sur son go du 7 décembre 2026 (« Ces ADR, acceptés »).

**Contexte**

- WebAuthn est aujourd'hui un **second** facteur (ADR-0065) : le mot de passe d'abord, la clé ensuite. Les clés sont enrôlées sans identifiant résidant (`residentKey: discouraged`), et la vérification de l'utilisateur (code PIN, biométrie) est seulement « préférée ».
- Une passkey est un identifiant WebAuthn **résidant** (découvrable) : l'authentificateur garde le compte et le propose lui-même. Avec la vérification de l'utilisateur **exigée**, une seule cérémonie prouve deux facteurs : la possession de l'authentificateur et le PIN ou la biométrie qui le déverrouille. Elle garde la propriété qui fait la valeur de WebAuthn : la signature est liée à l'origine, donc elle résiste à l'hameçonnage.
- Un compte d'annuaire (ADR-0061) tire ses rôles des groupes de l'annuaire, relus à chaque connexion, et l'annuaire refuse un compte désactivé lors de la liaison avec le mot de passe. Sans mot de passe, il n'y a pas de liaison.
- Un compte OIDC (ADR-0035) est garanti par son fournisseur, qui peut l'avoir désactivé.

**Décision**

1. **Désactivé par défaut** : `WEBAUTHN_PASSKEY_LOGIN=on` l'active. La variable exige `WEBAUTHN_RP_ID` et `WEBAUTHN_ORIGINS` ; sans eux, le service refuse de démarrer.
2. **L'enrôlement d'une passkey suit les chemins existants**, avec leurs exigences :
   - le premier facteur d'un compte : le code d'un administrateur (ADR-0062, ADR-0065) ;
   - une clé de plus : la signature d'une clé actuelle et le code d'un administrateur (ADR-0066).

   La requête porte `kind: "passkey"`. Les options de création exigent alors un identifiant résidant (`residentKey: required`) et la vérification de l'utilisateur (`userVerification: required`). La réponse doit montrer les drapeaux UP et UV ; sinon `401`, rien n'est gardé. La clé est gardée avec `kind = 'passkey'` et ses drapeaux de sauvegarde (`BE`, `BS`).
3. **La connexion**, en deux appels publics, dans le budget de connexion par adresse (ADR-0014) :
   - `POST /auth/passkey/start` `{}` → `{challenge, expiresIn, webauthn}` : les options de `navigator.credentials.get`, sans `allowCredentials` (c'est l'authentificateur qui propose le compte), avec `userVerification: required`. Le défi n'est lié à aucun compte, vaut 5 minutes, et sert une fois.
   - `POST /auth/passkey/verify` `{challenge, credential}` → le jeton.
4. **Ce qui est vérifié**, tout refus donnant le même `401` sans détail :
   - par `go-webauthn` : l'origine (dans `WEBAUTHN_ORIGINS`), le `rpId`, le défi, la signature, le compteur ;
   - les drapeaux UP **et** UV de cette assertion ;
   - l'identifiant de la clé est connu, de `kind = 'passkey'`, et l'identifiant d'utilisateur (`userHandle`) de l'assertion est le compte qui la détient ;
   - le compte n'est pas désactivé (`disabled_at`) ;
   - un compte **local** : ses rôles enregistrés ;
   - un compte **d'annuaire** : le compte de service de l'annuaire (ADR-0061) relit l'entrée, vérifie qu'elle existe et n'est pas désactivée, et en tire les groupes, donc les rôles. Un annuaire qui ne répond pas donne `503` : pas de jeton ;
   - un compte **OIDC** : refusé (`401`). Son fournisseur garantit le compte ; le contourner retirerait au fournisseur la possibilité de le désactiver.
5. **Elle compte comme deux facteurs qui résistent à l'hameçonnage** : elle satisfait `MFA_REQUIRED_ROLES` et `MFA_PHISHING_RESISTANT_ROLES` (ADR-0062, ADR-0065). Le jeton est émis sans autre étape.
6. **L'audit d'abord** : `auth.login_passkey`, qui nomme le compte et la clé (son nom d'ADR-0175 et son identifiant), est écrit avant l'émission du jeton. Sans audit, pas de jeton (ADR-0064). Un refus est écrit au mieux, sans le compte quand l'assertion n'en désigne aucun de connu.
7. **Le mot de passe reste possible**, avec son second facteur : la passkey s'ajoute, elle ne remplace rien. Une passkey reste aussi utilisable comme second facteur après un mot de passe (ADR-0065).
8. **Rien n'est écrit dans un journal** : ni défi, ni assertion, ni identifiant de clé en clair.

**Conséquences**

- (+) Une connexion en un geste, qui résiste à l'hameçonnage, pour tous les rôles, stricts compris.
- (+) Aucune dépendance nouvelle : `go-webauthn` est déjà admis pour ce module (ADR-0065).
- (+) Pas d'énumération des comptes : `start` ne prend aucun identifiant, et tous les refus se ressemblent.
- (−) **Une passkey synchronisée** (iCloud, Google, gestionnaire de mots de passe) peut être copiée sur d'autres appareils par son fournisseur. L'attestation reste `none` : le serveur ne peut ni l'empêcher ni connaître ces appareils. Il garde les drapeaux `BE`/`BS` et les montre dans la liste des moyens (ADR-0175). Les exiger ou les refuser serait une décision de plus, à prendre par le propriétaire.
- (−) Une passkey perdue se remplace comme une clé perdue : par l'administrateur (ADR-0062 §5, ADR-0066).
- (−) Un compte d'annuaire dépend de son annuaire même sans mot de passe : s'il ne répond pas, la passkey ne connecte pas.
- (−) Pas de passkey pour un compte OIDC.

**Alternatives envisagées**

- **Accepter les clés existantes sans identifiant résidant** : écarté ; sans identifiant résidant, il faut d'abord nommer le compte, donc un formulaire qui permet d'énumérer les comptes, et la vérification de l'utilisateur n'était pas exigée.
- **Une passkey comme premier facteur seulement**, suivie d'un second : écarté ; avec la vérification de l'utilisateur, elle prouve déjà deux facteurs, et un second n'ajouterait que de la friction.
- **L'enrôlement en libre-service par le titulaire connecté** : écarté ; il contournerait le code d'administrateur exigé par ADR-0062 et ADR-0066.
- **Accepter les comptes OIDC** : écarté (point 4).

**Mise en œuvre** (7 décembre 2026) — serveur, Gateway et CLI ; l'interface (Admin UI, portail, `@openbastion/auth-ui`) suit dans un lot à part.

- Authentication : `application/passkey.go` (`StartPasskeyLogin`, `VerifyPasskeyLogin`, `passkeyRoles`, `enrollmentKind`), `kind` lu par `StartEnrollment` et `AddWebAuthnKey` avant tout effet ; `infrastructure/webauthn_verifier.go` (`BeginRegistration` selon le genre, `FinishRegistration` qui exige UP et UV pour une passkey, `BeginPasskeyLogin`, `FinishPasskeyLogin` sur `ValidatePasskeyLogin` de go-webauthn) ; `infrastructure/ldap_directory.go` (`Lookup` : liaison du compte de service, recherche par l'identifiant stable, détection de la désactivation) ; dépôts mémoire et PostgreSQL ; migration `015_passkeys.sql` (`kind` sous contrainte `CHECK`, `backup_eligible`, `backed_up`, table `passkey_challenges`) ; routes `POST /auth/v1/passkey/start` et `/verify`, réservées au certificat `api-gateway` (`docs/api/grpc/README.md` § 24). `WEBAUTHN_PASSKEY_LOGIN` : `on`, `off` ou vide ; toute autre valeur, ou `on` sans `WEBAUTHN_RP_ID` et `WEBAUTHN_ORIGINS`, arrête le service.
- Gateway : `POST /auth/passkey/start` (corps vide relayé) et `/verify` (`challenge` et `credential` objet seulement), dans le budget de connexion par adresse ; `kind` relayé à l'enrôlement et à l'ajout d'une clé ; `backupEligible` et `backedUp` dans `GET /auth/me/devices`, relus strictement.
- CLI : `openbastion-cli mfa keys` affiche le genre de chaque clé.
- **Écarts et précisions** :
  - §2 : le genre est gardé dans la session d'enrôlement, côté serveur (`openbastionPasskey`), pas relu de la réponse du navigateur ; `kind: "passkey"` alors que la connexion par passkey est désactivée donne `404`, un genre inconnu ou `passkey` avec `totp` donne `400` — tous deux avant que le défi soit touché ;
  - §2 : `BE` est fixé à l'enrôlement, `BS` relu à chaque connexion (un fournisseur peut synchroniser plus tard) ; la Gateway refuse une réponse interne où `BS` est vrai sans `BE` ;
  - §3 : les connexions par passkey en cours sont plafonnées à **10 000** (au-delà, `503` et `Retry-After: 60`) : `start` ne nomme aucun compte, et le budget par adresse ne borne pas ce que beaucoup d'adresses gardent ouvert ; seule l'empreinte SHA-256 du défi est gardée ;
  - §3 : les deux routes internes refusent un champ inconnu (`400`), en plus de la reconstruction des corps par la Gateway ;
  - §4 : un compte d'annuaire est relu par une méthode facultative de l'annuaire (`Lookup`) ; il est désactivé par `userAccountControl` (bit 2, et une valeur illisible compte comme désactivée), `pwdAccountLockedTime` ou `nsAccountLock`. Les rôles relus remplacent ceux du compte (comme à une connexion par mot de passe). Un annuaire qui n'est plus configuré refuse le compte ;
  - §4 : un dépôt ou un annuaire indisponible donne `503`, jamais `401` ; un refus nomme le compte quand l'assertion désignait une clé connue ;
  - §6 : la clé est nommée par son empreinte (`device`, l'identifiant opaque d'ADR-0175) et son nom (`device_name`) — jamais par son identifiant en clair (§8).
- **Preuves** :
  - tests unitaires du service (`passkey_test.go` : désactivée par défaut, rôle strict connecté par la passkey seule, défi à usage unique et expiré, clé de sécurité, `userHandle` d'un autre compte ou absent, clé inconnue, clone, compte désactivé, compte OIDC, compte d'annuaire relu, sorti de ses groupes, absent ou injoignable, audit indisponible, verrou d'ADR-0181 passé, plafond des défis), des dépôts mémoire **et PostgreSQL** (genre, drapeaux, recherche par identifiant, défi pris une fois même à huit en parallèle, expiration, plafond), des routes HTTP, du filtre LDAP (aller-retour `objectGUID`, échappement) et de la désactivation ; Gateway (corps reconstruits, budget, refus relayé, genre relayé, drapeaux) ; CLI ;
  - `test/integration` sur processus réels, avec un authentificateur logiciel (drapeaux UV, BE, BS) : refus de démarrer, passkey sans UV refusée à l'enrôlement, rôle strict connecté par la seule passkey, sept assertions refusées (clé de sécurité, sans UV, `userHandle` d'un autre compte, sans `userHandle`, autre origine, mauvaise signature, clé de personne), passkey comme second facteur, genre et drapeaux dans les deux listes, audit, rien dans les journaux ; contre un **vrai OpenLDAP** (rôles relus, sortie du groupe, retour, entrée supprimée, annuaire arrêté → `503`) et un **vrai Active Directory** Samba (recherche par `objectGUID`, compte désactivé par `samba-tool user disable` refusé, puis réactivé) ;
  - contre-épreuves : sans le contrôle du genre, du `userHandle`, du clone, de la désactivation, sans le refus d'un compte OIDC, avec un annuaire qui refuse ou ne répond pas pris pour un succès, sans le filtre des groupes, sans l'option désactivée, sans l'erreur du dépôt, sans les options d'identifiant résidant, sans le genre gardé, sans la désactivation lue dans AD — chacune fait échouer un test. Quatre mutations survivent, **équivalentes** : retirer l'un des contrôles UV (drapeau de l'assertion, exigence de la session de connexion, exigence forcée à l'enrôlement) laisse go-webauthn refuser l'assertion sans UV, puisque la session l'exige ; retirer la comparaison de l'identifiant relu dans `Lookup` laisse le filtre de la recherche ne trouver que cet identifiant. Ces contrôles sont une seconde couche, gardée volontairement.

