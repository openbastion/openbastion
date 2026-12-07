# ADR-0168 — L'Admin UI et le User Portal partagent la même page de connexion ; l'accent de chaque application vient des tokens

**Statut** `Accepté` · 6 décembre 2026 · mis en œuvre dans la même pull request, à la demande explicite du propriétaire du 6 décembre 2026 (« Le `user-portal` doit partager la même page `login` de `admin-ui` sous AuthShell, EnrollWizard, etc. […] `user-portal` : bleu, `admin-ui` : orange, un peu comme sur `auth-standalone` »). Accepté sur son go du 7 décembre 2026 (« Accepté ADR-0168 »). Les éléments écartés faute de contrat serveur (points 6 et 7) sont repris par ADR-0175 à ADR-0181. Prolonge ADR-0165 ; ses styles suivent ADR-0166 et ADR-0167.

**Contexte**

- ADR-0165 a mis la connexion dans `@openbastion/auth-ui`. Le User Portal utilise `AuthFlow`. L'Admin UI n'en prend que `SecondFactor` : son premier pas offre le choix de l'annuaire (ADR-0061, ADR-0076), les fournisseurs OIDC (ADR-0035) et « se souvenir de mon identifiant », que la carte ne savait pas présenter.
- La page de l'Admin UI suit l'écran de référence `docs/ui/reference-screens/openbastion-auth-connexion.svg` : panneau de marque à gauche, carte de connexion à droite, langue en haut, aide et mentions en bas. Le portail n'avait que la carte.
- La maquette `auth-standalone` distingue les deux applications par la couleur : bleu pour le portail, ambre pour l'administration. Ses couleurs sont écrites en dur ; ADR-0166 n'admet que des tokens.
- `AuthFlow` teintait déjà l'en-tête de l'Admin UI, mais avec les tokens d'avertissement (`warning`), qui disent un état et non une application.
- `foundation.css` annonçait que l'écran de connexion « garde son espace de travail clair dans les deux thèmes ». C'était faux : ses tokens reposaient sur les neutres que le thème sombre redéfinit. En sombre, le fond devenait sombre et le texte clair, mais les champs de l'Admin UI restaient blancs, avec un texte clair dessus.

**Décision**

1. **`AuthShell`** (`@openbastion/auth-ui`) est la page de l'écran de référence, commune aux deux applications :
   - le panneau de marque : logotype, accroche, titre, description, trois garanties, pied ; il disparaît sous 700 px, comme avant ;
   - la colonne de connexion : la langue en haut, la carte, puis l'aide et les mentions en bas ;
   - la carte reprend celle d'`auth-standalone` : un en-tête avec la marque, le badge de l'application et son sous-titre.

   Chaque texte vient de l'application, comme dans ADR-0165. Le sélecteur de langue et les liens de mentions sont des emplacements que l'application remplit. Le retour OIDC de l'Admin UI s'affiche dans la même page.
2. **L'accent de chaque application est un attribut, pas une couleur.**
   - `AuthShell` pose `data-portal="admin"` ou `data-portal="user"`.
   - Sous `[data-portal="admin"]`, `foundation.css` redéfinit l'accent, l'action principale et son survol, le fond de l'en-tête de carte, sa bordure, le fond d'assurance et l'accent du panneau. Ils prennent une palette orange ajoutée aux tokens (`--ob-palette-orange-*`). Le bleu reste la valeur par défaut.
   - `check-contrast.mjs` vérifie onze paires, pour chaque application et chaque thème : texte sur l'action principale, au repos et au survol ; accent sur la carte ; badge sur l'en-tête ; texte ; texte secondaire ; texte d'assurance ; et, dans le panneau, l'accroche, le texte, le pied et les garanties sur leur carte. Le texte blanc sur l'orange est à 5,18:1.
3. **La page reste claire dans les deux thèmes**, comme `foundation.css` l'annonçait.
   - Ses neutres sont des tokens propres (`--ob-palette-login-neutral-*`), aux valeurs du thème clair, que le thème sombre ne redéfinit pas. Le panneau de marque y passe aussi : en sombre, ses garanties tombaient sur un gris sombre (`neutral-300` y vaut `#536577`), sur le bleu nuit.
   - La page pose `color-scheme: light` : les contrôles natifs restent clairs.
   - Les champs de la carte prennent les tokens de connexion, comme le faisaient ceux de l'Admin UI.
   - Le survol des boutons de la carte aussi : l'action principale passe à `login-primary-strong`, les boutons fantômes et celui du fournisseur à `login-canvas` ou `login-header`. Il s'écrit avec le préfixe des variantes de `Button` (`[&:hover:not(:disabled)]:`). Écrit `hover:`, `tailwind-merge` le garde à côté de celui de la variante, et `:hover:not(:disabled)`, plus spécifique, l'emporte : l'action de l'Admin UI passait au bleu du thème au survol (relevé par le propriétaire le 6 décembre 2026). Un bouton désactivé garde aussi ses couleurs sous le pointeur (`[&:hover:disabled]:`) : la règle `button:hover` de `styles.css` vaut pour tout bouton, désactivé ou non, et l'emporte sur un utilitaire ; « Continuer », vide et survolé, devenait blanc (relevé le même jour).
4. **Le premier pas d'`AuthFlow` reçoit trois options de l'application**, sans route propre :
   - `sources` : le choix de l'annuaire, en boutons radio, quand il y en a au moins deux ;
   - `before` : les boutons des fournisseurs OIDC, séparés du formulaire par « ou avec votre compte » ;
   - `remember` : la case « se souvenir de mon identifiant », et l'identifiant retenu.

   Le paquet ne stocke rien. L'Admin UI garde l'identifiant en `localStorage`, comme avant, et jamais le mot de passe. La route appelée reste choisie par l'application dans `signIn` : `/auth/login` ou `/auth/ldap/login`.
