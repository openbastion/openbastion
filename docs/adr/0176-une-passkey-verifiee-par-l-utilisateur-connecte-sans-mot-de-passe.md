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
