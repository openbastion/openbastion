# Second facteur (TOTP, ADR-0062 ; WebAuthn, ADR-0065)

Un compte **local ou d'annuaire** qui porte un rôle déclaré ne reçoit **aucun jeton** pour son seul mot de passe : il faut aussi le code à 6 chiffres de son application d'authentification (TOTP, RFC 6238 — Google Authenticator, Microsoft Authenticator, FreeOTP, 1Password, Bitwarden…). Les comptes OIDC gardent le second facteur de leur fournisseur (ADR-0035).

## Activer

| Variable (Authentication Service) | Rôle |
|---|---|
| `MFA_REQUIRED_ROLES` | Les rôles qui exigent le second facteur, séparés par des virgules : `platform-admin,vault-admin` |
| `MFA_SECRET_KEY_HEX` | La clé qui scelle les secrets TOTP en base (AES-256-GCM), **64 chiffres hexadécimaux**, gardée **hors de la base** : `openssl rand -hex 32` |

Sur Docker Compose, écrivez-les dans `deploy/docker-compose/.env`.

Les deux vont ensemble : l'une sans l'autre, une clé de mauvaise longueur ou un nom de rôle invalide, et le service **refuse de démarrer**, sans répéter la clé. Sans aucune des deux, rien ne change (le démarrage le dit). Le démarrage annonce les rôles concernés.

**Perdre `MFA_SECRET_KEY_HEX`, c'est perdre tous les secrets** : chaque compte concerné devra être remis à zéro puis réenrôlé. Sauvegardez-la comme `TOKEN_SIGNING_KEY_HEX`, ailleurs que la base.

## Enrôler un utilisateur

Un utilisateur sans second facteur qui se connecte reçoit `enrollment_required` : il lui faut **un code d'enrôlement émis par un administrateur**. Un mot de passe volé ne suffit donc pas à enrôler l'appareil d'un attaquant.

```sh
# un compte local, par son nom
openbastion-cli mfa enrollment-code -authn unix:///run/openbastion/authentication/internal.sock -local alice
# un compte d'annuaire, par son nom de connexion (sAMAccountName ou uid) : le compte ldap:<id>
# n'existe qu'après sa première connexion
openbastion-cli mfa enrollment-code -authn unix:///run/openbastion/authentication/internal.sock -directory alice
# plusieurs annuaires (IDENTITY_PROVIDERS_FILE, ADR-0076) : l'alice de l'annuaire corp-ad, pas une autre
openbastion-cli mfa enrollment-code -authn unix:///run/openbastion/authentication/internal.sock -directory alice -directory-id corp-ad
```

Le code est **affiché une seule fois**, vaut **24 heures**, sert **une fois** ; un nouveau code annule le précédent. Remettez-le à l'utilisateur **par un autre canal** que son mot de passe (en personne, par téléphone). L'utilisateur saisit ce code dans l'Admin UI, reçoit son secret (base32 et URI `otpauth://`, à recopier dans son application : pas de QR code), puis saisit un premier code pour confirmer. Le code d'enrôlement est alors brûlé.

Un compte déjà enrôlé ne peut pas être réenrôlé, même avec un code valable : il faut d'abord une remise à zéro.

## Appareil perdu

```sh
openbastion-cli mfa reset -authn unix:///run/openbastion/authentication/internal.sock -username alice     # ldap:<id> pour un compte d'annuaire
```

Le secret, les clés et les **codes de récupération** sont oubliés ; l'utilisateur se réenrôle avec un nouveau code.

## Codes de récupération (ADR-0177)

**Désactivés par défaut.** `MFA_RECOVERY_CODES=on` (Authentication Service) permet à un titulaire qui détient un second facteur de générer, depuis le portail (`Profil`, « Codes de récupération »), **dix codes** à usage unique : chacun remplace son second facteur pour **une** connexion, après un mot de passe juste. La variable exige le second facteur (`MFA_REQUIRED_ROLES`, `MFA_SECRET_KEY_HEX`) ; une autre valeur que `on` ou `off` empêche le service de démarrer.