5. **L'Admin UI adopte `AuthShell` et `AuthFlow`.** Sa connexion passe en deux temps, comme celle du portail : l'identifiant, « Continuer », puis le mot de passe. Les fournisseurs OIDC restent au premier pas.
6. **Toujours écartés**, faute de contrat serveur : passkey sans mot de passe, codes de récupération, confiance accordée à l'appareil, notification push, détection SSO par domaine, verrouillage côté client. Les intégrer demande d'abord une route et un ADR (ADR-0165 § 1).
7. **Un refus se voit, et l'attente est celle du serveur** (ajout du 6 décembre 2026, après le commit `533ff962` du propriétaire, corrigé à sa demande, « Corriger sur place ») :
   - la carte tremble une fois à un refus (`motion-safe:animate-shake`, token `--ob-motion-shake`) ;
   - un `429` de la Gateway (budget de connexion, ADR-0014) bloque les deux boutons pendant son `Retry-After` et l'affiche en compte à rebours (`retryAfterOf`, `text.login.retryIn`, sur les tokens d'assurance). Le paquet ne compte aucun échec : le budget du serveur est le seul verrou, et un rechargement ne le lève pas ;
   - l'identifiant reste libre (nom local, d'annuaire, adresse) ; la détection SSO par domaine reste écartée (point 6).
   - Garde : `auth-shell.test.tsx` attend 61 s, vérifie le compte à rebours, les boutons, l'absence de couleur propre et la compilation des classes de cet état ; elle a trouvé `gap-2.5`, hors de l'échelle. Contre-épreuve : sans l'attente, elle échoue.

**Conséquences**

- (+) Une page, deux applications. Un rôle strict se connecte de la même façon aux deux.
- (+) Les règles `login-*` de `styles.css` sont retirées : environ 500 lignes. La page est en utilitaires sur les tokens (ADR-0166).
- (+) Banc d'équivalence d'ADR-0167, sur tout sauf la page de connexion : 0 écart.
  - Au repos : 69 relevés pour l'Admin UI, 21 pour le portail.
  - En états forcés : 7 767 couples élément-état pour l'Admin UI, 1 035 pour le portail.
  - Le banc remet le pointeur à l'origine après la connexion. Sans cela, il restait sur l'endroit où était le bouton, qui a bougé, et survolait une ligne de tableau : 24 faux écarts, tous des survols.
- (+) Gardes : `src/pages/login/auth-shell.test.tsx` (Admin UI) vérifie six choses.
  - Chaque classe rendue, aux deux pas, est un utilitaire que le thème compile. Ce test a trouvé `pt-32` et `pt-24`, hors de l'échelle des tokens.
  - Les deux applications rendent les mêmes classes ; seul `data-portal` les distingue. Aucune classe ne porte `warning` ni une couleur.
  - L'ordre du premier pas : fournisseurs, annuaire, identifiant, case.
  - Le survol de l'action principale remplace celui de la variante.
  - Aucun bouton de la carte, aux deux pas, ne survole sur un token du thème.
  - Chaque bouton du formulaire fixe son fond survolé quand il est désactivé.
- (+) Contre-épreuves :
  - remettre `border-warning` sur la carte fait échouer la garde ;
  - prendre l'orange 400 pour l'action principale fait échouer `check-contrast.mjs` (2,26:1) ;
  - écrire le survol en `hover:` fait échouer la garde du survol ; mesuré en navigateur, le survol donne `rgb(154, 52, 18)` (orange 800) dans l'Admin UI, `rgb(0, 67, 206)` dans le portail ;
  - retirer le survol de connexion du bouton « afficher le mot de passe » fait sortir `bg-surface-muted` et `text-fg`.
- (+) Le portail offre aussi le choix de l'annuaire (même lecture, même route que l'Admin UI ; mis en œuvre dans la pull request suivante). L'OIDC n'y est pas : la Gateway n'a qu'une URL de retour, celle de l'Admin UI, et l'ouvrir au portail demande un ADR.
- (−) Un clic de plus dans l'Admin UI (« Continuer »). Les tests de navigateur Go et les specs Playwright qui s'y connectent le suivent (`enterCredentials` dans `test/integration/cdp_test.go`).
- (−) Le lien « Mot de passe oublié ? », affiché sans action dans l'Admin UI, n'est pas repris : il n'a pas de route.
- (−) La page de connexion change visiblement : la carte et son en-tête remplacent le formulaire sans cadre de l'écran de référence, et le thème sombre ne l'assombrit plus. Le banc l'exclut pour cette raison.
- (−) Hors de cette page, un bouton désactivé et survolé prend encore le fond de `button:hover` (`styles.css`), quelle que soit sa variante. C'est antérieur à cet ADR ; le corriger dans `Button` change le rendu partout et revient à la migration (ADR-0167).
- (−) Dans la carte, les avis d'erreur suivent encore le thème. En sombre, ils restent lisibles, sur leurs propres paires.

**Alternatives envisagées**

- **Garder deux pages** : écarté ; deux copies d'un parcours de sécurité divergent (ADR-0162, ADR-0165).
- **Couleurs d'accent passées en props** : écarté ; une couleur hors des tokens échappe aux contrôles de contraste.
- **Reprendre l'ambre de la maquette (`warning`)** : écarté ; l'avertissement est un état, pas une application.
- **Une page de connexion sombre en thème sombre** : écarté. Il faudrait une seconde valeur pour chaque token de connexion, et l'écran de référence comme `foundation.css` la veulent claire.
- **Garder la connexion en un temps dans l'Admin UI** (une option d'`AuthFlow`) : écarté ; ce serait deux parcours dans un composant, et la demande est une page commune.
