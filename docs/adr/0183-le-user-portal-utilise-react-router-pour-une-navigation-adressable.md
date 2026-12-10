# ADR-0183 — Le User Portal utilise `react-router` pour une navigation adressable et protégée

**Statut** `Accepté` · 7 décembre 2026 · sur instruction du propriétaire du projet (« Go la mise en œuvre retenue avec en plus l'intégration de React Router (`react-router`) »).

**Contexte**

- UP-01 d'ADR-0075 gardait la destination dans un `useState` : les pages n'avaient pas d'URL propre, les liens profonds et le retour navigateur ne fonctionnaient pas.
- L'ADR-0075 § 1 laissait explicitement le routeur du portail à une décision séparée. L'ADR-0137 a déjà retenu `react-router` comme routeur de l'Admin UI.
- Le portail est servi sous `/portal/` (base Vite) et possède un retour OIDC dédié (ADR-0169). Le jeton d'accès reste en mémoire seulement (ADR-0036 et ADR-0075 § 6) : un rechargement doit donc continuer à déconnecter l'utilisateur.

**Décision**

1. **`react-router` est le routeur du User Portal**, en mode bibliothèque. L'application crée son `BrowserRouter` avec `basename="/portal"` ; elle conserve l'API publique et le client `Api` existants. Aucun gestionnaire d'état supplémentaire n'est ajouté.
2. **Routes applicatives explicites** : `/`, `/resources`, `/requests`, `/sessions`, `/approvals`, `/activity`, `/profile` et `/oidc/callback`. Les actions de navigation passent par `useNavigate`; le shell reste propriétaire de la présentation et la route active détermine sa destination.
3. **Garde d'authentification fail-closed** : sans jeton en mémoire, toute route applicative présente la connexion ; la route OIDC reste accessible pour terminer une tentative. Après authentification, l'utilisateur arrive à `/`. À la déconnexion, le jeton est retiré du client et la navigation revient à `/`. Une route inconnue authentifiée redirige vers `/`.
4. **OIDC** : `/oidc/callback` lit `code` et `state`, les retire de l'historique avant l'appel public, puis navigue vers `/` uniquement après validation du jeton. L'URL d'autorisation du fournisseur reste une navigation externe, pas une route interne.
5. **Tests** : les tests unitaires utilisent `MemoryRouter`; un test d'intégration du shell vérifie les URL réelles avec `BrowserRouter`. Aucun état d'authentification ni jeton n'est sérialisé dans l'URL, le stockage navigateur ou l'état de navigation.

**Conséquences**

- (+) Les destinations sont adressables, partageables dans une session authentifiée et compatibles avec retour/précédent du navigateur.
- (+) Le retour OIDC est une route explicite et distincte des pages protégées.
- (+) Les routes restent dans le périmètre `/portal/`.
- (−) La Gateway ne sert pas encore `/portal/` (ADR-0075 § 7) ; son montage et son fallback SPA ne font pas partie de cette mise en œuvre et restent obligatoires avant toute exposition en production.
- (−) Un rechargement détruit le jeton en mémoire et renvoie à la connexion, même sur une URL de page profonde. C'est intentionnel : aucune persistance de jeton n'est introduite.
- (−) Le routeur ne remplace ni l'autorisation backend ni les politiques : masquer une route ou une action ne confère aucun droit.
- (−) Les routes nouvelles doivent être ajoutées à la déclaration et aux tests ; aucune découverte automatique de routes.

**Alternatives envisagées**

- **Conserver la destination en `useState`** : écarté ; ne fournit ni URL adressable, ni historique de navigation cohérent.
- **Utiliser un routeur de données avec loaders/actions** : écarté pour ce lot ; les lectures et mutations restent dans les services de page et le client API public, afin de préserver les contrats et contrôles déjà testés.
- **Persister le jeton pour restaurer une route profonde après rechargement** : écarté ; contraire à l'invariant de jeton en mémoire seulement.


**État de mise en œuvre**

- `BrowserApp` monte `BrowserRouter` avec le préfixe `/portal`; `AppRouter` porte les routes et les gardes. Les tests emploient `MemoryRouter` et vérifient également le changement d'URL avec `BrowserRouter`.
- Le callback OIDC utilise le `useLocation` du routeur ; les URL externes du fournisseur restent des navigations externes.
- La livraison de la route `/portal/*` dans la Gateway est volontairement hors périmètre de cette PR. L'application n'est donc pas encore exposée en production par cette seule modification.

**Mise en œuvre** (7 décembre 2026, commit `371cb1e`, PR openbastion/openbastion#435)

- `BrowserRouter` avec `basename="/portal"` dans `web/user-portal/src/app/App.tsx` ; `MemoryRouter` dans les tests.
- **Preuves** : tests Vitest du portail (`app.test.tsx`) ; `test/integration` `TestUserPortal_BilingualAndAddressableRoutesInARealBrowser` dans un vrai Chromium, joué en CI (`integration.yml`) et passé dans cette session le 9 décembre 2026.