- **Générer exige une preuve fraîche** : le titulaire connecté saisit un code de son application ou signe avec sa clé ; son jeton seul ne suffit pas. Une nouvelle série annule toute la précédente, utilisée ou non. Les codes sont **affichés une seule fois** (quatre groupes de quatre caractères, sans `I`, `L`, `O`, `U`) ; le serveur n'en garde qu'une empreinte.
- **Jamais pour un rôle strict** (`MFA_PHISHING_RESISTANT_ROLES`) : ni génération (`409`), ni connexion, même avec des codes générés avant que le rôle soit donné.
- **Jamais à la place d'un enrôlement** : un compte sans facteur ne s'en voit pas proposer, et un code ne sert pas de preuve pour en générer d'autres.
- **À la connexion**, le défi annonce `recovery` quand il reste au compte un code inutilisé ; l'écran du second facteur propose alors « Utiliser un code de récupération ». Un code faux compte un essai du défi, un échec de l'identifiant (ADR-0181) et prend au budget de l'adresse.
- **L'audit** : `auth.recovery_codes_generated` avant que les codes soient rendus, `auth.login_recovery_code` (avec le nombre restant) avant le jeton. Une connexion par code est le signe qu'un facteur est perdu : surveillez-la. Le titulaire voit le nombre restant dans son profil.
- **`mfa reset`** efface les codes, que la fonction soit active ou non.

C'est un moyen de plus de passer le second facteur, **qui ne résiste pas à l'hameçonnage** : qui obtient un mot de passe et un code obtient une session. Ne l'activez que si l'attente d'un administrateur coûte plus que ce risque.

## Appareils de confiance (ADR-0178)

**Désactivés par défaut.** `MFA_TRUST_DEVICE_DAYS` (Authentication Service) vaut `0` par défaut. Une valeur de `1` à `30` autorise le titulaire à faire confiance au profil de navigateur utilisé, après une preuve TOTP ou WebAuthn réussie. Toute autre valeur empêche le service de démarrer. Cette option exige un second facteur natif configuré (`MFA_REQUIRED_ROLES` ou `MFA_PHISHING_RESISTANT_ROLES`, et `MFA_SECRET_KEY_HEX` pour TOTP).

- La case « Faire confiance à ce navigateur » apparaît uniquement sur un défi MFA de connexion non strict. Le nom est facultatif ; le défaut est « Trusted browser ». Le service génère un jeton aléatoire de 256 bits et ne conserve que son SHA-256. Au plus dix appareils par compte ; le plus ancien est remplacé au-delà.
- Le jeton est transmis à la Gateway sur le canal interne mTLS, puis posé uniquement dans le cookie `ob_trusted_device` (`HttpOnly`, `SameSite=Strict`, `Path=/auth`, `Secure` en HTTPS). Il n'est jamais présent dans le JSON, le JavaScript, le stockage navigateur accessible au script, ni un journal.
- À la connexion locale ou LDAP, le mot de passe reste obligatoire. La confiance ne dispense que du second facteur, si le jeton appartient au compte et n'a pas expiré. L'expiration est fixe : un usage ne la prolonge pas. OIDC ne passe jamais par ce mécanisme.
- **Jamais pour un rôle strict** (`MFA_PHISHING_RESISTANT_ROLES`) : WebAuthn reste obligatoire. À sa prochaine connexion, un compte devenu strict perd ses appareils de confiance.
- Le titulaire voit les appareils et leur expiration dans `Profil` et peut retirer chacun. `openbastion-cli mfa reset` efface aussi les appareils de confiance. La création, la révocation et la suppression liée à un rôle strict sont auditées avant mutation ; si l'audit échoue, l'action échoue.

- **Un appareil de confiance ne remplit pas la condition `secondFactor` d'une politique** (ADR-0236) : elle demande que le second facteur ait été donné à cette connexion.

**Risque accepté :** un malware qui vole à la fois le mot de passe et le cookie du profil peut contourner le second facteur pendant la période restante. N'activez cette option que si ce compromis est acceptable ; elle reste désactivée par défaut et n'est jamais offerte aux rôles stricts.

## Approbation de connexion depuis une session ouverte (ADR-0179)

**Désactivée par défaut.** `MFA_PUSH_APPROVAL=on` (Authentication Service) ajoute `push` aux facteurs proposés pour une connexion locale ou LDAP déjà enrôlée. Le titulaire peut demander à une autre session authentifiée du même compte d'approuver la connexion en recopiant le nombre à deux chiffres.

