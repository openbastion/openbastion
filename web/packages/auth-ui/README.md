# @openbastion/auth-ui

La connexion de l'Admin UI et du User Portal ([ADR-0165](../../../docs/adr/0165-les-parcours-d-authentification-web-partagent-les-ceremonies-webauthn.md), [ADR-0168](../../../docs/adr/0168-l-admin-ui-et-le-user-portal-partagent-la-meme-page-de-connexion.md)) : la page, le formulaire du compte, la connexion sans mot de passe par passkey (ADR-0176), le second facteur (code ou clé de sécurité), l'enrôlement et la clé de secours. Tout passe par le contrat public (`docs/api/rest/openapi.yaml`, `/auth/login` et `/auth/mfa/*`).

## Contenu

| Export | Rôle |
|---|---|
| `AuthShell` | La page de l'écran de référence (`openbastion-auth-connexion.svg`) : panneau de marque (`panel`), langue (`language`), puis la carte, l'aide (`help`) et les mentions (`legal`). Pose `data-portal` (`admin` ou `user`), qui choisit l'accent dans les tokens ; reste claire dans les deux thèmes. |
| `AuthFlow` | La carte complète : identifiant, puis mot de passe (afficher/masquer, alerte de verrouillage majuscules), puis le second facteur demandé par le serveur. En-tête avec la marque, le badge et le sous-titre de l'application. Au premier pas, en option : `before` (fournisseurs OIDC, puis « ou avec votre compte »), `sources` (choix de l'annuaire), `remember` (la case et l'identifiant retenu par l'application), `discover` (ADR-0180 : l'application demande `POST /auth/discover` et, sur `oidc`, démarre ce fournisseur avec l'identifiant en `loginHint` ; `false` ou une erreur mènent au mot de passe), `passkey` (ADR-0176 : affichage du bouton uniquement si `GET /auth/passkey` confirme `enabled: true`), `text.activation` (ADR-0229 : « J'ai un code d'activation », `POST /auth/activate`, puis le mot de passe ; `onActivated` ramène l'application à ses comptes locaux). |
| `SecondFactor` | Le second pas. Si le défi offre les deux facteurs, deux onglets : la clé d'abord, puis le code. Un rôle strict ne voit que sa clé. |
| `EnrollWizard` | L'enrôlement de la première clé WebAuthn en quatre étapes (préparer, enregistrer, nommer, confirmer ; ADR-0200), avec défi serveur démarré au moment de la cérémonie et confirmation explicite. Le TOTP conserve ses deux étapes ; l'ajout d'une clé de secours conserve la règle ADR-0066. |
| `CodeForm` | Les six chiffres : un seul champ (`autocomplete="one-time-code"`), six cases dessinées dessous. |
| `readChallenge`, `submitCode`, `signWithKey`, `enrollKey`, `enrollTotp`, `addBackupKey`, `authPaths` | Les cérémonies sans écran, sur les chemins exacts du contrat. La première clé WebAuthn sépare aussi le démarrage du défi (`startKeyEnrollment`) et sa confirmation (`confirmKeyEnrollment`) pour exposer les quatre étapes sans stocker le code ni le jeton. |
| `signInWithPasskey` (`POST /auth/passkey/start` puis `/verify`, sans identifiant), `sign`, `register` | La cérémonie WebAuthn du navigateur : base64url ↔ tampons, sans dépendance. |
| `CeremonyError`, `WebAuthnError` | Les refus levés **avant** tout envoi : facteur non offert, code qui n'a pas six chiffres, code d'enrôlement absent, options WebAuthn sans défi, clé muette. |

## Ce que le paquet ne fait pas

- **Aucun client HTTP, jeton ni stockage.** L'application donne `post` (son client de même origine) et `signIn`, et garde le jeton en mémoire. Le paquet ne mémorise rien : l'identifiant retenu est celui que l'application lui passe (`remember.initialIdentifier`) et qu'elle stocke elle-même ; jamais le mot de passe, ni l'appareil.
- **Aucun texte propre.** L'application donne `text` (`AuthText`), dans sa langue, et `renderError`, sa façon de dire un refus (rôle `alert`).
- **Aucune route inventée, aucun accès décidé.** Le serveur vérifie l'origine, le `rpId`, le défi, la signature et le compteur.
- **Rien que le serveur ne sait pas faire.** Les fonctions non livrées restent absentes : « faire confiance à cet appareil » et notification push. Les codes de récupération et la détection SSO par domaine sont déjà intégrés à leurs incréments respectifs.

## Styles

Les composants utilisent des utilitaires Tailwind dont le thème est celui des tokens ([ADR-0166](../../../docs/adr/0166-postcss-et-tailwind-pour-les-styles-web-partages.md), `@openbastion/design-tokens/tailwind.css`). Ils n'ont aucune couleur, aucun espacement et aucune taille propres. L'accent d'une application est un attribut (`data-portal`), dont `foundation.css` tire les tokens `--ob-color-login-*`, vérifiés par `check-contrast.mjs` pour chaque application et chaque thème (ADR-0168). L'entrée Tailwind de chaque application déclare ce dossier par `@source`. Les contrôles restent les primitives de `@openbastion/ui`.

## Utilisation

```tsx
<AuthShell portal="user-portal" panel={text.auth.panel} help={text.auth.help}>
  <AuthFlow
    portal="user-portal"
    text={text.auth}
    signIn={async (username, password) => (await api.request("POST", "/auth/login", { username, password })).accessToken}
    challengeOf={(err) => (err instanceof ApiError ? readChallenge(err.status, err.body) : null)}
    post={(path, body) => api.request("POST", path, body)}
    renderError={(err, step) => <Alert>{say(err, step)}</Alert>}
    onToken={setToken}
  />
</AuthShell>
```

Les deux applications utilisent `AuthShell` et `AuthFlow` : `web/user-portal/src/pages/login/Login.tsx` (bleu) et `web/admin-ui/src/pages/login/Login.tsx` (orange, avec annuaires, fournisseurs OIDC, langue et identifiant retenu).

Le paquet est consommé en source, comme `@openbastion/ui` et `@openbastion/screen`. Ses tests tournent dans les applications : `web/admin-ui/src/pages/login/auth-ui.test.ts`, `webauthn.test.tsx`, `login.test.tsx`, `auth-shell.test.tsx` et `web/user-portal/src/pages/login/Login.test.tsx`.
