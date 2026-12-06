# ADR-0165 — La connexion web est un paquet partagé : formulaire, second facteur et enrôlement WebAuthn, sur le contrat public

**Statut** `Proposé` · 5 décembre 2026 · mis en œuvre dans la même pull request, à la demande explicite du propriétaire du 5 décembre 2026 (« Crée le package de composants React partagés `@openbastion/auth-ui` pour l'authentification PAM et l'enrôlement WebAuthn/FIDO2 »), puis : « Tu dois implémenter (form login mfa, etc.) `auth-ui-package` dans `@openbastion/auth-ui`. Pour exemple tu as le projet `auth-standalone` ». `Accepté` seulement avec son go.

**Contexte**

- **Le serveur est complet.** `/auth/login` répond, quand un rôle exige un second facteur, un `401` qui porte un défi (`MFAChallenge`). Les routes `/auth/mfa/verify`, `/auth/mfa/enroll`, `/auth/mfa/enroll/confirm`, `/auth/mfa/webauthn/verify`, `/auth/mfa/webauthn/keys/add` et `/auth/mfa/webauthn/enroll/confirm` le terminent (ADR-0062, ADR-0065, ADR-0066). Un rôle strict n'admet que la clé de sécurité.
- **L'Admin UI sait tout faire.** `shared/webauthn.ts` (72 lignes) convertit les options en base64url et la réponse du navigateur ; `features/login/SecondFactor.tsx` (219 lignes) couvre le code, la clé, l'enrôlement et la clé de secours.
- **Le User Portal ne sait répondre qu'au code TOTP.** Mesuré le 5 décembre 2026 sur `main` : un compte dont le rôle exige une clé, ou un compte à enrôler, reçoit « Votre compte exige un second facteur que le portail ne prend pas encore en charge […] Connectez-vous à l'Admin UI. » Un opérateur au rôle strict ne peut donc pas entrer dans le portail.
- **ADR-0075 § 1** interdit au portail d'importer l'Admin UI ; le § 3 liste les paquets partagés admis. Aucun ne peut recevoir des appels de routes d'authentification : `ui` ne connaît aucun point d'accès. Le backlog le disait : « les gestes sur le second facteur depuis le portail attendent chacun leur ADR ».
- **La maquette de référence** (`auth-ui-package`, et son démonstrateur `auth-standalone`, fournis hors du dépôt) dessine une carte de connexion : identifiant puis mot de passe, onglets clé FIDO2 / code TOTP, assistant d'enrôlement en quatre étapes. Elle est simulée : les sessions sont fabriquées par la page (`setTimeout`, `Math.random`), le verrouillage est calculé côté client, et elle appelle un contrat qui n'existe pas (`/api/v1/auth/webauthn/register`, facteur `push`, codes de récupération, « faire confiance à cet appareil 14 jours », passkey sans mot de passe, détection SSO par domaine, nom d'appareil). Ses couleurs sont écrites en dur, elle dépend de `lucide-react`, et sa page charge des polices d'une origine tierce.

**Décision**

1. **Un paquet `web/packages/auth-ui/`** (`@openbastion/auth-ui`), consommé en source comme `@openbastion/ui` et `@openbastion/screen` (ADR-0162). Il contient :
   - `webauthn.ts` : la cérémonie du navigateur, déplacée de l'Admin UI sans changer ce qui est envoyé ;
   - `ceremonies.ts` : `readChallenge` (lit le défi d'un refus), puis `submitCode`, `signWithKey`, `addBackupKey`, `enrollKey`, `enrollTotp`, chacune sur les chemins exacts du contrat OpenAPI (`authPaths`) ;
   - les écrans de la maquette, réalisés sur ce contrat, en utilitaires Tailwind dont le thème est celui des tokens (ADR-0166) :
     - `AuthFlow` : la carte (en-tête de marque et badge du portail), l'identifiant, puis le mot de passe (afficher/masquer, alerte de verrouillage majuscules), puis le second facteur ;
     - `SecondFactor` : avec les deux facteurs offerts, deux onglets (motif d'onglets WAI-ARIA, flèches du clavier), la clé d'abord parce qu'elle résiste à l'hameçonnage ;
     - `EnrollWizard` : l'enrôlement en deux étapes avec leur progression. D'abord le code d'administrateur, et le choix du facteur si les deux sont offerts. Puis la cérémonie de la clé, ou le secret TOTP et un premier code. Il sert aussi à l'ajout d'une clé de secours ;
     - `CodeForm` : un seul champ `one-time-code` sous six cases dessinées, pour que gestionnaires de mots de passe et remplissage automatique le remplissent d'un coup.
   - **Ce qui n'est pas repris de la maquette**, faute de contrat, et parce que le simuler dans une page de connexion tromperait l'utilisateur sur sa sécurité : passkey sans mot de passe, codes de récupération, confiance accordée à l'appareil, notification push, détection SSO par domaine, nom d'appareil, choix plateforme/itinérant (les options du serveur en décident), verrouillage côté client, validation automatique au sixième chiffre (chaque essai compte parmi les 5 du défi).
2. **Le paquet n'a ni client HTTP, ni jeton, ni stockage, ni texte propre.**
   - L'application lui donne `post`, son propre client de même origine ; le jeton reste dans sa mémoire (règle frontend 3).
   - L'application lui donne `text`, ses mots et sa langue, et `renderError`, sa façon de dire un refus.
   - Le paquet n'invente aucune route et ne décide d'aucun accès : le serveur vérifie origine, `rpId`, défi, signature et compteur.
3. **Ce que le paquet refuse avant d'envoyer quoi que ce soit** (fail-closed côté client ; le serveur refuserait aussi) :
   - un facteur que le défi n'accepte pas, et une clé pour un défi d'enrôlement (`CeremonyError("factor-not-offered")`) ;
   - un code qui n'a pas six chiffres (`bad-code`) ;
   - un enrôlement ou une clé de secours sans code d'administrateur (`no-enrollment-code`) ;
   - des options WebAuthn sans défi : le navigateur n'est même pas sollicité (`WebAuthnError("no-options")`) ;
   - une réponse sans jeton ou sans secret, qui n'est pas une connexion ;
   - un facteur inconnu dans le défi est ignoré ; un défi sans facteur connu n'est pas un défi, et la page dit un refus.
4. **Un secret saisi ou reçu quitte la page après usage** : le code est effacé dès l'envoi, juste ou faux ; le code d'enrôlement aussi ; le secret TOTP disparaît avec la connexion.
5. **ADR-0075 § 3** reçoit la ligne `web/packages/auth-ui/`.
6. **Le User Portal utilise `AuthFlow`** et dit chaque refus avec ses propres mots, jamais avec le détail de l'API. `renderError` reçoit l'étape (`sign-in` ou `second-factor`) pour cela.
7. **L'Admin UI utilise `SecondFactor`**, dans une enveloppe (i18n, `Notice`). Il garde son premier pas : choix de l'annuaire (ADR-0061, ADR-0076), fournisseurs OIDC (ADR-0035), panneau de marque.
8. **Les sélecteurs de test ne visent plus de classe de style.** Les tests visent des rôles, des libellés, `input[name="code"]` ou `data-otp-cell`. Les tests de navigateur Go qui cherchaient `#second-factor-code` sont corrigés. La garde d'ADR-0134 (« un rôle strict ne se voit pas proposer de code ») cherchait cet identifiant disparu, et serait passée à vide.

**Conséquences**

- (+) Le portail accepte la clé de sécurité, l'enrôlement d'un premier facteur (code ou clé) et l'ajout d'une clé de secours : un rôle strict peut s'y connecter.
- (+) Mesuré le 5 décembre 2026 : `make ui-test ui-build` vert, Admin UI 408 tests, User Portal 187 ; `tsc` et `vite build` verts pour les deux. Sont nouveaux : six tests des cérémonies, deux tests d'onglets et de choix du facteur, cinq tests de connexion du portail. Cinq mutations des gardes (six chiffres, enrôlement, défi vide, type de défi, options sans défi) font chacune échouer un test.
- (+) Les tests WebAuthn de l'Admin UI passent sans changement de ce qui est envoyé. Une étape de plus seulement : « Continuer » entre le code d'administrateur et la cérémonie.
- (+) Sur processus réels, dans un Chromium sans tête : `TestADR0134_OpenSSHAndAWebAuthnStepUpInARealBrowser` (enrôlement d'une clé virtuelle dans l'assistant, puis OpenSSH), `TestScreenFlow_VNCInAHeadlessBrowser` (connexion de l'Admin UI par code TOTP, puis le portail), `TestMeActivityAndProfile_EndToEnd_…` (connexion du portail en deux temps), `TestAdminUI_OperatorPasteIsOpenedByTheProxysCodeInAHeadlessBrowser` : verts. `TestScreenFlow_RDPOperatorPasteInAHeadlessBrowser` s'est sauté localement (cible RDP absente) ; il a reçu la même correction de sélecteur.
- (−) L'Admin UI n'utilise pas encore `AuthFlow` : son premier pas offre annuaires et fournisseurs OIDC, que la carte ne sait pas encore présenter. Le portail n'offre toujours ni annuaire ni OIDC.
- (−) La connexion du portail prend un clic de plus (« Continuer » après l'identifiant), comme la maquette.
- (−) Le second pas de l'Admin UI change légèrement d'aspect : les tailles de police tombent sur l'échelle des tokens (par exemple 0,8 rem au lieu de 0,8125 rem), et les points de rupture sont ceux des tokens (48 rem, 64 rem), plus 700 px et 900 px.
- (−) Le refus d'une clé par le portail dit « Second facteur refusé. » au lieu de « Code refusé. ».
- (−) Non vérifié ici : une vraie clé de sécurité dans un vrai navigateur sur la pile. Les tests de navigateur existants (`test/integration`) ne couvrent pas le second facteur WebAuthn.

**Alternatives envisagées**

- **Reprendre la maquette telle quelle, avec un adaptateur** (`AuthAdapter` : `verifyFido2`, `verifyRecoveryCode`, `registerWebAuthnCredential`…) : écarté. Ses méthodes n'ont pas de route en face, et l'adaptateur laissait chaque application fabriquer une session (« `authenticateWithPasskey` » rendait un résultat sans serveur).
- **Copier `SecondFactor` dans le portail** : écarté. Deux copies d'une cérémonie de sécurité divergent ; ADR-0162 a déjà tranché pour un paquet dans ce cas.
- **Mettre le second facteur dans `@openbastion/ui`** : écarté. `ui` ne connaît aucune route (ADR-0075 § 3).
- **Une bibliothèque WebAuthn tierce** (`@simplewebauthn/browser`) : écartée. 70 lignes sans dépendance suffisent, et sont testées.