- La Gateway déduit l'application depuis le `Referer` same-origin (`/ui/` ou `/portal/`) et ajoute l'adresse source observée ; le client ne fournit ni identité, ni adresse IP.
- La demande expire au bout de deux minutes ; trois demandes au plus par défi et une seule demande en attente par compte. Une nouvelle demande remplace la précédente.
- L'Admin UI et le User Portal recherchent les demandes du compte courant toutes les dix secondes. L'approbation exige la bonne valeur numérique ; une valeur erronée devient un refus. Le refus et l'approbation sont audités avant la décision.
- La page de connexion interroge le résultat au plus une fois par seconde. Le jeton n'est émis qu'après l'événement `auth.login` avec `second_factor=push` et `approved_by`, puis la demande approuvée est consommée atomiquement.
- Les rôles `MFA_PHISHING_RESISTANT_ROLES` n'acceptent jamais ce facteur. Il faut une session déjà ouverte du même compte ; une connexion sans session existante ne peut pas être approuvée par ce mécanisme.

Cette fonction n'est pas une notification externe : aucun push mobile, email, Slack ou Teams n'est envoyé. Elle reste désactivée par défaut.

## Connexion par passkey (ADR-0176)

**Désactivée par défaut.** `WEBAUTHN_PASSKEY_LOGIN=on` (Authentication Service, avec `WEBAUTHN_RP_ID` et `WEBAUTHN_ORIGINS`) permet à une **passkey** de connecter sans mot de passe : l'authentificateur propose lui-même le compte, et son code PIN ou sa biométrie prouve le second facteur. Une seule cérémonie, qui résiste à l'hameçonnage : elle satisfait `MFA_REQUIRED_ROLES` **et** `MFA_PHISHING_RESISTANT_ROLES`.

- **L'enrôlement suit les chemins des clés** : un code d'administrateur (`openbastion-cli mfa enrollment-code`) pour le premier facteur, la clé actuelle et un code pour une clé de plus. La requête porte `kind: "passkey"` ; l'authentificateur doit alors créer un identifiant résidant et vérifier l'utilisateur (drapeaux UP et UV), sinon rien n'est gardé. Une clé enrôlée avant reste une **clé de sécurité** : second facteur seulement.
- **La connexion** : `POST /auth/passkey/start` (sans identifiant), puis `POST /auth/passkey/verify`. Tout refus est le même `401`. Le mot de passe reste possible, et une passkey sert aussi de second facteur après lui.
- **Les comptes** : un compte local garde ses rôles ; un compte d'annuaire est **relu par le compte de service** à chaque connexion (il doit exister, ne pas être désactivé — `userAccountControl`, `pwdAccountLockedTime`, `nsAccountLock` — et appartenir à un groupe qui donne un rôle ; un annuaire qui ne répond pas donne `503`) ; un compte OIDC est **refusé**, pour que son fournisseur garde le pouvoir de le désactiver.
- **Le verrou d'un identifiant** (ADR-0181) ne l'arrête pas : elle ne nomme aucun identifiant. Le titulaire garde un accès pendant qu'un autre devine son mot de passe.
- **L'audit** : `auth.login_passkey` (le compte, l'empreinte et le nom de la clé) avant le jeton ; un refus est écrit au mieux (`auth.login_refused`, `method: passkey`).
- **Passkeys synchronisées** : un fournisseur (iCloud, Google, gestionnaire de mots de passe) peut copier une passkey sur d'autres appareils ; le serveur ne peut ni l'empêcher ni connaître ces appareils. Il garde les drapeaux BE (synchronisable) et BS (synchronisée), que la liste des moyens montre. `openbastion-cli mfa keys` affiche le genre de chaque clé (`passkey` ou `security-key`).
- **Une passkey perdue** se révoque comme une clé (`openbastion-cli mfa revoke-key`), ou par une remise à zéro.

## Ce que l'utilisateur voit, et les règles

- `POST /auth/login` (ou `/auth/ldap/login`) répond **`401`** avec `{"mfa": "required" | "enrollment_required", "challenge": …, "expiresIn": 300}` quand le mot de passe est bon : un client qui ne connaît pas le second facteur voit un refus. Puis `POST /auth/mfa/verify`, ou `/auth/mfa/enroll` et `/auth/mfa/enroll/confirm`.
- Le défi vaut **5 minutes** et **5 essais** ; ensuite il faut retaper le mot de passe. Chaque étape compte dans le budget de connexion par adresse de la Gateway.
- Un code vaut **±30 s** autour de l'heure du serveur, et **ne sert qu'une fois**.
- Les rôles du jeton sont ceux de la vérification du mot de passe.
- Ni le secret, ni un code, ni un défi n'est écrit dans un journal. L'émission d'un code, l'enrôlement, la remise à zéro et chaque connexion sont écrits **à l'audit**, avant d'être faits (ADR-0064) : sans l'Audit Service, ni code, ni remise à zéro, ni jeton.

