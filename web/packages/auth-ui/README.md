# @openbastion/auth-ui

La connexion de l'Admin UI et du User Portal ([ADR-0165](../../../docs/adr/0165-les-parcours-d-authentification-web-partagent-les-ceremonies-webauthn.md)) : le formulaire du compte, le second facteur (code ou clé de sécurité), l'enrôlement et la clé de secours. Tout passe par le contrat public (`docs/api/rest/openapi.yaml`, `/auth/login` et `/auth/mfa/*`).

## Contenu

| Export | Rôle |
|---|---|
| `AuthFlow` | La carte complète : identifiant, puis mot de passe (afficher/masquer, alerte de verrouillage majuscules), puis le second facteur demandé par le serveur. Badge et en-tête selon `portal` (`admin-ui` ou `user-portal`). |
| `SecondFactor` | Le second pas. Si le défi offre les deux facteurs, deux onglets : la clé d'abord, puis le code. Un rôle strict ne voit que sa clé. |
| `EnrollWizard` | L'enrôlement en deux étapes avec leur progression : code d'administrateur (et choix du facteur si les deux sont offerts), puis cérémonie de la clé, ou secret TOTP et premier code. Sert aussi à l'ajout d'une clé de secours (ADR-0066). |
| `CodeForm` | Les six chiffres : un seul champ (`autocomplete="one-time-code"`), six cases dessinées dessous. |
| `readChallenge`, `submitCode`, `signWithKey`, `enrollKey`, `enrollTotp`, `addBackupKey`, `authPaths` | Les cérémonies sans écran, sur les chemins exacts du contrat. |
| `sign`, `register` | La cérémonie WebAuthn du navigateur : base64url ↔ tampons, sans dépendance. |
| `CeremonyError`, `WebAuthnError` | Les refus levés **avant** tout envoi : facteur non offert, code qui n'a pas six chiffres, code d'enrôlement absent, options WebAuthn sans défi, clé muette. |

## Ce que le paquet ne fait pas

- **Aucun client HTTP, jeton ni stockage.** L'application donne `post` (son client de même origine) et `signIn`, et garde le jeton en mémoire. Rien n'est mémorisé : ni l'identifiant, ni l'appareil.
- **Aucun texte propre.** L'application donne `text` (`AuthText`), dans sa langue, et `renderError`, sa façon de dire un refus (rôle `alert`).
- **Aucune route inventée, aucun accès décidé.** Le serveur vérifie l'origine, le `rpId`, le défi, la signature et le compteur.
- **Rien que le serveur ne sait pas faire.** La maquette de référence proposait aussi d'autres gestes, qui n'existent pas dans le contrat et ne sont donc pas ici : connexion par passkey sans mot de passe, codes de récupération, « faire confiance à cet appareil », notification push, détection SSO par domaine, nom d'appareil.

## Styles

Les composants utilisent des utilitaires Tailwind dont le thème est celui des tokens ([ADR-0166](../../../docs/adr/0166-postcss-et-tailwind-pour-les-styles-web-partages.md), `@openbastion/design-tokens/tailwind.css`). Ils n'ont aucune couleur, aucun espacement et aucune taille propres. L'entrée Tailwind de chaque application déclare ce dossier par `@source`. Les contrôles restent les primitives de `@openbastion/ui`.

## Utilisation

```tsx
<AuthFlow
  portal="user-portal"
  text={text.auth}
  signIn={async (username, password) => (await api.request("POST", "/auth/login", { username, password })).accessToken}
  challengeOf={(err) => (err instanceof ApiError ? readChallenge(err.status, err.body) : null)}
  post={(path, body) => api.request("POST", path, body)}
  renderError={(err, step) => <Alert>{say(err, step)}</Alert>}
  onToken={setToken}
/>
```

Le User Portal utilise `AuthFlow` (`web/user-portal/src/features/login/Login.tsx`). L'Admin UI garde sa propre page pour le premier pas (annuaires, fournisseurs OIDC, panneau de marque) et utilise `SecondFactor` (`web/admin-ui/src/features/login/SecondFactor.tsx`).

Le paquet est consommé en source, comme `@openbastion/ui` et `@openbastion/screen`. Ses tests tournent dans les applications : `web/admin-ui/src/features/login/auth-ui.test.ts`, `webauthn.test.tsx`, `login.test.tsx` et `web/user-portal/src/features/login/Login.test.tsx`.
