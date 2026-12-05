# ADR-0162 — Le visualiseur d'écran est un paquet partagé entre l'Admin UI et le User Portal

**Statut** `Accepté` · 4 décembre 2026 · proposé le 4 décembre 2026 (#384), accepté par le propriétaire du projet le 4 décembre 2026 (« Accepté »). Mis en œuvre : incrément 1 le 4 décembre 2026 (paquet et déplacement, #385), incrément 2 le 5 décembre 2026 (« Ouvrir l'écran » dans le portail, #386), incrément 3 le 5 décembre 2026 (test de navigateur du portail servi par la Gateway).

**Contexte**

- **La demande.** Le lot UP-05 d'[ADR-0075](0075-architecture-du-user-portal-et-socle-frontend-partage.md) ouvre les écrans RDP et VNC depuis le User Portal. Le propriétaire a donné son « Go pour le UP-05 » le 4 décembre 2026.
- **Le côté serveur existe et sert déjà le navigateur.**
  - `POST /sessions/{id}/connect` répond `{ protocol, attach, expiresAt }` pour un écran. Le ticket reste côté Gateway, dans un cookie `HttpOnly`, `SameSite=Strict`, à usage unique et limité au chemin `/sessions/{id}/screen` (ADR-0071, ADR-0088).
  - Le WebSocket de même origine `/sessions/{id}/screen` porte le protocole d'écran : images PNG et rectangles, pointeur, clavier, redimensionnement, presse-papiers (ADR-0071, ADR-0092, ADR-0095, ADR-0096).
  - Rien n'est à ajouter côté Gateway ni côté Broker : le portail est servi sur la même origine (ADR-0075 § 7), donc le cookie lui est rendu.
- **Le client de ce protocole n'existe que dans l'Admin UI**, sous `web/admin-ui/src/features/screen/`, mesuré le 4 décembre 2026 :
  - `protocol.ts` (279 lignes) : l'encodage et le décodage des messages ;
  - `keys.ts` (55 lignes) : clavier en keysym et en scancode, boutons ;
  - `ScreenViewer.tsx` (550 lignes) : le canvas, les entrées, le redimensionnement, le presse-papiers, la fin d'écran. Il dépend de l'i18n, des notices et des boutons de l'Admin UI, et d'`OperatorPaste` ;
  - `OperatorPaste.tsx` et `pasteCrypto.ts` : le collage d'un secret, scellé et soumis à une clé de sécurité (ADR-0133).
  - Le tout est couvert par 854 lignes de tests unitaires, des tests de navigateur sur processus réels (`test/integration/screen_*_browser_test.go`) et les jobs Windows (`windows-rdp.yml`), qui se déclenchent sur `web/admin-ui/src/features/screen/**`.
- **Ce qu'ADR-0075 interdit et permet.**
  - Le portail n'importe rien de l'Admin UI (§ 1).
  - Les paquets partagés admis sont listés au § 3 : `icons`, `design-tokens`, `ui`, `api-client`, `contracts`, `utilities`.
  - Aucun ne peut recevoir un client de protocole d'écran : `ui` ne connaît aucun point d'accès ni ressource PAM, et `utilities` n'a pas de logique métier.
  - Partager ce code demande donc une décision.

**Décision**

1. **Un paquet `web/packages/screen/`** (`@openbastion/screen`) reçoit, sans changer leur comportement :
   - le protocole (`protocol.ts`) et le clavier (`keys.ts`), avec leurs tests ;
   - un composant `ScreenView` : canvas, entrées, redimensionnement, presse-papiers, fin d'écran.
2. **Le paquet ne connaît aucune route.**
   - L'application lui donne le chemin d'attachement que `connect` a rendu, et rien d'autre.
   - Il refuse un chemin qui n'est pas de la forme `/sessions/{id}/screen` sur l'origine de la page.
   - Il ne lit ni n'écrit aucun jeton, aucun cookie, aucun stockage.
   - Les textes affichés lui sont passés par l'application : chacune garde ses libellés et sa langue.
   - Le paquet dépend de `react` et `@openbastion/ui`, jamais d'une application.
3. **L'Admin UI garde son enveloppe.**
   - `ScreenViewer` devient l'enveloppe du composant partagé, avec ses textes, ses notices et `OperatorPaste`.
   - Ce que voient l'opérateur et les tests de navigateur (rôles, libellés, sélecteurs) ne change pas.
   - Le collage de secret (ADR-0133) reste dans l'Admin UI : il exige une clé de sécurité, que le portail ne prend pas en charge (UP-01).
4. **Le portail ouvre un écran.**
   - Pour une session RDP ou VNC active, « Ouvrir l'écran » appelle `connect`, puis monte `ScreenView` sur le chemin rendu.
   - La fin de l'écran est dite, et rien n'est rouvert de soi-même.
   - Le presse-papiers suit les droits du compte, que le proxy applique (ADR-0096) ; le portail n'en décide rien.
5. **CI.**
   - `windows-rdp.yml` se déclenche aussi sur `web/packages/screen/**`.
   - `make ui-test` et `make ui-build` construisent le paquet avant les deux applications, comme `icons`.
   - Les tests unitaires du protocole et du composant vivent dans le paquet. Ceux de l'enveloppe restent dans l'Admin UI.
6. **ADR-0075 § 3** reçoit la ligne `web/packages/screen/` : client du protocole d'écran de la Gateway, sans route, sans jeton, sans stockage, sans texte propre.

**Conséquences**

- (+) Un seul client du protocole d'écran, éprouvé par les tests de navigateur et Windows existants, sert les deux applications.
- (+) Rien ne change côté serveur, et aucune garantie n'est affaiblie : le ticket ne quitte pas la Gateway, la politique de sécurité du contenu reste celle de `/ui/`.
- (−) Le déplacement touche du code d'écran sensible et éprouvé sur Windows. Le premier incrément est un déplacement sans changement de comportement : la suite existante doit passer telle quelle, Windows compris, avant que le portail ne l'utilise.
- (−) Un paquet de plus à construire, versionner et auditer (`npm ci`, lockfile, Dependabot, `make vuln`).
- (−) Le collage de secret n'est pas offert dans le portail.

**Plan**

1. Incrément 1 : le paquet, avec le déplacement de `protocol.ts`, `keys.ts` et du cœur de `ScreenViewer`. L'Admin UI passe par lui. Aucun changement visible ; CI complète, Windows compris.
2. Incrément 2 : « Ouvrir l'écran » dans la rubrique « Sessions » du portail, avec ses tests et ses mutations.
3. Incrément 3 : un test de navigateur du portail servi par la Gateway, qui ouvre l'écran VNC de la cible de démonstration. Il refermera aussi la limite notée au service de `/portal/`.

**Alternatives envisagées**

- **Copier le visualiseur dans le portail** : deux copies d'un client de protocole sensible, dont une sans tests de navigateur ni tests Windows. Toute correction devrait être faite deux fois. Écartée.
- **Importer le visualiseur de l'Admin UI depuis le portail** : interdit par ADR-0075 § 1. Écartée.
- **Renvoyer vers l'Admin UI pour ouvrir l'écran** : le jeton reste en mémoire dans chaque application, donc l'utilisateur devrait se reconnecter. Cela mélange aussi les parcours qu'ADR-0075 sépare. Écartée.
- **Le placer dans `@openbastion/ui`** : ce paquet ne connaît aucun point d'accès ni ressource PAM (ADR-0075 § 3). Y mettre un client de protocole romprait sa frontière. Écartée.

**Écarts de mise en œuvre**

- **Incrément 1, tests** (décision 5) : les tests du protocole et du composant restent dans l'Admin UI (`web/admin-ui/src/features/screen/screen.test.tsx`), où ils passent par l'enveloppe et donc par le paquet. Le paquet est consommé en source, comme `@openbastion/ui`, et n'a pas d'exécuteur de tests propre. Une contre-épreuve par mutations sur le code déplacé (origine de l'attachement, code de fin, collage de secret, textes, sous-protocole) est tuée par cette suite. Renversable : un exécuteur Vitest dans le paquet, si un troisième consommateur apparaît.
- **Incrément 1, construction** (décision 5) : `make ui-test` et `make ui-build` n'ont rien à construire pour lui, pour la même raison ; contrairement à `icons`, il n'a pas de `dist/`. Le `Dockerfile` copie le paquet avec les autres.
- **Incrément 1, dépendances** : `@openbastion/screen` déclare `react` et `@openbastion/ui` en dépendances paires. Les deux applications résolvent `@openbastion/*` depuis leur propre `node_modules` (`tsconfig.json`), comme Radix.
- **Incrément 2, cookie** : le portail, dont toutes les requêtes partaient en `credentials: "omit"`, reçoit un seul appel en `same-origin`, celui du `connect` d'écran ; sans lui, le navigateur ignorerait le cookie d'attachement. C'est la même règle que dans l'Admin UI.
- **Incrément 2, mots** : le sens des codes de fin est propre au portail. Une cause côté compte (épinglage, TLS, NLA, Kerberos, identifiants) renvoie à l'administrateur du compte au lieu de nommer le coffre.
- **Incrément 3, cible** : le test ouvre l'écran VNC de la cible du job PostgreSQL de la CI (le vrai TigerVNC, `OPENBASTION_VNC_TARGET`), ou la fausse cible RFB sans elle, et non celle de la démonstration Base44. C'est un sous-test de `TestScreenFlow_VNCInAHeadlessBrowser`, qui partage sa pile, sauté si le portail n'est pas construit.