## Clés de sécurité et passkeys (WebAuthn, ADR-0065)

TOTP arrête un mot de passe volé, pas l'hameçonnage : un faux site qui relaie le mot de passe et le code dans la minute passe. Une clé de sécurité (FIDO2), une passkey, Windows Hello ou Touch ID signent pour **l'origine que le navigateur a vue** : rien pour un faux site.

| Variable (Authentication Service) | Rôle |
|---|---|
| `WEBAUTHN_RP_ID` | Le domaine de l'Admin UI, sans schéma ni port : `bastion.example` |
| `WEBAUTHN_ORIGINS` | Ses origines exactes, séparées par des virgules : `https://bastion.example` ; `http://localhost:<port>` seulement pour le développement ; chacune sous `WEBAUTHN_RP_ID` |
| `MFA_PHISHING_RESISTANT_ROLES` | Les rôles pour lesquels **seule une clé compte** : `platform-admin` ; exige les deux variables ci-dessus, et vaut aussi exigence d'un second facteur |

- **Un rôle non strict** se voit proposer les deux facteurs à l'enrôlement, et l'un ou l'autre suffit ensuite.
- **Un rôle strict** n'enrôle qu'une clé ; un code TOTP ne lui donne plus de jeton. Un compte strict qui n'avait que TOTP doit enrôler une clé, avec un nouveau code d'enrôlement de l'administrateur (`openbastion-cli mfa enrollment-code`, comme pour TOTP).
- **Une clé dont le compteur de signatures recule est refusée** (une clé clonée) ; beaucoup de passkeys gardent un compteur nul, ce qui est admis.
- **Une clé de secours** (ADR-0066) : à l'étape de la clé, « Ajouter une clé de secours » demande **la signature de la clé actuelle et un code d'enrôlement de l'administrateur** — l'un sans l'autre ne suffit pas —, puis la nouvelle clé. 5 clés au plus par compte.
- **Une clé perdue**, parmi plusieurs : l'administrateur la révoque seule, les autres restent ; si c'était la dernière d'un rôle strict, l'enrôlement est redemandé à la connexion suivante.

```sh
openbastion-cli mfa keys -authn unix:///run/openbastion/authentication/internal.sock -username alice
#   q2Lr…Xw  name "YubiKey du bureau"  enrolled 2026-11-01T09:12:03Z  last used 2026-11-01T10:40:51Z
#   9fTn…Aq  name ""  enrolled 2026-11-01T09:20:44Z  last used never
openbastion-cli mfa revoke-key -authn unix:///run/openbastion/authentication/internal.sock -username alice -key q2Lr…Xw
```

**Le nom d'une clé** (ADR-0175) : son titulaire le donne à l'enrôlement (champ facultatif de l'assistant) et le change dans le portail (`Profil`, « Renommer »). Il sert à reconnaître la clé à révoquer ; il ne décide rien, et c'est le texte de l'utilisateur : un nom trompeur (« clé de l'administrateur ») reste possible, la date d'ajout et de dernière connexion font foi. La CLI le cite entre guillemets. Un renommage est écrit à l'audit (`auth.device_renamed`, ancien et nouveau nom) **avant** d'être fait. Une clé enrôlée avant ADR-0175 n'a pas de nom (`""`).

La révocation est écrite à l'audit (`auth.mfa_webauthn_revoked`, ressource `<compte>/<clé>`) **avant** d'être faite : sans l'Audit Service, rien n'est révoqué.
- WebAuthn ne vaut que dans un navigateur, sur une origine déclarée : **un rôle strict ne se connecte pas par la CLI ni par l'API directe**. Changer l'adresse publique de l'Admin UI sans changer `WEBAUTHN_ORIGINS` rend les clés inutilisables.
- Aucune donnée d'appareil n'est demandée (attestation `none`) : n'importe quel authentificateur conforme est accepté.
