# Notes sur les contraintes de cet environnement de build

## 2026-11-24 — Précision de la mesure d'encodage PNG RDP/VNC

Le banc de mesure `rdp_measure_test.go` tronquait chaque durée à la microseconde,
puis arrondissait la médiane à 0,1 ms. Un encodage inférieur à 0,05 ms devenait
ainsi `0.0 ms`, ce qui faisait échouer l'assertion exigeant une durée positive
alors que l'encodage avait bien eu lieu. La mesure conserve maintenant les
`time.Duration` jusqu'au calcul de la médiane, convertit les nanosecondes en
millisecondes et expose trois décimales (résolution de 1 µs). Le journal utilise
le même format. Aucun chemin de production, seuil de sécurité, budget de débit
ou limite de rate limiting n'est modifié.

Validation sur LT209227 : le test de précision déterministe passe ; le test
`TestSessionMeterMeasuresWhatItSees` passe trois fois ; la mutation qui ramène
l'arrondi à 0,1 ms échoue bien sur 49 µs (1 mutation tuée sur 1). La suite du
module RDP/VNC passe avec 101 lignes `--- PASS` ; `go test -race ./... -count=1`
passe également. `make -o proto-gen build vet`, `gofmt -l` et `git diff --check`
passent. `buf` n'est pas installé : `proto-gen` a été sauté et les fichiers
`*.pb.go` ignorés ont été copiés depuis le checkout `main` au même commit
`cff1c3c6` pour valider le module. Les tests interop nécessitant FreeRDP/Docker,
Windows ou le Video Recorder réel restent ignorés ; aucun test Windows n'a été
lancé localement.

## 2026-11-12 — Le package d’icônes est regroupé sous web/packages (ADR-0073)

Le package `@openbastion/icons` a été déplacé de `web/openbastion-icons/` vers
`web/packages/icons/`, sans changement de son nom npm, de ses exports ni de son
contenu fonctionnel. La dépendance locale de l’Admin UI et son lockfile pointent
maintenant vers `../packages/icons`. Les commandes Make, le cache Node de la CI,
Dependabot, le contrôle de licence, le contrôle des couleurs et les scripts de
build/audit utilisent le nouvel emplacement.

`deploy/base44/docker-compose.yml` monte les packages communs en lecture seule
mais donne au seul package d’icônes un montage imbriqué inscriptible : tsup y
écrit un fichier de configuration temporaire et `dist/`. Son `node_modules`
reste dans un volume dédié ;
`deploy/docker-compose/Dockerfile` le construit depuis `web/packages/icons/`.
L’arborescence, le guide Design System, le skill frontend et l’ADR-0075 (encore
proposé) sont alignés. L’ADR-0073 porte désormais la décision normative : le package d’icônes est
centralisé sous `web/packages/icons/` et la documentation active pointe vers
ce nouvel emplacement. Les relevés historiques conservent le chemin observé
à leur date de rédaction.

Pour la branche de travail longue, `origin/main` a été récupéré au début de
l’incrément (`2a7de575`, déjà ancêtre), puis à nouveau avant les validations.
La seconde vérification a trouvé `7784ba7` (PR #149) ; ce changement a été intégré
sans conflit dans `806a54f` avant la poursuite. Le contrôle sera répété avant
chaque incrément significatif et avant chaque push ; toute avance de `main` sera
intégrée dans cette branche avant de poursuivre.

## 2026-11-12 — La sidebar respecte le thème clair

La navigation latérale utilisait les mêmes tokens sombres dans les deux thèmes.
Les tokens `chrome` sont maintenant réellement thématiques : en mode clair, la
sidebar utilise une surface neutre `#F0F3F7`, des textes foncés et un accent bleu
sobre ; en mode sombre, elle conserve la surface `#17222D`, les textes clairs et
l’accent lumineux. Les états de survol, sélection, bordure et favoris suivent
les mêmes tokens, sans surcharge CSS spécifique au composant.

Validation : `make ui-tokens-test` passe avec 18 paires contrôlées par thème ;
les quatre paires de navigation dépassent 4,5:1 dans les deux thèmes. `npm test`
passe (14 fichiers, 148 tests). TypeScript et le build Vite passent avec une
sortie isolée sous `/tmp/openbastion-admin-ui-build-check`. Le build standard
`make ui-build` n’a pas pu nettoyer `web/admin-ui/dist/assets` : des artefacts
préexistants appartiennent à `root` (EACCES). Le serveur Vite Base44 transforme
bien `main.tsx` avec les nouveaux tokens.

## 2026-11-12 — Base44 monte les packages frontend locaux

Le serveur Vite Base44 installait les dépendances de l'Admin UI depuis son
lockfile, mais le conteneur ne montait ni `web/packages/design-tokens` ni
`web/packages/ui`. Les liens symboliques créés par npm pointaient donc vers
`/packages`, absent du conteneur, et Vite ne pouvait pas résoudre
`@openbastion/design-tokens/tokens.css`. Le service `web` monte maintenant
`web/packages` en lecture seule à `/packages`, chemin attendu par les dépendances
`file:../packages/*`.

Validation : `docker compose config` passe ; après recréation, le service `web`
est healthy, les deux CSS sont résolus depuis `/packages`, la transformation Vite
de `src/app/main.tsx` réussit et `/` répond HTTP 200. `npm test` passe (14
fichiers, 148 tests) et `npm run build` passe (TypeScript et Vite).

## 2026-11-12 — Empreinte de provenance du skill design system corrigée

La migration du guide interne `ui-ux-design-system` vers les tokens canoniques
avait modifié son `SKILL.md` sans mettre à jour son empreinte SHA-256 dans
`docs/licensing/skills-provenance.json`. Le contrôle `make license-check` échouait
avant même le scan Trivy des images. Le manifeste porte maintenant l'empreinte
du fichier réellement versionné ; l'origine historique, les auteurs et la
licence restent inchangés.

Validation : `make license-check` confirme les 95 skills (85 tiers, 10 internes),
les 95 empreintes de fichiers, les 85 hashes Skills CLI v1, les révisions, les
licences et les notices.

## 2026-11-12 — Le build Docker de l'Admin UI embarque les packages partagés

Le premier build d'image après la migration du design system échouait parce que
le Dockerfile copiait l'Admin UI et les icônes, mais omettait les packages locaux
`web/packages/design-tokens` et `web/packages/ui` référencés par les dépendances
`file:` du lockfile. Le stage UI copie désormais ces deux répertoires à leurs
chemins relatifs attendus avant `npm ci`.

Validation : `docker build --target ui -f deploy/docker-compose/Dockerfile`
construit l'image UI, résout les trois packages locaux, exécute TypeScript et
Vite et produit `/ui/dist`.

## 2026-11-12 — Charte graphique formalisée dans ADR-0073 et ADR-0075

La décision de conception OpenBastion Infrastructure est maintenant inscrite
explicitement dans ADR-0073 §3.1, avec sa direction ergonomique inspirée des
consoles d'infrastructure, ses limites de propriété intellectuelle, sa palette
clair/sombre, les thèmes système/explicites, les exigences responsive et la
cible WCAG 2.2 AA. La section 4 d'ADR-0073 précise la frontière entre wrappers
React de l'Admin UI et packages frontend partagés.

ADR-0075 §3.1 relie explicitement cette décision à l'identité commune du User
Portal, sans fusionner les parcours métier. Les packages tokens, primitives
CSS et icônes restent les sources de vérité partagées. Aucun nouvel ADR ni
nouvelle dépendance runtime n'a été ajouté ; le statut proposé d'ADR-0075 est
préservé.

## 2026-11-12 — ADR-0073 Design System : connexion, icônes et garde-fous de tokens (étape 5E)

Les écrans de connexion locale, de second facteur et le retour OIDC utilisent les
surfaces, champs, détails et boutons partagés. Le secret TOTP d'enrôlement reste
affiché une seule fois et les parcours MFA/OIDC conservent leurs contrats et
leur ordre d'exécution ; le test OIDC vérifie aussi l'adoption de la surface
partagée.

Les icônes React utilisent les propriétés SVG compatibles JSX et héritent de
`currentColor` pour leur accent au lieu d'une couleur cyan codée en dur. Le
fichier CSS du package d'icônes ne définit plus une palette concurrente : il
s'appuie sur le token d'accent partagé. Les styles Admin UI remplacent les
couleurs et ombres restantes de cette tranche par les tokens sémantiques et
ajoutent des adaptations `forced-colors` aux primitives et au shell.

Le contrôle `check-app-colors.mjs`, branché à `make ui-tokens-test`, refuse les
couleurs CSS littérales dans les sources de l'Admin UI, des primitives partagées
et des icônes React. Il complète, sans les remplacer, les mesures de contraste
opaques du script de tokens.

Validation : `make ui-test ui-build` réussit (14 fichiers Vitest, 148 tests,
TypeScript et build Vite) avant le dernier ajustement du retour OIDC ; ce dernier
est couvert par le même test de flux et sera revalidé après modification.
Le contrôle de contraste mesure 36 paires conformes dans les deux thèmes ; le
contrôle de couleurs littérales passe. `npm run audit:icons` ne rapporte aucune
erreur, mais conserve 125 avertissements de géométrie similaire entre variantes
claire/sombre. La revue visuelle multi-viewport et l'audit lecteur d'écran restent
à effectuer.

## 2026-11-12 — ADR-0073 Design System : commandes enregistrées et replay vidéo (étape 5D)

Les commandes enregistrées sont présentées dans une surface partagée avec un
entête de section accessible, le compteur de commandes, la pagination et les
états vides. Le terminal de replay utilise désormais les tokens chrome pour
son fond, son texte, ses marqueurs et ses horodatages ; aucune commande n’est
interprétée ou exécutée par l’interface.

La relecture vidéo utilise une surface dédiée, des contrôles partagés et des
états de chargement accessibles. Les commandes de lecture, pause, arrêt, pas à
pas, vitesse, chargement des segments, limitation mémoire et état de fin sont
préservés. Le canvas garde son focus visible avec l’accent chrome adapté au fond
sombre. Les contrats API et les limites de replay ne changent pas.

Validation : make ui-test ui-build réussit (14 fichiers Vitest, 148 tests,
TypeScript et build Vite) ; les 36 paires de contraste restent conformes. Les
avertissements React préexistants sur les attributs SVG des icônes subsistent.
La revue visuelle multi-viewport et l’audit lecteur d’écran restent à effectuer.

## 2026-11-12 — ADR-0073 Design System : sessions et approbations (étape 5C)

Les demandes d’approbation et de break-glass utilisent la table partagée avec
caption accessible, en-têtes explicites, défilement horizontal local et actions
à cibles de 40 px. Les états de chargement et d’absence de demande utilisent
l’état vide partagé ; la pagination, les badges de statut, les confirmations
et les décisions API restent inchangés. Les avertissements de troncature sont
annoncés comme notices de statut.

La recherche d’une session et son détail utilisent les surfaces, formulaires,
détails structurés et actions partagés. L’ouverture d’écran, la reconnexion,
la révocation et les demandes de décision conservent leurs handlers et leurs
contrats API. Les tables HTML globales et leurs styles applicatifs ont été
retirés : les inventaires et les demandes passent tous par les primitives UI.

Validation : make ui-test ui-build réussit (14 fichiers Vitest, 147 tests,
TypeScript et build Vite) ; 36 paires de contraste vérifiées. La migration du
replay vidéo et des commandes enregistrées reste à faire. La revue visuelle
multi-viewport et l’audit lecteur d’écran restent à effectuer.

## 2026-11-12 — ADR-0073 Design System : inventaire des comptes et formulaires (étape 5B)

L’inventaire des comptes utilise maintenant la table partagée avec en-têtes
sémantiques, caption accessible, densité structurée et défilement horizontal
local. Les filtres et vues enregistrées utilisent les patterns partagés de
barre de filtres, grille responsive et formulaire de sauvegarde. Les actions
de ligne conservent leur confirmation, leurs appels API et leurs états d’erreur.
Le formulaire d’enregistrement des comptes et celui des politiques utilisent
les surfaces, champs et actions du package UI.

Les vues enregistrées restent limitées aux filtres catégoriels de la page
chargée ; la recherche libre n’est pas persistée et aucune donnée de compte
n’est ajoutée au stockage local. Le contrat des endpoints n’a pas changé.

## 2026-11-12 — ADR-0073 Design System : Overview et Security Center (étape 5A)

Les écrans Overview et Security Center consomment maintenant les patterns
opérationnels partagés : grille responsive d’indicateurs, cartes de statistiques,
surfaces de section, notes contextuelles, en-têtes de section et états vides.
Les groupes d’indicateurs sont nommés avec role=group pour exposer leur contexte
aux technologies d’assistance. Les métriques restent exclusivement issues des
réponses des endpoints existants ; aucun chiffre ou état synthétique n’est
introduit. Les classes locales de présentation des deux écrans sont réduites
aux détails métier propres aux constats de sécurité.

Validation : make ui-test ui-build réussit (14 fichiers Vitest, 147 tests,
TypeScript et build Vite). Le contrôle des 36 paires de contraste reste vert.
La migration des écrans comptes, politiques, sessions et replay est à venir ;
aucun contrôle visuel multi-viewport n’a été réalisé faute de navigateur
headless sur LT209227.

## 2026-11-12 — ADR-0073 Design System : primitives UI partagées (étape 4)

Le package privé `web/packages/ui/` fournit les primitives CSS framework-neutral
(boutons, badges, notices, surfaces, en-têtes, formulaires et pagination). Il
consomme exclusivement les tokens sémantiques et ne contient ni logique métier,
ni JavaScript navigateur, ni dépendance tierce. Les wrappers React, libellés et
états API restent dans `web/admin-ui/src/shared/ui/`, conformément à ADR-0075.

L’Admin UI utilise ces primitives pour les badges de statut, les messages
d’erreur/succès, les formulaires partagés, les confirmations, la pagination,
les préférences, les actions de comptes et les contrôles de la console d’écran.
Les états inconnus du Broker restent visibles avec un badge neutre ; les notices
d’erreur exposent `role=alert`, les confirmations d’état `role=status`.

Validation : `make ui-test ui-build` réussit (14 fichiers Vitest, 147 tests,
TypeScript et build Vite). `make ui-tokens-test` vérifie 36 paires de contraste
(18 par thème), y compris les fonds sémantiques des badges et notices. Les
avertissements React sur les attributs SVG des icônes restent préexistants.
La revue visuelle multi-viewport et l’audit lecteur d’écran restent à effectuer.

## 2026-11-12 — ADR-0073 Design System : shell opérateur (étape 3)

Le shell de l'Admin UI adopte désormais un en-tête clair et une barre latérale
sombre persistante, avec navigation groupée, état actif bleu, favoris, footer
et états de focus adaptés au chrome sombre. La largeur de navigation est de
256 px (72 px repliée), l'en-tête de 64 px. La navigation mobile reste un panneau
avec backdrop, focus initial et fermeture par Échap. Les contrôles de navigation
et les actions de l'en-tête conservent une hauteur minimale de 40 px, y compris
en densité compacte et à 320 px.

Les boutons primaires utilisent maintenant le couple accent/texte-sur-accent,
qui conserve le contraste en thème clair comme sombre. Le nom accessible des
boutons de navigation est explicite même lorsque leurs libellés sont masqués
dans la barre latérale repliée. Les favoris restent disponibles dans le panneau
mobile. Les clés et le format des préférences UX-05 ne changent pas.

Validation : `make ui-test ui-build` réussit (13 fichiers Vitest, 142 tests,
TypeScript et build Vite). `make ui-tokens-test` vérifie 26 paires de contraste
(13 par thème). Aucun navigateur headless n'est installé sur LT209227 ; aucun
contrôle par capture d'écran ou test visuel automatisé n'a donc été revendiqué.
Les avertissements React des attributs SVG `stroke-width`, `stroke-linecap` et
`stroke-linejoin` restent préexistants dans les icônes.

## 2026-11-12 — ADR-0073 Design System : fondations de tokens (étape 2)

Le package privé `web/packages/design-tokens/` fournit les tokens CSS canoniques
OpenBastion Infrastructure : palettes clair/sombre, rôles sémantiques, focus,
statuts, chrome, espacements, rayons, ombres, typographie et mouvement. Il ne
contient aucun JavaScript navigateur ni dépendance tierce. L'Admin UI l'importe
avant ses styles applicatifs ; `styles.css` conserve uniquement des alias de
compatibilité vers les tokens partagés.

`main.tsx` applique le thème et la densité depuis les préférences de présentation
non sensibles avant le premier rendu React. Les clés de stockage et leur format
restent inchangés ; aucun jeton, secret ou identifiant de ressource n'est lu ou
écrit par ce mécanisme.

`make ui-tokens-test` vérifie avec Node.js les paires de contraste opaques
déclarées pour les deux thèmes. Les valeurs mesurées et leurs limites restent
documentées dans `docs/development/admin-ui-design-system.md` : elles ne valent
pas audit de tous les composants rendus.

Validation sur LT209227 : `make ui-test ui-build` réussit ; 13 fichiers Vitest,
142 tests réussis, vérification TypeScript et build Vite réussis. Le build du
package `@openbastion/icons` réussit également. Vitest signale encore des
avertissements React préexistants sur `stroke-width`, `stroke-linecap` et
`stroke-linejoin` dans des SVG d'icônes ; ils ne font pas échouer les tests et
ne sont pas introduits par le package de tokens.

## 2026-11-12 — ADR-0073 UX-05 : personnalisation et productivité

Le stockage UX-05 est **local au navigateur**, versionné et limité aux préférences
de présentation et de navigation. Il n'est ni lié à une identité OpenBastion, ni
synchronisé entre appareils. Un navigateur partagé partage donc ces préférences
entre ses utilisateurs : ne pas y placer d'information personnelle ou sensible.

- `openbastion.admin-ui.preferences.v1` conserve le thème (système/clair/sombre),
  la densité, l'état réduit de la navigation, la destination initiale et les
  identifiants de sections favorites. Aucun jeton, cookie, compte, hôte ou
  identifiant de session n'y est écrit.
- `openbastion.admin-ui.account-views.v1` conserve au plus 12 vues, nommées
  (32 caractères maximum), avec quatre filtres catégoriels : protocole,
  approbation, identité épinglée et rotation due/en échec. Le texte de recherche
  libre, les identifiants de comptes, noms de ressources, utilisateurs et
  cibles ne sont jamais sauvegardés. Les vues s'appliquent uniquement à la page
  de comptes déjà chargée (20 lignes) ; elles ne déclenchent aucune recherche
  globale et ne prétendent pas couvrir l'inventaire complet.
- Les deux formats sont versionnés, validés à la lecture, bornés et tolèrent un
  stockage absent, corrompu ou refusé. Les secrets et jetons restent soumis à
  la règle frontend : mémoire uniquement.
- Le thème système suit les changements de préférence OS. Les raccourcis
  complémentaires sont `Alt+Maj+1..6` pour les sections, ignorés dans les
  champs éditables ; `Ctrl/⌘+K` ouvre toujours la palette.
- Les changements de section déplacent le focus vers la zone principale. Le
  dialogue de préférences gère focus initial, boucle de tabulation, Échap et
  restauration du focus déclencheur.

Aucune API, table PostgreSQL, règle d'autorisation, dépendance runtime, route
Gateway ou événement d'audit n'est ajouté. La persistance multi-appareils et
les vues globales/partagées restent hors de ce lot.

## 2026-11-12 — ADR-0073 UX-04 : tableau de bord et centre de sécurité

La Vue générale affiche les totaux renvoyés par `GET /vault/accounts` et
`GET /sessions?status=pending_approval`. Les sources gardent leurs états de
chargement et d'erreur séparés : un refus n'est jamais converti en zéro. Le
compteur de rotations à examiner porte uniquement sur les comptes effectivement
chargés et les champs explicites `rotationOwedSince` / `rotationFailures`.

Le Centre de sécurité examine au plus 100 comptes de la première page et
signale uniquement des faits déduits de leurs métadonnées : clé d'hôte SSH
absente, identité TLS VNC/RDP incomplète, rotation après usage due, échecs de
rotation ou rotation planifiée échue. Lorsque le total dépasse la page chargée,
la couverture partielle est explicitement indiquée. Aucun score de risque,
état de conformité ou agrégat extrapolé n'est produit.

**Limite d'API constatée** : bien que `/audit/events` figure dans
`docs/api/rest/openapi.yaml`, la Gateway n'enregistre actuellement aucune
route publique correspondante. Le Centre de sécurité n'appelle donc ni cette
route non implémentée, ni directement l'Audit Service ou sa base. Le flux
d'audit, les alertes comportementales, la santé des proxies et les scores
explicables nécessiteront des contrats publics et contrôles d'accès dédiés.

Aucune route Gateway, règle d'autorisation, dépendance runtime, donnée
persistée côté navigateur ou nouveau service n'est ajouté. Le tableau de bord
et le Centre de sécurité utilisent exclusivement la même API publique et
l'instance `Api` existante.

Validation : `VITEST_MAX_WORKERS=1 make ui-test` — 9 fichiers, 128 tests
réussis ; `make ui-build` — TypeScript et build Vite réussis ; `git diff
--check` propre. Le mode Vitest mono-worker est utilisé pour éviter les
timeouts de tests existants observés avec la concurrence par défaut sur
LT209227 ; le code de production et les dépendances ne changent pas.

## 2026-11-12 — ADR-0073 UX-03 : parcours PAM cohérents

Les états connus du Session Broker (`pending_approval`, `active`, `terminated`, `expired`, `denied`)
sont traduits dans un badge commun ; les valeurs inconnues restent visibles sans leur attribuer une
sémantique inventée. Les écrans comptes et approbations distinguent désormais chargement, résultat
vide et données disponibles. La relecture de commandes présente la session et le volume associé,
avec un état vide explicite ; les commandes restent du texte échappé. Le changement de page d'une
relecture conserve l'identifiant de session initial, même si le champ de saisie est modifié.

Une confirmation accessible (dialogue d'alerte, focus initial sur Annuler, boucle de tabulation,
Échap, retour du focus) précède le renouvellement d'un secret, la désactivation d'un compte, l'approbation ou le refus
d'une session, et la terminaison. Elle décrit la ressource et l'effet attendu, notamment la vérification du secret par le Vault avant adoption. Une terminaison n'est pas
annoncée comme réussie avant le retour du Broker, qui confirme après révocation par le proxy. Les
échecs gardent le dialogue ouvert et affichent la notice existante. Aucun appel API n'est émis à
l'annulation.

Aucun endpoint, rôle, règle d'autorisation, dépendance runtime, stockage de secret, ou nouveau flux
d'audit n'est ajouté. Le Gateway/Broker/Vault restent les autorités ; les secrets restent
write-only côté UI.


## 2026-11-12 — ADR-0073 UX-02 : productivité opérateur

La palette de commandes est accessible depuis l'en-tête et par `Ctrl+K` / `Cmd+K`. Elle filtre
uniquement les quatre destinations Admin UI réellement implémentées et permet de rechercher une
session par identifiant via `GET /sessions/{sessionId}`. L'API Gateway reste l'autorité : les refus
403/404/503 sont rendus par la notice existante, sans contournement ni recherche directe dans un
service. Le focus entre et sort de la palette, `Escape` ferme, les flèches changent la commande
active et `Entrée` l'exécute.

La liste des comptes possède un filtre local qui ne s'applique qu'à la page déjà chargée (20 au
maximum). L'interface annonce explicitement ce périmètre ; aucun filtrage local n'est présenté
comme une recherche exhaustive. Aucun endpoint, dépendance npm à l'exécution, stockage navigateur
ou donnée sensible persistée n'a été ajouté.

Les recherches globales d'audit, les filtres serveur et l'indexation de ressources non exposées
restent hors de portée tant que les contrats API publics correspondants n'existent pas.


Ce fichier documente une contrainte réelle rencontrée en démarrant l'implémentation, et les décisions prises en réponse — à lire avant de juger que le transport HTTP/JSON ci-dessous est un écart d'architecture. Ce n'en est pas un : c'est une substitution de transport documentée, réversible, qui n'a touché aucun contrat.

## Ce qui a été découvert

L'environnement de build utilisé pour amorcer ce dépôt a un accès réseau restreint à une liste explicite de domaines (dépôts Ubuntu, GitHub, PyPI, npm, crates.io). Deux familles de domaines Go semblaient absentes :

- `golang.org/x/*` (imports "vanity" — leur résolution nécessite une requête HTTP vers `golang.org` lui-même)
- `google.golang.org/*` (même mécanisme — `google.golang.org/grpc`, `google.golang.org/protobuf`)

**Mise à jour** : `golang.org/x/crypto` et `golang.org/x/sys` sont en réalité utilisables, via un contournement simple — une directive `replace` dans `go.mod` pointant vers le mirroir GitHub officiel du projet, qui est bien accessible (`codeload.github.com` est autorisé) :

```
require golang.org/x/crypto v0.24.0
replace golang.org/x/crypto => github.com/golang/crypto v0.24.0
```

Ce contournement a été vérifié avec un vrai serveur SSH (clé hôte, `ssh.ServerConfig`, listener réel) qui compile et tourne. **`services/proxy/ssh-proxy` utilise donc le vrai paquet `golang.org/x/crypto/ssh`**, pas une réimplémentation. Le contournement n'a en revanche pas été retesté pour `google.golang.org/grpc` et `google.golang.org/protobuf` (dépendances beaucoup plus lourdes, avec leur propre graphe de dépendances) — le transport HTTP/JSON documenté ci-dessous reste donc en vigueur pour l'inter-services, uniquement.

**Deux détails pratiques rencontrés en mettant en place ce contournement**, pour quiconque reproduirait la démarche :

1. **`go.sum` est committé** (`services/proxy/ssh-proxy/go.sum`), avec les empreintes de `github.com/golang/crypto` et `github.com/golang/sys`. Une fois `go.sum` présent, `GOSUMDB=off` n'est plus nécessaire — la vérification se fait localement contre `go.sum`, jamais contre `sum.golang.org` (lui aussi hors allowlist). Seul `GOPROXY=direct` reste utile dans ce sandbox précis (le `Makefile` l'exporte pour tous les contributeurs, sandbox ou non — inoffensif dans un environnement réseau normal).
2. **Un comportement du mode workspace observé empiriquement** : quand un module a *à la fois* une dépendance locale résolue par `go.work` (`pkg/proxycore`) *et* une dépendance externe avec `replace` (`golang.org/x/crypto`), la résolution de la dépendance locale échouait (`module lookup disabled by GOPROXY=off`) alors qu'elle réussit pour un module qui n'a *que* des dépendances locales (comme `test/integration` ou `session-broker`). Un `replace` explicite supplémentaire vers le chemin local (`replace .../pkg/proxycore => ../../../pkg/proxycore`) lève l'ambiguïté — voir `services/proxy/ssh-proxy/go.mod`.

## Écart de modèle de données découvert en implémentant le codec SSH

`privileged_accounts` (`docs/architecture/data-architecture.md` §3) ne porte pas de champ `username` distinct de `name`/`target_host` — or authentifier une session SSH vers la cible exige un nom d'utilisateur. `EstablishSessionRequest` (`docs/api/grpc/README.md` §4) n'a pas non plus ce champ. Contournement documenté dans le code (`ssh-proxy/internal/interfaces/http.go`, `EstablishSessionRequest.TargetUser`) : threading explicite du champ jusqu'à ce que le modèle de données et le contrat proto soient mis à jour formellement — pas une omission silencieuse.

## API Gateway et Authentication Service

**Nouveau service : `services/access/authentication`.** Mots de passe hachés en Argon2id réel (`golang.org/x/crypto/argon2`, même contournement replace que pour `x/crypto/ssh`), format PHC auto-porteur (salt + paramètres + hash dans une seule chaîne, pas de colonne salt séparée). Jetons signés HMAC-SHA256 — **volontairement pas un vrai JWT** : aucune bibliothèque JWT externe n'a été ajoutée, cohérent avec le parti pris de ce projet de préférer la bibliothèque standard pour le code sensible (AES-GCM dans le Vault, SHA-256 pour le chaînage d'audit). La forme encodée (payload base64 + signature base64, séparés par un point) est volontairement proche d'un JWT pour que la bascule vers une vraie bibliothèque JWT, une fois `google.golang.org` joignable, reste un changement contenu à `infrastructure/token.go` — `application.TokenIssuer` n'expose aucun détail d'encodage dans sa signature.

**Écart documenté plutôt que masqué** : `docs/architecture/data-architecture.md` modélise `user_roles` comme table de jointure séparée contre une table `roles` autonome. Cet incrément simplifie en portant les noms de rôles directement sur `User` — `Authorization` possède déjà ce qu'un rôle peut *faire* (les politiques) ; `Authentication` possède quels rôles un utilisateur *a*. Séparer l'assignation de rôle dans sa propre table est un raffinement v0.0.1 direct, qui ne changerait aucun appelant de ce package.

**Nouveau service : `services/access/api-gateway`.** Point d'entrée public unique (`docs/architecture/system-overview.md`) : `POST /auth/login` (public, limité en débit spécifiquement — 5/minute par IP, plus strict que le reste), puis tout le reste sous `Authorization: Bearer <token>`, vérifié à chaque requête auprès du vrai `Authentication Service`. **L'injection de contexte d'identité est la pièce la plus importante** : sur `POST /sessions`, la Gateway écrase systématiquement `requestedBy` et `actorRoles` du corps de requête avec l'identité qu'elle vient de vérifier — quoi que le client ait pu revendiquer. Testé explicitement, à deux niveaux : au niveau HTTP unitaire (`TestHandleSessionsCollection_InjectsVerifiedIdentityOverridingClientClaims`, avec un faux Session Broker qui capture ce qu'il reçoit réellement) et en inter-processus réel (`gateway_flow_test.go`, où le client revendique explicitly `attacker-controlled-id` et le rôle `admin`, et où seule l'identité vérifiée par le vrai Authentication Service traverse jusqu'au vrai Session Broker).

**Portée volontairement limitée de cet incrément** : la Gateway route `POST /auth/login` et le cycle de vie complet de `/sessions/*` — le parcours MVP central. Les surfaces d'administration (`/vault/accounts/*`, `/policies`) restent accessibles directement sur leurs services respectifs, pas encore routées à travers la Gateway — un ajout direct suivant exactement le même patron (`forwardJSON`/passthrough) une fois nécessaire. Autre écart existant, non introduit par cet incrément mais rendu visible par lui : `Password Vault` n'impose aucune vérification RBAC sur ses propres opérations d'écriture (`onboard-account`, `rotate`) — seule la création de session le fait, via `Authorization.CheckAccess`. Une gestion de compte non gatée par rôle est un choix à corriger avant tout déploiement au-delà d'un pilote.

## Routage des surfaces d'administration à travers la Gateway

**Deux vrais manques comblés en routant, pas seulement un ajout de tuyauterie.**

1. **Rotation vraiment automatique.** `application.VaultService.Rotate` exigeait jusqu'ici un `newSecret` fourni explicitement — ce qui contredit l'exigence de `docs/architecture/system-overview.md` ("Rotation automatique") : un opérateur n'a jamais à inventer ni connaître la nouvelle valeur. `Rotate` génère désormais 32 octets aléatoires (`crypto/rand`) si `newSecret` est vide, testé explicitement (`TestRotate_AutoGeneratesSecretWhenNoneProvided`, `TestRotate_AutoGeneratesDifferentSecretsEachTime`) et vérifié en inter-processus réel (`admin_routes_test.go` : rotation via la Gateway, puis récupération directe du credential pour confirmer qu'il a réellement changé).
2. **Traduction REST publique ↔ contrat interne.** `POST /vault/accounts/{id}/rotate` (`docs/api/rest/openapi.yaml`, id dans l'URL, pas de corps) ne correspond pas à `POST /vault/v1/rotate` de Password Vault (accountId dans le corps JSON, antérieur à ce travail de routage). La Gateway traduit — extrait l'id du chemin, construit le corps, ne transmet jamais de secret côté client — plutôt que de changer le contrat interne déjà testé de Password Vault pour coller à une forme REST qui n'avait jamais été exercée de bout en bout avant maintenant.

**Même principe d'injection d'identité qu'ailleurs, appliqué à `POST /policies`** : `createdBy` est systématiquement écrasé par le nom d'utilisateur que la Gateway vient de vérifier, jamais celui que le client revendique — testé au niveau HTTP unitaire (faux backend qui capture) et en inter-processus réel (la politique créée via la Gateway avec un `createdBy` falsifié est ensuite vérifiée comme *effectivement fonctionnelle* via un vrai `CheckAccess`).

**Ce que cet incrément ne fait toujours pas** : aucune de ces routes admin n'exige de rôle particulier (ex. `admin`) — un jeton valide suffit, quel que soit le rôle qu'il porte. C'est un vrai gap de sécurité pour un déploiement au-delà d'un pilote, distinct de (mais lié à) l'absence de vérification RBAC sur les écritures du Password Vault lui-même, déjà signalée. Les deux sont liés : imposer un rôle au niveau Gateway sans que Password Vault vérifie quoi que ce soit en interne resterait un contrôle en un seul point, contournable par quiconque atteint directement le port de Password Vault.

## Ce que le codec SSH couvre, et ce qu'il ne couvre pas encore

**Couvert et testé** (`services/proxy/ssh-proxy/internal/sshcodec/codec_relay_test.go`) : un vrai `ssh.Client` (l'opérateur) se connecte à travers un vrai serveur SSH (le proxy), qui authentifie la connexion via un ticket à usage unique, récupère le credential auprès du Vault, s'authentifie vers une vraie fausse cible SSH avec ce credential exact, et relaie un shell interactif dans les deux sens — avec capture de commande (`RecordingTap`) et purge mémoire du credential en fin de session.

**Câblage Session Broker ↔ ssh-proxy — fait.** `Session Broker` expose désormais le vrai `POST /sessions/{id}/connect` public (`docs/api/rest/openapi.yaml`) : il résout les métadonnées du compte via `GET /vault/v1/accounts/{id}` (nouvellement implémenté, métadonnées seules), obtient un scope Vault, puis appelle le vrai `ProxyControl.EstablishSession` de `ssh-proxy` — et ne renvoie que le `connection_ticket` du proxy, jamais le `scope_token` Vault (`session-broker/internal/application`, `Connect`, testé explicitement : `TestConnect_NeverReturnsTheScopeTokenItself`). `test/integration/broker_flow_test.go` prouve l'ensemble sur **cinq** processus réels séparés, jusqu'à une vraie connexion SSH d'opérateur simulée à travers la vraie API publique du Broker.

**Écart de modèle de données comblé en cours de route** : `PrivilegedAccount` a maintenant un champ `Username` (`services/vault/password-vault/internal/domain/account.go`) — la solution définitive à l'écart signalé dans l'incrément précédent, pas seulement un contournement supplémentaire.

**Convention introduite** : `target_host` inclut désormais le port (`10.0.4.12:22`, pas seulement `10.0.4.12`) — nécessaire pour que `ssh-proxy` puisse `net.Dial` directement. À formaliser dans `docs/architecture/data-architecture.md` lors d'une prochaine révision.

**Non couvert par cet incrément** :
- ~~Les sous-systèmes `exec` et SFTP/SCP (seul `shell` interactif est géré).~~ **Levé par ADR-0038** pour SFTP et l'ancien SCP (chaque transfert enregistré avant d'être transmis) ; tout autre `exec` reste refusé.
- Une clé hôte persistée pour `ssh-proxy` (générée à chaque démarrage de processus actuellement).
- Un registre de proxies par `proxyServiceID` — `Session Broker` n'a qu'un seul `ProxyClient` configuré (`SSH_PROXY_URL`), suffisant tant que MVP ne couvre qu'un seul protocole (`docs/roadmap.md` §2).

## Conséquences pour ce qui est implémenté ici

| Ce que dit la `docs/api/grpc/README.md` | Ce qui est réellement codé dans ce sandbox | Pourquoi c'est un remplacement sûr |
|---|---|---|
| Transport interne en gRPC/Protobuf | HTTP/JSON, avec exactement les mêmes noms de champs que les messages `.proto` (`scope_token`, `calling_proxy_id`, `credential_material`, `actor_roles`, `decision_reason`, …) | `internal/interfaces/http.go` de chaque service est la seule couche concernée ; `internal/application` et `internal/domain` n'ont aucune dépendance à un transport |
| `POST /sessions/{id}/connect` retournant un `ConnectionTicket` (`docs/api/rest/openapi.yaml`) | `Session Broker` expose `POST /internal/v1/authorize-connection`, qui retourne le `scope_token` Vault directement — volontairement sous un chemin distinct, jamais exposé publiquement | Le vrai `connection_ticket` client-facing doit être émis par le proxy lui-même (`ProxyControl.EstablishSession`, `docs/api/grpc/README.md` §4) — maintenant implémenté dans `services/proxy/ssh-proxy`, mais pas encore appelé par le Session Broker (qui appelle toujours son propre endpoint interne). Le câblage Broker → Proxy est le prochain incrément |

Rien dans `internal/domain` ou `internal/application` ne mentionne HTTP, JSON, ni aucun détail de transport — c'est exactement la séparation Clean Architecture posée dans `docs/development/repository-structure.md` §3 qui rend ce remplacement sans douleur.

## Ce qui reste vrai et testé malgré la contrainte

- La purge mémoire du credential, octet par octet (`pkg/proxycore`).
- Le chiffrement enveloppe AES-256-GCM et le versionnement des secrets (`password-vault`).
- Le scope à usage unique et son rejet strict par identité de proxy (`password-vault`, prouvé aussi en inter-processus par `test/integration`).
- Le chaînage de hash de l'audit et la détection de falsification, y compris quand l'attaquant recalcule le hash de l'événement modifié (`audit-service`). *(Précisé à ADR-0026 : seulement s'il ne recalcule pas aussi tous les événements suivants — la chaîne n'a pas de clé ; et, jusqu'à ADR-0026, un déplacement d'octets entre deux champs voisins n'était pas détecté.)*
- Le RBAC deny-by-default, avec un `deny` explicite qui l'emporte toujours sur un `allow`, quel que soit l'ordre de création des politiques (`authorization`).
- L'audit fail-closed : un échec d'émission d'événement d'audit empêche l'octroi de la session plutôt que de l'accorder silencieusement sans trace (`session-broker`, cohérent avec `docs/deployment/high-availability.md` §1).
- Le fait que `VaultAuthorizer` (le port utilisé par le Session Broker) n'a structurellement aucune méthode `FetchCredential` — l'invariant ADR-0003 est encodé au niveau du système de types Go, pas seulement documenté.
- Un vrai protocole SSH de bout en bout — vrai client, vrai proxy, vraie cible — avec injection du credential exact récupéré au Vault, ticket de connexion à usage unique rejeté au niveau du handshake SSH lui-même s'il est invalide ou réutilisé, et capture de commande (`ssh-proxy`).
- Le flux complet AuthorizeScope → FetchCredential → purge → audit, entre deux vrais binaires séparés communiquant en HTTP réel (`test/integration/ssh_flow_test.go`).
- **Le flux complet de bout en bout — control plane ET data plane** — `CreateSession` (deny-by-default) → `POST /sessions/{id}/connect` réel (résolution de compte → scope Vault → `EstablishSession` sur le vrai `ssh-proxy`, ne renvoyant que le `connection_ticket`, jamais le `scope_token`) → vraie connexion SSH d'un opérateur simulé → vraie cible recevant le credential exact → chaîne d'audit intacte → session terminée ne peut plus se connecter — entre **cinq** vrais binaires séparés (`test/integration/broker_flow_test.go`).

## RBAC réel sur les écritures du Vault, et PostgreSQL réel

**Le dernier écart RBAC est comblé — les deux moitiés ensemble.** `application.VaultService.OnboardAccount` et `Rotate` appellent désormais un vrai `Authorization.CheckAccess`, fail-closed, avant toute écriture — exactement le même principe que l'audit fail-closed du Session Broker (`docs/deployment/high-availability.md` §1). La Gateway injecte les rôles vérifiés dans les requêtes qu'elle transmet, mais ne duplique pas la décision : c'est Password Vault lui-même qui refuse, qu'on l'atteigne via la Gateway ou directement sur son port. Testé à trois niveaux : unitaire (deny-by-default, fail-closed si Authorization injoignable, un rôle avec seulement les droits de création de session ne suffit pas à administrer un compte), HTTP (la Gateway écrase l'`actorRoles` revendiqué par le client), et inter-processus réel (`admin_routes_test.go` : refus 403 explicite avant toute politique, puis succès une fois la politique créée).

**Choix de conception** : un nouvel espace de ressource `vault:account-admin:<id>`, distinct de `vault:account:<id>` (vérifié pour la création de session). Le modèle de politiques (`docs/architecture/data-architecture.md` §3) n'a pas de dimension action — avoir le droit de session sur un compte n'offre donc aucun droit d'administration dessus, et réciproquement. C'est la façon la plus simple de séparer ces deux privilèges sans étendre le modèle de politiques.

**PostgreSQL réel, vérifié avec une vraie base qui tourne.** `postgresql` et `postgresql-contrib` s'installent via `apt-get` (dépôts Ubuntu, déjà autorisés) dans ce sandbox. `github.com/lib/pq` — hébergé directement sur GitHub, aucun problème d'import vanity contrairement à `golang.org/x/*` — se résout normalement via `GOPROXY=direct`. `services/vault/password-vault/internal/infrastructure/postgres_store.go` implémente les trois mêmes interfaces de dépôt que `InMemoryStore` (`domain.AccountRepository`, `domain.SecretRepository`, `domain.ScopeRepository`) — exactement le bénéfice de la séparation Clean Architecture annoncé depuis le début : aucun changement à `internal/application` pour faire la bascule.

**Écarts assumés, documentés dans `migrations/001_init.sql`** : les identifiants sont des `TEXT` fournis par l'appelant, pas des UUID générés par PostgreSQL comme le DDL d'origine (`docs/architecture/data-architecture.md` §3) le prévoyait — changer maintenant casserait tous les identifiants déjà utilisés partout ailleurs, pour un bénéfice marginal. Et `vault_scope_grants` n'existait pas dans le DDL de `docs/architecture/data-architecture.md` — les scopes à usage unique devaient bien vivre quelque part une fois la persistance réelle posée ; ajoutée en cohérence avec `domain.ScopeGrant`, pas improvisée à la volée.

**Un avantage concret de PostgreSQL sur `InMemoryStore`, prouvé et pas seulement affirmé** : `ConsumeIfValid` (le cœur du caractère « à usage unique » des scopes, ADR-0003) utilise un `UPDATE ... RETURNING` atomique — qui tiendrait sous plusieurs répliques de Password Vault partageant une base, contrairement au mutex Go d'`InMemoryStore`, qui ne protège que l'intérieur d'un seul processus.

**Preuve de persistance réelle, pas seulement « compile contre l'interface »** : `test/integration/postgres_flow_test.go` onboarde un compte sur un premier processus `password-vault`, **tue ce processus**, démarre un second processus entièrement séparé pointé sur la même base, et vérifie que le compte — et après rotation, le nouveau secret — y est toujours. C'est exactement la propriété qu'`InMemoryStore` ne pourrait jamais avoir.

**Limite pratique de ce sandbox, pas du code** : le service `postgresql` ne persiste pas de façon fiable entre deux appels d'outil séparés dans cet environnement (contrairement au système de fichiers) — `service postgresql start` doit être relancé avant toute suite de tests qui en dépend. `make test-postgres` et `TEST_DATABASE_URL` existent justement pour que ce soit un geste explicite et isolé, jamais une dépendance silencieuse de `make test`.

## RBAC réel sur l'Authorization Service lui-même, et PostgreSQL pour ses policies

**Le dernier gap RBAC connu est comblé.** `POST /policies` (création de politique) acceptait n'importe quel appelant jusqu'ici — explicitement signalé comme tel dans le commentaire de package de l'API Gateway et dans la section précédente de ce document. `application.AuthorizationService.CreatePolicy` exige désormais un accès sur une ressource dédiée, `authz:policy-admin`, vérifié via `CheckAccess` — **en interne, sans appel réseau** : Authorization est sa propre autorité ici, contrairement à Password Vault qui appelle Authorization à travers le réseau (`AuthorizationClient`, `vault_service.go`). Une erreur du dépôt de politiques reste fail-closed (jamais traitée comme un `allow`).

**Le problème de l'œuf et la poule, et comment il est résolu.** Si la création d'une politique exige déjà une politique, qui crée la toute première ? `AuthorizationService.BootstrapAdminPolicy(ctx, role, createdBy)` contourne volontairement `requirePolicyAdmin`, mais **seulement** quand le dépôt de politiques est entièrement vide (`PolicyRepository.Count() == 0`) — jamais sinon, même pour un rôle différent, pour qu'un appelant ultérieur (y compris compromis) ne puisse jamais s'octroyer un nouveau rôle admin sur un système déjà initialisé. `cmd/authorization/main.go` l'appelle à chaque démarrage (variable `BOOTSTRAP_ADMIN_ROLE`, défaut `platform-admin`) — un no-op sur tout redémarrage d'un système déjà initialisé, exactement le même principe qu'un jeton root HashiCorp Vault ou qu'un compte admin de bootstrap Keycloak, mais exprimé ici comme une politique ordinaire plutôt qu'un type de credential à part. Testé à trois niveaux, comme pour le gap Vault précédent : unitaire (refusé sans accès, refusé si l'accès ne vient que d'un rôle sans rapport, bootstrap crée la première politique sur un dépôt vide, bootstrap est un no-op dès qu'une politique existe déjà — même pour un rôle différent —, fail-closed si le dépôt erre), HTTP (la Gateway écrase désormais `actorRoles` sur `POST /policies` exactement comme elle le fait déjà pour l'onboarding/la rotation du Vault), et inter-processus réel (`admin_routes_test.go` : refus 403 explicite avant toute politique-admin, succès une fois la politique créée par `platform-admin`).

**PostgreSQL pour les policies**, même patron que le Vault : `services/access/authorization/migrations/001_init.sql` (même écart assumé — identifiants `TEXT`, pas de table `roles` séparée puisque les rôles restent des attributs fédérés par l'IdP, pas une entité gérée localement en MVP), `postgres_store.go` implémentant `domain.PolicyRepository` (`Create`, `ForRoles` — via `pq.Array` pour couvrir tous les rôles de l'appelant en une seule requête —, `Count`, qui fonde `BootstrapAdminPolicy`), `cmd/authorization/main.go` bascule sur `DATABASE_URL` avec repli en mémoire. Preuve de persistance réelle inter-processus, même format que pour le Vault : `TestPostgresFlow_PolicySurvivesAuthorizationProcessRestart` crée une politique sur un premier processus, le tue, démarre un second processus séparé sur la même base, et vérifie que la politique — et le fait que le bootstrap ne se relance jamais — survivent.

## Deux bugs réels trouvés en exerçant PostgreSQL pour de vrai, pas seulement « compile contre l'interface »

Les deux bugs suivants étaient invisibles avec `InMemoryStore` — rien n'y imposait les contraintes que PostgreSQL impose réellement — et seule l'exécution d'un vrai redémarrage de processus contre une vraie base les a fait apparaître. Les deux sont corrigés et chacun a désormais un test qui l'épingle indépendamment du moteur de stockage.

1. **Clé de chiffrement locale non stable entre redémarrages.** `infrastructure.NewLocalKMS()` générait une clé AES-256 aléatoire à chaque démarrage de processus, sans aucun moyen de la retrouver au redémarrage suivant — un `password-vault` redémarré ne pouvait donc **jamais** déchiffrer ce qu'un processus précédent avait scellé, ce qui défait entièrement l'intérêt de la persistance PostgreSQL pour les secrets. Corrigé par `NewLocalKMSFromHexKey(hexKey string)` : `cmd/password-vault/main.go` refuse désormais de démarrer si `DATABASE_URL` est défini sans `KMS_KEY_HEX` (fail-closed, pas un repli silencieux sur une clé aléatoire) — `openssl rand -hex 32` pour en générer une, à garder hors de la base, cohérent avec `encryption_key_id... référence la clé KMS/HSM, pas la clé elle-même` (`docs/architecture/data-architecture.md` §3). `KMS_KEY_HEX` reste optionnel quand `DATABASE_URL` n'est pas défini (mémoire, tests). Testé dans `crypto_test.go` (deux instances construites avec la même clé hex peuvent déchiffrer l'une ce que l'autre a scellé ; deux instances aléatoires ne le peuvent pas) et dans `test/integration/postgres_flow_test.go` (`TestPasswordVaultMain_RefusesToStartWithDatabaseURLButNoKMSKeyHex`, qui n'a pas besoin d'une vraie base — le refus intervient avant toute tentative de connexion).

2. **Le numéro de version suivant était calculé après la supersession, pas avant.** `VaultService` calculait le prochain numéro de version (`storeNewVersion`, désormais `storeVersion`) en relisant `CurrentVersion` **après** que `Rotate` avait déjà appelé `SupersedeCurrent` — qui efface `superseded_at` sur toute ligne existante. Résultat : la relecture ne trouvait plus jamais rien, et le numéro de version retombait systématiquement à 1, à **chaque** rotation, pas seulement la première. `InMemoryStore.AddVersion` se contente d'ajouter à une liste sans vérifier l'unicité — le bug y était invisible. La contrainte `UNIQUE (privileged_account_id, version)` de PostgreSQL, elle, l'a fait échouer net dès la première rotation exercée contre une vraie base (`TestPostgresFlow_AccountSurvivesPasswordVaultProcessRestart`, sous-test "rotation on the restarted process persists too" : `status 403`). Corrigé en déplaçant la lecture du prochain numéro de version **avant** l'appel à `SupersedeCurrent`. `TestRotate_IncrementsVersionNumberEachTime` épingle le comportement correct (versions 1 → 2 → 3 sur deux rotations successives) indépendamment du moteur de stockage, pour que ce bug ne puisse pas revenir silencieusement même si un futur dépôt en mémoire est ajouté.

## PostgreSQL étendu aux trois derniers services à état

Même patron que Password Vault et Authorization, appliqué sans surprise aux trois services à état restants — exactement le bénéfice de la séparation Clean Architecture annoncé depuis le début : zéro changement à `internal/application` pour faire basculer le stockage de chacun.

- **`authentication`** : `postgres_store.go` implémente `domain.UserRepository` (`Create`, `GetByUsername`, `GetByID`) contre la table `users` (`migrations/001_init.sql` — mêmes écarts assumés que partout ailleurs : identifiants `TEXT`, rôles stockés comme `TEXT[]` directement sur la ligne plutôt qu'une table `roles`/`user_roles` séparée, cohérent avec le commentaire déjà présent dans `domain/user.go`). `Create` renvoie les mêmes sentinelles (`ErrUsernameTaken`, `ErrUserNotFound`) que `InMemoryStore` — même package, mêmes variables, pas de duplication.
- **`session-broker`** : `postgres_store.go` implémente `domain.SessionRepository` (`Save`, `Get`) contre la table `sessions`. Seul dépôt de ce projet où `Save` doit être un **UPSERT** (`INSERT ... ON CONFLICT (id) DO UPDATE`) plutôt qu'un `Create` à usage unique : `SessionBrokerService` réutilise réellement `Save` pour mettre à jour la même ligne (`TerminateSession` relit puis réenregistre), pas seulement pour créer. Pas de clé étrangère vers `users`/`privileged_accounts` — en microservices, ces entités vivent dans les bases d'Authentication et de Password Vault, pas dans celle du Session Broker (le schéma partagé de `docs/architecture/data-architecture.md` est une référence, pas ce qu'une vraie base par service peut physiquement respecter).
- **`audit-service`** : `postgres_store.go` implémente le port `Store` de la couche application (`Append`, `Last`, `All`) contre la table `audit_events`, avec une colonne `seq BIGSERIAL` dédiée à l'ordre d'insertion — `ts` seul ne suffit pas à départager deux événements horodatés dans la même microseconde, ce que `seq` garantit sans ambiguïté.

Les trois basculent sur `DATABASE_URL` dans leur `cmd/.../main.go`, avec repli en mémoire, exactement comme Vault et Authorization.

## Trois bugs réels de plus, trouvés en exerçant PostgreSQL pour de vrai — jamais vus avec `InMemoryStore`

Même discipline que les deux bugs déjà documentés plus haut pour le Vault : chacun des trois a son propre test qui l'épingle indépendamment du moteur de stockage.

3. **`pq.Array(nil)` sérialise un rôle `nil` en `NULL`, pas en tableau vide.** `authentication`'s `users.roles` est `NOT NULL DEFAULT '{}'` — un `domain.User` créé avec un `Roles` à `nil` (cas légitime : un compte en attente de sa première attribution de rôle) compilait et passait tous les tests contre `InMemoryStore`, qui n'impose aucune contrainte, puis échouait net au premier `Create` réel contre PostgreSQL (`null value in column "roles" violates not-null constraint`) — découvert par `TestPostgresStore_Create_RejectsDuplicateUsernameWithTheSameSentinelAsInMemoryStore` la toute première fois qu'il a tourné contre une vraie base. Corrigé en normalisant un `Roles` `nil` en tranche vide avant l'`INSERT`. `TestPostgresStore_Create_NilRolesRoundTripAsEmptyNotError` épingle le comportement correct.

4. **Le hash de chaînage de l'audit était calculé sur une précision que PostgreSQL ne peut pas conserver.** `AuditService.EmitEvent` horodatait avec `time.Now().UTC()` — précision nanoseconde — et calculait `Hash` sur cette valeur **avant** tout passage en base. Or la colonne `ts` (`TIMESTAMPTZ`) n'a qu'une précision microseconde : les trois derniers chiffres de précision nanoseconde sont silencieusement tronqués à l'écriture. `VerifyChain`, qui recalcule le hash de chaque événement à partir de ce qu'il relit, retombait donc systématiquement sur une valeur différente de celle stockée — **chaque** événement passé par une vraie base se voyait signalé comme falsifié, alors que rien n'avait été altéré. Totalement invisible avec `InMemoryStore`, qui ne tronque jamais rien. Découvert par `TestPostgresFlow_EventChainSurvivesAuditServiceProcessRestart` (`verify-chain: status 409`) la toute première fois qu'un événement a réellement fait l'aller-retour par PostgreSQL. Corrigé en tronquant l'horodatage à la précision microseconde **avant** de calculer le hash, dans `EmitEvent` lui-même — ainsi la valeur hachée est, par construction, identique à ce que n'importe quel moteur de stockage peut fidèlement restituer. `TestEmitEvent_TimestampIsTruncatedToMicrosecondPrecision` épingle le comportement, indépendamment du moteur de stockage.

**Par construction, les mêmes classes de bugs qu'avant** : un invariant qui tient dans `InMemoryStore` (aucune contrainte `NOT NULL`, aucune troncature de précision) mais pas contre un vrai moteur. Aucun des cinq bugs trouvés dans ce projet (les deux du Vault, plus ces trois-ci) n'a été vu par une relecture de code ni par les tests unitaires habituels — seule l'exécution réelle contre PostgreSQL, notamment à travers un redémarrage de processus, les a fait apparaître.

## Clé de signature des tokens, stabilisée pour la même raison que la clé KMS

`authentication` avait le même défaut de conception que `LocalKMS` avant son correctif, repéré cette fois par relecture plutôt que par un test qui échoue : `GenerateSigningKey()` tirait une clé HMAC-SHA256 aléatoire à chaque démarrage de processus, ce qui aurait invalidé silencieusement tous les tokens actifs au moindre redémarrage une fois `DATABASE_URL` défini (les utilisateurs survivant au redémarrage, mais plus leurs sessions). Corrigé *avant* que PostgreSQL ne l'expose en pratique, par analogie directe avec `NewLocalKMSFromHexKey` : `SigningKeyFromHex(hexKey string)` décode/valide une clé de 32 octets fournie en hexadécimal, et `cmd/authentication/main.go` refuse de démarrer si `DATABASE_URL` est défini sans `TOKEN_SIGNING_KEY_HEX` — même discipline fail-closed, même commande `openssl rand -hex 32` pour en générer une. Testé dans `token_test.go` (même patron que `crypto_test.go` : deux instances construites avec la même clé hex vérifient les tokens l'une de l'autre ; deux instances aléatoires ne le peuvent pas) et prouvé inter-processus dans `TestPostgresFlow_UserAndSigningKeySurviveAuthenticationProcessRestart` (un token émis par le premier processus se vérifie toujours contre le second, redémarré, avec la même clé).

## Jeton HMAC maison remplacé par un vrai JWT

`github.com/golang-jwt/jwt/v5` est hébergé directement sur GitHub (contrairement à `golang.org/x/*`, dont le domaine vanity est hors allowlist réseau — voir plus haut), donc `go get` passe sans détour sous `GOPROXY=direct` dans ce sandbox. `infrastructure/token.go` (`services/access/authentication`) a basculé de l'encodage maison (payload base64 + `.` + signature HMAC base64, documenté comme un intérimaire dès l'origine) à un vrai jeton RFC 7519 à trois segments, signé HS256.

Le point intéressant n'est pas la bibliothèque elle-même mais ce que ce changement n'a **pas** touché : `application.TokenIssuer` (le port) n'a jamais mentionné d'encodage, précisément pour que ce remplacement reste contenu à `internal/infrastructure/token.go` — confirmé en pratique, zéro ligne changée dans `internal/application` ou au-dessus. La Gateway, qui ne fait jamais que relayer le jeton à `POST /auth/v1/verify`, n'a pas eu à changer non plus.

Trois décisions de sécurité/compatibilité à noter :

- **Alg confusion (RFC 8725 §3.1/§3.2), défense en profondeur.** `Verify` épingle HS256 à deux endroits indépendants : `jwt.WithValidMethods(["HS256"])` au niveau du parseur, et une vérification du type concret de la méthode à l'intérieur du `keyfunc` lui-même. Chacun des deux rejette seul un jeton `alg: none` ou signé avec un autre algorithme HMAC (HS384/HS512) en utilisant pourtant la bonne clé — testé explicitement par `TestTokenIssuer_VerifyRejectsAlgNoneToken` et `TestTokenIssuer_VerifyRejectsTokenSignedWithDifferentAlgorithm`.
- **`jwt.WithExpirationRequired()`** : un jeton sans `exp` est rejeté d'office plutôt que traité comme « n'expire jamais ». Ce service n'émet jamais un tel jeton ; un jeton qui en manque est forcément forgé ou mal émis.
- **Précision de `exp` réduite à la seconde, par construction.** `NumericDate` (RFC 7519 §2) n'a jamais plus qu'une précision seconde dans l'écosystème JWT ; `jwt.NewNumericDate` tronque silencieusement sinon. Plutôt que de laisser cette troncature se produire sans le dire, elle est actée explicitement dans `Issue` — même discipline que la troncature microseconde du chaînage d'audit plus haut, mais appliquée un cran plus tôt puisqu'ici la frontière à perte, c'est l'encodage du jeton lui-même, pas une base de données en dessous. `TestTokenIssuer_IssueThenVerifyRoundTrips` compare désormais contre `expiresAt.Truncate(time.Second)`, pas une assertion affaiblie mais la bonne attente : aucun appelant, même avant ce changement, ne pouvait observer `exp` nulle part ailleurs qu'en test (la Gateway ne reçoit jamais que `expiresIn` en secondes).

Trois nouveaux tests dans `token_test.go` (en plus de ceux déjà là, intacts) : la forme à trois segments du jeton émis, et les deux rejets alg confusion ci-dessus. `make build`/`vet`/`test`/`test-postgres`/`test-integration` : tous verts, y compris `TestGatewayFlow_LoginThroughRealSSHConnection_AcrossSevenRealProcesses` (le jeton réel transite par une vraie connexion SSH de bout en bout) et `TestPostgresFlow_UserAndSigningKeySurviveAuthenticationProcessRestart` (le jeton survit, inchangé dans son format, à un redémarrage de processus).

## `Username` formalisé dans le modèle de données et le contrat proto — l'écart documenté plus haut est refermé

Rattrape l'« Écart de modèle de données découvert en implémentant le codec SSH » documenté en tout début de ce fichier. En relisant le code pour le combler, il s'avère que la moitié du travail était déjà faite sans que ce fichier n'ait été mis à jour en conséquence : `privileged_accounts.username` existe déjà dans la vraie migration (`services/vault/password-vault/migrations/001_init.sql`) et dans `domain.PrivilegedAccount`, avec un commentaire de doc qui le dit explicitement (« added here directly rather than worked around again »), et `target_user` circule déjà, en vrai, de bout en bout — Session Broker → `ProxyClient.EstablishSession` → `ssh-proxy`'s `EstablishSessionRequest.TargetUser` → la connexion SSH réelle vers la cible. Rien de tout ça n'était un écart de comportement : uniquement un écart entre le code qui tourne et les documents qui le décrivent.

Ce qui restait donc réellement à faire — et qui vient de l'être — c'est seulement de mettre les contrats à jour pour qu'ils cessent de mentir sur ce que le système fait déjà :

- `proto/proxy/v1/proxy_control.proto` : `EstablishSessionRequest` gagne `string target_user = 6`.
- `docs/api/grpc/README.md` : même ajout dans l'extrait proto reproduit au §4, plus le diagramme de séquence du §9 (`EstablishSession(session_id, target_host, target_user, scope_token)`).
- `docs/architecture/data-architecture.md` : `username` ajouté à la fois dans le diagramme entité-relation (§2) et dans le `CREATE TABLE privileged_accounts` (§3), pour matcher la vraie migration.

**Ce qui n'a volontairement pas été touché, et pourquoi** : la formulation d'origine de cet item de roadmap mentionnait aussi `proto/vault/v1/vault.proto`. En le relisant, `AuthorizeScopeRequest`/`FetchCredentialResponse` ne portent et ne doivent jamais porter de métadonnée de compte (ADR-0003 : ces deux RPC n'échangent qu'un jeton de scope ou un secret, jamais autre chose) — y ajouter `username` violerait l'invariant même que ce proto existe pour faire respecter. Le vrai répondant, `EstablishSessionRequest`, était dans `proxy_control.proto`, pas `vault.proto` ; la mention de `vault.proto` dans la roadmap d'origine était donc inexacte, pas seulement incomplète.

**Écart différent, pré-existant, non refermé ici** : la surface d'administration du Vault (onboard/get/rotate un compte) n'avait aucune représentation formelle dans `proto/`. Correction : l'affirmation initiale de cette même entrée, selon laquelle `docs/api/rest/openapi.yaml` n'en avait pas non plus, était fausse — une recherche trop superficielle à l'époque (`grep -i username` sans chercher les chemins REST eux-mêmes). `/vault/accounts`, `/vault/accounts/{accountId}` et `.../rotate` y sont bel et bien spécifiés en OpenAPI 3.1 depuis le début (§2), avec les schémas `PrivilegedAccountInput`/`PrivilegedAccount`. Voir la section suivante pour ce que ça change.

Aucun code Go n'a changé : ce n'était pas nécessaire, le comportement réel était déjà correct. `make build`/`vet`/`test`/`test-postgres`/`test-integration` restent verts sans modification de leur côté.

## Surface d'admin Vault : `VaultAccountAdmin` ajouté au proto, et deux vrais écarts corrigés dans l'OpenAPI existant

Corrige l'affirmation de la section précédente, découverte fausse en y retournant pour la traiter. `docs/api/rest/openapi.yaml` documentait déjà `/vault/accounts` (GET liste, POST onboard), `/vault/accounts/{accountId}` (GET, DELETE) et `.../rotate` (POST), avec des schémas `PrivilegedAccountInput`/`PrivilegedAccount` — juste pas vus la première fois faute d'avoir cherché les chemins eux-mêmes plutôt que le seul mot « username ». Deux vrais écarts s'y trouvaient néanmoins, indépendants de ceux déjà traités :

- `PrivilegedAccountInput` n'avait pas `username` — même nature que les écarts proto/`docs/architecture/data-architecture.md` refermés plus haut, juste localisé dans le troisième contrat (OpenAPI) plutôt que les deux premiers. Ajouté, et rendu `required` au même titre que `name`/`targetHost`/`protocol` (même traitement `NOT NULL` que ces trois dans la vraie migration).
- `rotationPolicy` n'énumérait que `[manual, post_use]`, alors que `domain.RotationPolicy` (et le `CHECK` de `docs/architecture/data-architecture.md` §3) en acceptent trois : `scheduled` manquait. `scheduled` est une valeur de premier rang dès aujourd'hui au niveau stockage (aucun `CHECK` ne la distingue des deux autres dans la vraie migration) même si rien ne l'exploite encore activement (le Scheduler qui le ferait est hors périmètre MVP, `docs/roadmap.md`) — son absence de l'énumération publique avait toutes les apparences d'un oubli, pas d'un choix.

Et, comme pour `target_user` plus haut, le contrat gRPC qui manquait réellement a été ajouté : `VaultAccountAdmin` (`proto/vault/v1/vault.proto`, miroir dans `docs/api/grpc/README.md` §5 et §10), avec `OnboardAccount`/`GetAccount`/`RotateSecret` — les trois seules opérations que `password-vault/internal/interfaces/http.go` implémente réellement. `PrivilegedAccount` y porte des métadonnées (`username` compris) sans violer ADR-0003 : ce service est explicitement hors du chemin critique scope-puis-secret que l'ADR protège, et aucun de ses trois RPC ne renvoie de secret.

**Ce qui n'a volontairement pas été ajouté, et pourquoi** : `docs/api/rest/openapi.yaml` documente aussi `GET /vault/accounts` (liste paginée) et `DELETE /vault/accounts/{id}`, et donne à `POST .../rotate` un `requestBody` vide — alors que l'implémentation réelle n'a ni liste, ni suppression, et que son `rotateRequest` accepte en réalité un `newSecret` optionnel non documenté. Écart réel, mais différent en nature des précédents (une opération entière à construire, pas un champ à ajouter à un contrat existant) et non introduit par cet incrément — noté ci-dessous plutôt que traité à la volée.

Aucun code Go n'a changé ici non plus. `make build`/`vet`/`test`/`test-postgres`/`test-integration` restent verts.

## `GET /vault/accounts` (liste) et `DELETE /vault/accounts/{id}` implémentés — l'écart documenté juste au-dessus est refermé

Les deux opérations que `docs/api/rest/openapi.yaml` documente depuis le tout début du projet mais que `password-vault` n'a jamais réalisées. Suppression logique (soft delete), pas un `DELETE` SQL : `domain.PrivilegedAccount.DisabledAt` et la colonne `disabled_at TIMESTAMPTZ` existaient déjà (lues par `PostgresStore.Get`) mais n'étaient écrites nulle part — `grep -rn "DisabledAt\|disabled_at"` le confirme avant cet incrément. Une suppression physique aurait `CASCADE` dans `vault_secrets` (`migrations/001_init.sql`), détruisant l'historique de versions de secrets qu'un PAM existe justement pour préserver à des fins d'audit.

Trois décisions de sécurité découlent directement de ce choix, pas ajoutées après coup :

- **`GetAccount` renvoie `domain.ErrNotFound` pour un compte désactivé**, exactement comme pour un compte inconnu. C'est ce qui ferme réellement la porte à de nouvelles sessions sans toucher au code du Session Broker : `AccountLookupHTTPClient.GetAccount` (session-broker) appelle ce même `GET /vault/v1/accounts/{id}` que la vue détail de l'admin UI — confirmé en lisant `services/access/session-broker/internal/infrastructure/account_client.go` et le port `AccountLookup` dans `session_broker_service.go`.
- **`AuthorizeScope` vérifie `DisabledAt` lui-même**, indépendamment de `GetAccount` — défense en profondeur délibérée : une requête qui atteindrait ce point en contournant la résolution de compte (contournement du Gateway/Session Broker, ou future route qui oublierait l'appel à `GetAccount`) doit quand même être rejetée. Les deux chemins sont testés séparément (`TestDisableAccount_GetAccountThenReturns404`, `TestDisableAccount_BlocksAuthorizeScope`).
- **`ListAccounts` est RBAC-gated** (`vault:account-admin:*`, action `vault:account:list`) — contrairement à `GetAccount`, qui n'a jamais été protégé par RBAC (écart préexistant, non traité ici : voir plus haut « jamais vu jusqu'ici » dans ce fichier). Un listage expose plus d'informations d'un coup qu'une consultation ciblée ; ne pas étendre la protection à `GetAccount` dans ce même incrément est un choix de périmètre, pas un oubli — noté explicitement pour ne pas être perdu.

**Transport de `actorRoles` en query string, pas en JSON body**, pour ces deux routes seulement : `GET` et `DELETE` ne portent conventionnellement pas de corps, contrairement à `onboard-account`/`rotate` (POST). Le motif est appliqué identiquement aux deux couches qui en avaient besoin — `password-vault/internal/interfaces/http.go` (`splitCommaList` sur `?actorRoles=role1,role2`) et l'API Gateway (`handleVaultAccountsCollection`'s GET branch, `handleVaultAccountItem`'s DELETE branch, toutes deux via `url.Values.Encode()` plutôt qu'une concaténation de chaîne brute, pour rester correct si un nom de rôle contenait un caractère à encoder).

`net/http`'s `ServeMux` distingue un chemin exact (`/vault/v1/accounts`) d'un sous-arbre (`/vault/v1/accounts/`, slash final) — déjà exploité côté Gateway pour `handleVaultAccountsCollection`/`handleVaultAccountItem` ; le même motif, déjà établi, est répliqué côté `password-vault` lui-même (`handleListAccounts` sur le chemin exact, `handleAccountItem` — ex-`handleGetAccount`, renommé pour refléter qu'il gère maintenant GET et DELETE — sur le sous-arbre).

`docs/api/rest/openapi.yaml` : `PrivilegedAccount` gagne `disabledAt` (absent tant que le compte est actif). **Écart de périmètre non traité ici, noté pour rester honnête** : la réponse JSON réelle de `password-vault` (`accountResponse` dans `interfaces/http.go`) n'a jamais exposé `rotationPolicy`/`lastRotatedAt`/`createdAt` alors que `PrivilegedAccount` les documente depuis le début — préexistant à cet incrément, pas élargi par lui (discipline de périmètre : cet incrément ferme l'écart liste/suppression, pas un audit complet du contrat de réponse).

Couverture : 7 tests dans `internal/application` (RBAC liste/désactivation, exclusion des comptes désactivés, pagination `page`/`pageSize` bornée à `[1,100]` par `ListAccounts` lui-même — `docs/api/rest/openapi.yaml` — pas par l'appelant, blocage d'`AuthorizeScope`), 2 tests PostgreSQL réels (`List`/`Disable`, gated `TEST_DATABASE_URL`), 2 tests HTTP côté Gateway (injection `actorRoles` en query string, relai des paramètres `page`/`pageSize`), et 4 sous-tests ajoutés au scénario d'intégration `admin_routes_test.go` qui tournent sur quatre vrais processus séparés — Authentication, Authorization, Password Vault, API Gateway — prouvant la chaîne complète : onboard → apparaît dans la liste → désactivé → disparaît de la liste → 404 sur `GET` → `AuthorizeScope` refusé → re-désactiver un compte déjà désactivé est lui-même un 404 (pas une erreur silencieuse). `make build`/`vet`/`test`/`test-postgres`/`test-integration` restent verts.

## `rotate` clarifié dans `docs/api/rest/openapi.yaml`, `rotationPolicy`/`lastRotatedAt`/`createdAt` exposés — et un troisième bug du même type que `disabled_at` trouvé en le faisant

Referme les deux points laissés ouverts juste au-dessus.

**`newSecret` : pas ajouté au `requestBody` public, et c'est délibéré.** En relisant le code avant d'écrire la doc, `handleVaultAccountItem` (API Gateway) ne relaie **jamais** un secret fourni par le client vers `/vault/v1/rotate` — commentaire déjà présent dans ce fichier : « un opérateur ne doit jamais inventer la valeur ». Documenter `newSecret` dans le `requestBody` public de `docs/api/rest/openapi.yaml` aurait donc décrit un comportement que le système ne fournit pas à cette frontière-là — un contrat inexact, pas juste incomplet. `docs/api/rest/openapi.yaml` reçoit à la place une `description` explicite sur `POST /vault/accounts/{id}/rotate` : aucun corps n'est accepté, et pourquoi (choix de sécurité de la Gateway, pas un oubli), avec un renvoi vers le vrai porteur de ce champ — le contrat interne `VaultAccountAdmin.RotateSecret` (`proto/vault/v1/vault.proto`, déjà mirroré fidèlement dans `docs/api/grpc/README.md` §5 depuis l'incrément précédent, vérifié avant d'écrire quoi que ce soit).

**`rotationPolicy`/`lastRotatedAt`/`createdAt` exposés** dans `accountResponse` (`password-vault/internal/interfaces/http.go`), via un nouveau `toAccountResponse` partagé par `handleAccountItem` (GET) et `handleListAccounts` — jusqu'ici dupliqué entre les deux, c'est exactement comme ça que `disabled_at` avait pu être oublié une fois dans l'un des deux endroits par le passé.

**Troisième occurrence du même bug que `disabled_at`, trouvée en essayant d'exposer `lastRotatedAt` honnêtement** : la colonne `last_rotated_at` existe dans la DDL depuis le début et `PostgresStore.Get`/`List` l'ont toujours lue — mais rien ne l'écrivait nulle part. `Rotate` (`application.VaultService`) créait de nouvelles versions de secret sans jamais toucher la ligne du compte lui-même. Exposer le champ tel quel aurait donc produit une réponse JSON structurellement toujours vide — pas un simple écart de doc comme les deux précédents, mais une régression silencieuse qu'ajouter `lastRotatedAt,omitempty` sans rien d'autre aurait rendue invisible (toujours absent, jamais une erreur). Corrigé par une nouvelle méthode `AccountRepository.MarkRotated` (même forme que `Disable` : idempotente, l'existence du compte est vérifiée par l'appelant), appelée par `Rotate` seulement après que la nouvelle version de secret a été stockée avec succès — pour qu'une rotation en échec ne puisse jamais prétendre avoir eu lieu.

**Observation faite en touchant `Rotate`** : `Rotate` ne vérifiait pas `DisabledAt` avant d'agir, contrairement à `GetAccount`/`AuthorizeScope` — traitée juste après, voir la section suivante.

Tests : 2 nouveaux dans `internal/application` (`LastRotatedAt` reste `nil` tant qu'aucune rotation n'a eu lieu, puis se peuple et ne recule jamais sur une deuxième rotation), 1 PostgreSQL réel (`MarkRotated`, gated `TEST_DATABASE_URL`), et les deux sous-tests existants d'`admin_routes_test.go` sur `/vault/accounts/{id}` étendus (métadonnées complètes avant rotation, `lastRotatedAt` apparaît après une vraie rotation routée par la Gateway). `make build/vet/test/test-postgres/test-integration` restent verts.

## `Rotate` refuse enfin un compte désactivé — dernier point de la série « désactivé = comme s'il n'existait pas »

Observation laissée ouverte dans la section précédente, maintenant traitée. Avant ce correctif, `Rotate` appelait `accounts.Get` et ignorait `DisabledAt` : faire tourner une rotation sur un compte désactivé était accepté (202), créait une nouvelle version de secret **et** posait `LastRotatedAt` — sur une ligne que `GetAccount`, `ListAccounts` et `AuthorizeScope` traitent tous, depuis l'incrément liste/suppression, comme supprimée. Rien ne fuyait (`AuthorizeScope` refusait de toute façon d'émettre un scope sur ce compte) mais la ligne continuait de changer *après* sa « suppression », ce qui est exactement ce qu'un journal d'audit ne devrait pas avoir à expliquer.

Même motif qu'`AuthorizeScope` : `Rotate` vérifie `DisabledAt` lui-même plutôt que de passer par `GetAccount`, pour ne pas dépendre du comportement d'une autre méthode pour rester correct. Les quatre opérations du Vault qui touchent un compte (`GetAccount`, `AuthorizeScope`, `DisableAccount`, `Rotate`) appliquent maintenant toutes la même règle.

Tests : `TestDisableAccount_BlocksRotate` (refus `ErrNotFound`, la version de secret reste à 1, `LastRotatedAt` reste `nil` — c'est l'absence de trace qui est vérifiée, pas seulement le refus) et un sous-test d'intégration sur quatre vrais processus (rotation d'un compte désactivé via la Gateway : refusée, pas 202). `make build/vet/test/test-postgres/test-integration` verts.

## `rotate` répond 404 pour un compte introuvable ou désactivé — le dernier code de statut qui mentait

Point laissé en suspens à la fin de la section précédente, tranché sur demande : `handleRotate` répondait 403 à toute erreur, y compris « compte introuvable ou désactivé », alors que `DELETE` distinguait déjà 404 de 403. Un opérateur autorisé qui se trompait d'identifiant apprenait qu'il était « interdit » plutôt que que le compte n'existait pas.

`rotate` et `DELETE` passent maintenant par un seul `adminErrorStatus` : `domain.ErrNotFound` → 404, tout le reste (refus RBAC, Authorization injoignable donc fail-closed) → 403, comme avant. `DELETE` comparait l'erreur avec `==` ; `errors.Is` le remplace, pour que l'ajout d'un enrobage d'erreur plus tard ne casse pas silencieusement le 404.

**Ce que ce changement ne doit pas permettre, et pourquoi il ne le permet pas** : distinguer 403 de 404 pourrait servir à sonder quels comptes existent. `VaultService` vérifie l'accès (RBAC) *avant* l'existence, donc un appelant non autorisé reçoit 403 que le compte existe ou non. Un sous-test d'intégration le fige explicitement (rotation refusée en 403, pas 404, avant toute politique d'admin — sur un compte qui n'existe pas encore) ; sans lui, un réordonnancement futur de ces deux vérifications ouvrirait cette fuite sans qu'aucun test ne bouge.

Un compte désactivé reste indiscernable d'un compte inconnu (404 dans les deux cas), cohérent avec `GetAccount`. `docs/api/rest/openapi.yaml` documente maintenant 403 et 404 sur `rotate` et `DELETE /vault/accounts/{id}`, avec cet ordre.

Tests : 1 sous-test ajouté (403 avant 404), 1 resserré (désactivé : 404 exact, plus un simple « pas 202 »), 1 ajouté (compte inconnu : 404), tous sur quatre vrais processus. Aucune fonction de test top-level ajoutée : les comptes restent 134 unitaires / 10 d'intégration.

## Le Recording Tap ne voyait aucune commande d'une vraie session interactive — et ne protégeait pas les mots de passe saisis

Avant de bâtir le Command Recorder (critère de sortie MVP : « le replay texte retrouve chaque commande exécutée »), j'ai vérifié que ce qui l'alimenterait capture bien les commandes. Ce n'était pas le cas.

**Le bug.** `RecordingTap` ne coupait les lignes que sur `\n`. Or un client SSH avec PTY envoie `\r` à la touche Entrée. Les tests existants (`proxycore` et le test de bout en bout du proxy) passaient parce qu'ils envoient `\n` à la main, comme un `printf` — jamais comme un terminal. Reproduit par un test qui échouait avant la correction : `whoami\r` donnait zéro entrée. En usage réel, rien n'aurait été enregistré.

**Ce que le tap fait maintenant**, comme un éditeur de ligne de terminal : `\r`, `\n` et `\r\n` terminent une ligne (un `\r\n` ne compte qu'une fois, même coupé entre deux écritures) ; retour arrière/DEL retire un caractère entier (UTF-8 compris) ; Ctrl-C et Ctrl-U abandonnent la ligne, Ctrl-W retire le dernier mot ; les séquences d'échappement (flèches, marqueurs de collage) et les autres octets de contrôle (Tab…) sont écartés, y compris quand une séquence est coupée entre deux écritures ; une ligne est tronquée à 8 Kio (un flux binaire sans terminateur ne fait plus grossir le tampon). `Record` est appelé hors du verrou : un enregistreur lent ne bloque plus l'observateur de sortie, donc l'autre moitié du relais.

**Mots de passe saisis à un prompt.** Une fois les commandes réellement capturées, un `sudo` aurait stocké le mot de passe en clair dans l'enregistrement. Le tap observe maintenant la sortie de la cible (`Codec.OutputObserver`, branché sur `RecordingTap.Output()`) : quand la ligne de sortie en cours ressemble à un prompt `password`/`passphrase`/`passcode`/`verification code`/`PIN`, la ligne saisie ensuite est enregistrée comme `[redacted: input at a secret prompt]` (`proxycore.RedactedSecretInput`) au lieu de son contenu. Un nouveau retour à la ligne en sortie, ou Ctrl-C, rend le prompt caduc : un prompt resté sans réponse n'avale pas une commande ultérieure.

**Pourquoi un marqueur plutôt que de ne rien enregistrer.** Le texte du prompt vient de la cible, que l'opérateur contrôle : un initié peut afficher un faux prompt (`printf 'Password: '`) pour faire masquer UNE commande suivante. Avec un marqueur, la tentative reste visible dans le replay, juste après la commande qui a affiché le prompt ; en n'enregistrant rien, elle serait invisible.

**Limites assumées, pas corrigées ici.**
- La capture se fait au clavier, pas dans le shell : une commande rappelée de l'historique (↑, Ctrl-R), complétée par Tab ou modifiée après un déplacement du curseur est enregistrée telle que **saisie**, pas telle qu'exécutée. Combler l'écart demande une reconstruction côté cible ou côté sortie.
- La détection de prompt est une heuristique sur du texte : un prompt dans une autre langue, ou sans mot-clé reconnu, laisse passer le secret en clair.

`SSHServer` obtient son tap de `Listener.Recording` (au départ un `Recorder` injecté ; remplacé par la politique d'enregistrement, voir « Enregistrer ou refuser » plus bas), ce qui permet de tester l'enregistrement à travers la vraie pile SSH : `TestSSHProxy_InteractiveCommandsAreRecordedAndSecretPromptInputIsRedacted` joue un vrai `sudo` (prompt sans saut de ligne, saisie non répétée) et vérifie que le mot de passe n'apparaît nulle part.

Tests : `proxycore` passe de 9 à 29 (20 nouveaux), `sshcodec` de 2 à 3 ; 155 tests unitaires à ce stade (180 après le Command Recorder, 181 après la correction de pagination du Vault, 193 après le chiffrement au repos). Stabilité vérifiée sous le détecteur de course : 40 exécutions du test de bout en bout, 20 de `proxycore`.

## Command Recorder : le replay texte d'une session existe enfin (critère de sortie MVP)

La feuille de route (`docs/roadmap.md` §2) exige que « le replay texte d'une session retrouve chaque commande exécutée, horodatée ». Il n'y avait ni service d'enregistrement ni table `session_command_entries` côté code : le proxy se contentait de journaliser les commandes sur sa sortie standard (`StdoutRecorder`). Cet incrément comble l'écart, après la correction du Recording Tap décrite juste au-dessus (sans elle, rien n'aurait été capturé en session interactive).

**Le service** — `services/recording-audit/command-recorder`, port 8087, Clean Architecture comme les autres. Contrat interne `POST /recorder/v1/command-entries` (lot d'entrées `session_id`/`ts`/`command`, réponse `entries_received` : la forme de `SessionRecording.StreamCommandEntries` et de `StreamAck`) et `GET /recorder/v1/sessions/{id}/commands`. Public : `GET /sessions/{id}/recording` (`docs/api/rest/openapi.yaml`, déjà documenté), routé par la Gateway — qui ne transmet que `page`/`pageSize` du client et y accole les rôles du jeton **vérifié**, jamais ceux que le client enverrait.

**Décisions, et pourquoi**
- **Ajout seul.** `domain.CommandRepository` n'a ni mise à jour ni suppression, et le service n'expose aucun endpoint qui en fasse : un enregistrement est une preuve.
- **Pas de FK vers `sessions`** (même raison que le Session Broker : une base par service ne peut pas poser de clé étrangère inter-services). Effet voulu : supprimer une session ne détruit plus son enregistrement, contrairement au `ON DELETE CASCADE` du DDL de référence (`docs/architecture/data-architecture.md`).
- **Lecture : RBAC d'abord**, action `recording:session:read` sur `recording:session:{id}`, fermé par défaut si Authorization est injoignable. Le refus est identique que la session existe ou non, et une session sans entrée donne un enregistrement **vide en 200**, pas un 404 : l'API ne permet pas de sonder quels identifiants de session existent. Un test d'intégration le fige.
- **Lot tout ou rien.** Une entrée invalide (session vide, horodatage absent, commande vide) refuse le lot entier en 400, et l'insertion PostgreSQL est transactionnelle — vérifié en provoquant un échec réel au milieu d'un lot.
- **Normaliser plutôt que perdre.** Octets UTF-8 invalides remplacés, octets NUL retirés, commande trop longue tronquée à 8 Kio sur une frontière de caractère. À l'origine, PostgreSQL `TEXT` refusait NUL et l'UTF-8 invalide et un refus aurait fait perdre tout le lot ; depuis le chiffrement (voir plus bas) la commande est stockée en `BYTEA`, qui accepte tout — la normalisation reste utile pour que le replay ne contienne jamais d'octet qui casse les outils en aval, mais ce n'est plus elle qui protège le lot.
- **Un seul contrat de test, deux magasins.** `runRepositoryContract` tourne sur le magasin mémoire en permanence et sur PostgreSQL quand `TEST_DATABASE_URL` est défini : le magasin de test ne peut plus dériver du vrai en silence.

**Côté proxy** — `infrastructure.AsyncRecorder` : `Record` ne fait qu'enfiler (jamais d'attente réseau, car il est appelé depuis le relais d'une session vivante) ; un unique worker envoie par lots, dans l'ordre, avec trois tentatives. Si le recorder reste indisponible et que la file (1024) se remplit, les entrées sont **perdues, comptées et journalisées** (`RECORDING GAP`) — c'était le comportement du tap, qui n'est **plus** celui par défaut : depuis ADR-0008, `AsyncRecorder` n'est utilisé que sous `RECORDING_POLICY=best-effort` (voir « Enregistrer ou refuser »). À l'arrêt (SIGTERM/SIGINT), la file est vidée avant de sortir (5 s max) pour ne pas perdre les dernières commandes des sessions en cours. En `best-effort`, sans `RECORDER_URL`, le proxy retombe sur `StdoutRecorder` et le journalise au démarrage : *rien n'est enregistré pour replay* ; en `required` (défaut), il refuse de démarrer.

**Preuves.** `recording_flow_test.go` : **huit processus réels** (Authentication, Authorization, Session Broker, Vault, Audit, ssh-proxy, Command Recorder, Gateway). Un opérateur ouvre une vraie session SSH, tape comme un vrai terminal (Entrée = `\r`, mot de passe `sudo` tapé à un vrai prompt d'une cible qui désactive l'écho) ; un auditeur relit le replay par la Gateway. Vérifié : commandes dans l'ordre pour la bonne session, mot de passe `sudo` absent de la réponse brute, pagination, 403 pour un opérateur sans le rôle (y compris avec un `actorRoles` forgé dans l'URL), 401 sans jeton, vide-pas-404. **Contre-épreuve faite** : en désactivant volontairement le masquage des secrets dans le tap, ce test échoue — il affiche alors `correct-sudo-pw` en clair dans le replay. `TestPostgresFlow_RecordingSurvivesCommandRecorderProcessRestart` prouve la survie à un redémarrage du processus.

**Contrats** — `proto/recording/v1/recording.proto` et `docs/api/grpc/README.md` §6 gagnent `SessionRecordingQuery.GetCommandRecording` (même démarche que `VaultAccountAdmin` : le contrat avant le code) ; `docs/api/rest/openapi.yaml` : `GET /sessions/{id}/recording` gagne `page`/`pageSize`, 403, et `CommandRecording` gagne `page`/`pageSize`/`totalEntries`. Le résumé disait « d'une session terminée » ; le service sert la lecture pendant la session comme après, la description est corrigée en conséquence.

**Une erreur de mon commit précédent, trouvée en revalidant.** Le bloc YAML de `docs/api/rest/openapi.yaml` était **invalide** depuis 392c5ee : deux descriptions en texte brut contenant `: ` (« … rotate : 403 avant 404 »). Je ne l'avais pas fait parser. Corrigé (descriptions entre guillemets) et le bloc complet est maintenant parsé et contrôlé (13 chemins, 15 schémas, réponses 403/404 de rotate et DELETE, 404 ajouté sur `GET /vault/accounts/{id}`, qui n'était documenté qu'en 200).

### Chiffrement au repos des enregistrements

Le cahier des charges demande des sessions « Chiffrées ». Les commandes étaient stockées en `TEXT` dans PostgreSQL : quiconque lisait la base lisait les commandes de tous les opérateurs — y compris, voir limitation 2, des secrets passés en argument.

**Le schéma** (`envelope.go`, `postgres_store.go`, `migrations/001_init.sql`). Chiffrement enveloppe à deux niveaux : une clé de données (DEK) aléatoire de 256 bits **par session**, qui scelle chaque commande en AES-256-GCM (nonce aléatoire préfixé) ; la DEK n'est stockée que chiffrée par la KEK (`session_recording_keys.wrapped_dek`, avec `kek_id` pour une rotation future). Il n'y a plus de colonne `command` : `session_command_entries.command_sealed BYTEA`.
- **Pourquoi une DEK par session** : GCM avec nonces aléatoires de 96 bits n'est sûr que pour un nombre borné de messages par clé ; une clé par session garde chaque clé très loin de cette limite quel que soit le volume cumulé. Et détruire une seule `wrapped_dek` rend un enregistrement définitivement illisible sans toucher aux lignes — la base d'une politique de rétention (non construite).
- **Ce que le chiffrement lie** (AAD GCM) : chaque commande est liée à son `session_id` et à son horodatage (µs), la DEK enveloppée à sa session et à sa KEK. Déplacer une ligne vers une autre session, éditer son `ts` ou y glisser la clé d'une autre session fait **échouer la lecture** (erreur 500 sans contenu), jamais produire un replay différent mais valide. L'AAD de la DEK préfixe la longueur du `kek_id` : mon propre test a trouvé que `("a|b","c")` et `("a","b|c")` produisaient les mêmes octets — corrigé avant tout déploiement, donc sans migration.
- **Horodatages tronqués à la microseconde** dans le service *et* le magasin mémoire : la valeur qui a servi à sceller doit être celle que PostgreSQL rend à la lecture, sinon la lecture échoue — le même piège que le hash d'audit en nanosecondes (voir plus haut).
- **Fail-closed** : avec `DATABASE_URL`, le recorder exige `KMS_KEY_HEX` (64 hex) et refuse de démarrer sinon ou si la clé est mal formée. Contrairement au Vault, **aucun repli sur une clé aléatoire par processus** : ce repli est exactement le bug qui a déjà coûté cher (ce qui est scellé sous une clé aléatoire est illisible après redémarrage).
- **Concurrence** : deux lots pour une session neuve créent la DEK par `INSERT … ON CONFLICT DO NOTHING` puis relecture ; tous scellent sous la clé *stockée*, jamais sous une clé perdante. Un lot qui échoue ne laisse ni ligne ni clé (une seule transaction).
- **Base existante** : au démarrage, `NewPostgresStore` scelle les lignes en clair d'une base antérieure (verrou exclusif, par lots de 500, puis suppression de la colonne `command`). Idempotent ; une seconde instance qui démarre ensuite ne trouve rien à faire. Le verrou exclusif bloque les lectures/écritures pendant la conversion : acceptable une fois, à planifier sur une grosse table.

**Preuves.**
- `store_test.go` (PostgreSQL) : le même contrat que le magasin mémoire, chiffrement dans le chemin ; **SQL brut** montrant qu'aucun octet de commande n'est lisible, que deux commandes identiques donnent des octets différents, qu'il n'y a plus de colonne `command` ; une clé par session ; 8 écritures concurrentes sur une session neuve → une seule clé, huit entrées lisibles ; quatre altérations (octet de chiffré inversé, `ts` modifié, ligne déplacée, clé d'une autre session) → lecture refusée sans fuite ; mauvaise KEK → ne lit ni n'ajoute ; conversion d'une base préexistante dans un schéma isolé (lignes scellées, colonne supprimée, une clé par ancienne session, idempotence).
- `postgres_flow_test.go` : deux processus recorder réels avec la même KEK (un enregistrement écrit par l'un est relu par l'autre après redémarrage) ; SQL brut sans `CorrectHorseBatteryStaple` ni `mysql` ; un recorder démarré avec **une autre clé** répond 500 (sans contenu dans le corps) à la lecture comme à l'écriture, et le bon recorder reste intact ; le refus de démarrer sans clé et avec une clé de mauvaise longueur est testé sur le binaire réel, sans base (`TestCommandRecorderMain_RefusesToStartWithDatabaseURLButNoKMSKeyHex`).
- **Contre-épreuves** : AAD de l'horodatage neutralisé → le test d'altération de `ts` échoue ; AAD de la session neutralisé → le test unitaire de liaison échoue ; AAD de la DEK sans session ou sans préfixe de longueur → `TestDEKAAD_IsBoundToSessionAndKEK` échoue ; chiffrement neutralisé (texte clair stocké) → le contrat PostgreSQL entier échoue. Deux de mes premières mutations ne prouvaient rien (l'une ne compilait pas, le motif `sed` de l'autre ne correspondait à rien et le test « passait ») : je les ai refaites jusqu'à les voir échouer. Détecteur de course : 3 passes propres.
- Un constat que le test d'altération rend visible : « ligne déplacée » et « clé échangée » sont aussi arrêtés par la séparation des DEK, pas seulement par l'AAD — deux protections indépendantes, donc ce test seul ne prouverait pas l'AAD de session ; c'est le test unitaire de liaison qui le fait.

**Ce que ce chiffrement ne fait PAS.**
- **La KEK est locale** (`LocalKEK`, `KMS_KEY_HEX`), pas un KMS/HSM : même statut que `LocalKMS` du Vault. Quiconque a la base *et* cette variable d'environnement lit tout. `KeyWrapper` est la couture où un vrai client remplace `LocalKEK`. Avec un vrai KMS, chaque lot/lecture coûtera un appel de déchiffrement de DEK (aujourd'hui local, donc négligeable) : à mesurer à ce moment-là. Pas d'outil de rotation de KEK (`kek_id` est stocké, rien ne re-chiffre les DEK).
- **Pas d'intégrité de la suite.** Chaque ligne est authentifiée seule ; un attaquant de la base peut **supprimer** des lignes ou les **réordonner** sans qu'on le détecte. L'audit a un chaînage par hash, pas les enregistrements.
- **Pas de recherche sur le chiffré.** Le cahier des charges veut une recherche par commande / plein texte : l'indexer (OpenSearch) demandera de déchiffrer puis d'indexer avec sa propre protection, ou un index aveugle — à décider, pas à découvrir.
- **Le transport est en mTLS par défaut depuis ADR-0010** (proxy → recorder → Authorization : TLS 1.3, certificats des deux côtés ; en clair seulement avec `INTERNAL_TLS=disabled`, développement), et le magasin **mémoire** (développement) ne chiffre rien.
- **Constat au passage, hors périmètre de ce commit :** le README et `docs/security/secrets-management.md` parlent de « chiffrement enveloppe » pour le Vault, mais `LocalKMS` scelle les secrets **directement** sous la KEK (un seul niveau) ; seul le Command Recorder a aujourd'hui une vraie DEK par objet. Je n'ai pas modifié le Vault ; soit on corrige le vocabulaire, soit on lui donne le même schéma.

### Ce que ce service ne fait PAS — à décider, pas à découvrir

1. **Le chiffrement au repos existe, mais il est partiel** (voir la section précédente) : KEK locale et non un vrai KMS, lignes non chaînées entre elles (suppression/réordonnancement par un attaquant de la base non détectés), pas de recherche possible sur le chiffré, rétention par destruction de clé non construite. (Le transport proxy → recorder est protégé depuis ADR-0010, voir ci-dessous.)
2. **Un secret peut rester dans le texte d'une commande.** Le masquage ne couvre que la saisie à un prompt (`sudo`, `su`, `ssh`…). Un secret passé en argument (`mysql -pXXXX`, `curl -H 'Authorization: …'`, `export TOKEN=…`) est enregistré tel quel. Le replay est donc une donnée sensible, et `recording:session:read` une permission privilégiée à n'accorder qu'à des auditeurs.
3. **~~L'écriture n'est pas authentifiée.~~ Refermé par ADR-0010** : `POST /recorder/v1/command-entries` n'accepte plus que l'identité `ssh-proxy` (certificat), et la lecture que `api-gateway`. Prouvé sur huit processus : un Broker ou l'outillage opérateur qui poste une entrée forgée reçoit 403 à la porte, et le replay ne contient rien de forgé. Reste vrai en `INTERNAL_TLS=disabled`.
4. **Enregistrer ou refuser ? — tranché : refuser** (ADR-0008, section suivante). Le « break-glass » (accès d'urgence, borné et audité) pour le jour où le recorder est indisponible et qu'un accès est vital a été décidé ensuite : ADR-0009, section « Break-glass » plus bas. Il est désactivé par défaut ; sans lui, personne n'accède aux cibles via le bastion pendant la panne.
5. **La lecture d'un replay n'est pas elle-même auditée** (pas d'événement `recording.read` vers l'Audit Service), et n'est contrôlée que par rôle — pas par propriété de la session.
6. **Capture au clavier, pas dans le shell** (voir la section du tap) : historique, complétion et déplacement du curseur ne sont pas reconstitués.

## `GET /vault/accounts` rapportait la page demandée, pas la page servie

Défaut de ma propre liste des comptes (ab64541), repéré en écrivant la pagination du Command Recorder : `ListAccounts` borne bien `page`/`pageSize` (page < 1 → 1 ; taille < 1 → 20 ; > 100 → 100), mais le handler HTTP répondait avec les valeurs **brutes de la requête**. Une requête sans paramètre était servie en page 1 de 20 et annonçait `page: 0, pageSize: 0`. Un client qui s'appuierait sur ces champs pour paginer aurait bouclé ou calculé n'importe quoi.

Prouvé avant de corriger (sous-test d'intégration qui échouait : `reported page 0 / size 0, want 1 / 20`), puis corrigé en exposant la règle (`application.ClampPage`) pour que le handler rapporte ce qui a réellement été servi — le Command Recorder a la même fonction et le même test dès le départ. Un test unitaire couvre les bornes (0, négatifs, 100 inclus, 101, 100000) et le sous-test d'intégration quatre formes de requête. Un test qui n'aurait vérifié que les `items` ne l'aurait jamais vu.

## Enregistrer ou refuser : une session qui ne peut pas être enregistrée n'a pas lieu (ADR-0008)

Décision de Bony Kiss (« Refuser les sessions non enregistrables »), implémentée de bout en bout. Avant : si le Command Recorder tombait, le proxy laissait la session continuer et perdait les entrées (comptées, journalisées) — un administrateur pouvait exécuter des commandes non journalisées pendant une panne, ou la provoquer. Maintenant, par défaut (`RECORDING_POLICY=required`) :

- **Admission.** Le proxy sonde `GET /readyz` du recorder, d'abord à `EstablishSession` (avant d'émettre le ticket), puis de nouveau à la connexion du client, **avant** de récupérer le credential à usage unique. Non prêt ⇒ `503 recording unavailable` (le Broker le relaie en `503`, pas en `409` ; la Gateway laisse passer le statut), `session.recording_unavailable` audité, scope Vault non consommé (le Broker l'a déjà émis : il reste en suspens jusqu'à son expiration, et la nouvelle tentative a été vérifiée de bout en bout).
- **Acquittement par commande.** `RequiredRecordingTap` : une ligne n'est transmise à la cible qu'une fois le lot acquitté (`RecordBatch`, tout ou rien). En cas d'échec, `Write` renvoie `(0, ErrRecordingUnavailable)` — c'est `io.TeeReader` qui propage ce `0` à `io.Copy`, donc aucun octet de la ligne n'atteint la cible —, le tap reste définitivement en échec, la session est terminée, l'opérateur reçoit un message explicite, `session.recording_lost` puis `session.terminate` sont audités.
- **Fermé par défaut, partout.** La valeur zéro de `RecordingConfig` est `required` (une configuration oubliée refuse tout) ; une politique inconnue est une erreur (`ParseRecordingPolicy`), jamais un repli ; un proxy `required` sans `RECORDER_URL` refuse de démarrer ; `best-effort` doit être demandé et est annoncé par un avertissement au démarrage.
- **`/readyz` du recorder** ne dit pas « le processus tourne » mais « une écriture pourrait réussir » : il ouvre une transaction (lib/pq envoie `BEGIN READ WRITE`, donc il suit le chemin d'écriture) et vérifie que la base est inscriptible (`writableOrError(readOnly, inRecovery)`) — un réplica ou une base basculée en lecture seule est « non prêt », sans que la cause soit exposée au client (journalisée seulement).
- **Nouvelles tentatives** (`SyncRecorder`) : 2 tentatives, 100 ms de délai, 3 s par tentative, **uniquement** sur erreur de connexion et `500`/`503` — cas où le recorder garantit n'avoir rien stocké. Il est en ajout seul, sans déduplication : `502`, `504`, délai dépassé et connexion coupée sont ambigus (l'écriture a pu aboutir) et ne sont pas rejoués. Un échec ambigu ne peut donc que **sur-enregistrer** une commande jamais exécutée — pas l'inverse.

**Preuves, à trois niveaux** (aucun n'est une simple vérification de compilation) :
1. `pkg/proxycore` (29 → 47 tests) : commande non acquittée jamais relayée, refus avant `Fetch` (le scope n'est pas brûlé), `recording_lost` distinct de `terminate`, valeur zéro fermée, politique inconnue rejetée, verrou non tenu pendant `RecordBatch`.
2. `sshcodec` : vrai protocole SSH à trois participants avec une cible qui note chaque ligne qu'elle reçoit — avec un recorder en panne, la commande **n'apparaît jamais** côté cible ; un proxy non configuré refuse toutes les sessions.
3. **Huit processus réels** (`record_or_refuse_test.go`), le recorder étant tué puis relancé sous un déploiement vivant : (1) recorder arrêté **en cours de session**, l'opérateur tape `cat /etc/shadow` ⇒ la cible, qui rapporte chaque ligne reçue, ne la reçoit **jamais**, l'opérateur est informé, `session.recording_lost` et la fin anormale sont audités ; (2) recorder arrêté puis `connect` ⇒ `503` à travers la Gateway et le Broker, `session.recording_unavailable` observé par un « audit spy » (le service d'audit n'a pas d'endpoint de lecture) ; (3) ticket obtenu recorder sain, recorder perdu, *puis* connexion ⇒ refusée à la porte (c'est la raison de la seconde admission) ; (4) recorder rétabli ⇒ la même session se connecte, s'exécute, et sa commande est lisible aussitôt (acquittée avant d'être exécutée), chaîne d'audit intacte. Un second test lance le vrai binaire `ssh-proxy` : sans `RECORDER_URL`, ou avec une politique inconnue, il refuse de démarrer ; seul `RECORDING_POLICY=best-effort` explicite le laisse démarrer.

**Contre-épreuves** (la preuve qu'un test peut échouer) : A) `Write` qui renvoie `len(p)` malgré l'échec ; B) enregistrement lancé en asynchrone ; C) admission après `Fetch` — chacun fait échouer le test visé. Sur le test à huit processus, forcer `best-effort` dans `main.go` fait échouer le test, qui affiche alors `out:cat /etc/shadow` (la commande a atteint la cible). Deux de mes mutations étaient invalides au départ (import inutilisé qui ne compilait pas ; motif `sed` qui ne correspondait à rien et laissait le test « passer » à tort) : refaites jusqu'à ce que le test échoue pour la bonne raison. Une assertion négative (« la commande n'arrive pas ») doit attendre un temps de stabilisation (`settle()`), sinon elle passe avant que la commande ait pu arriver — mon premier essai laissait passer la mutation A.

**Défauts trouvés en l'écrivant :**
- Le test de refus d'un proxy non configuré échouait (`client pty: EOF`) : le serveur fermait le canal avant que le client ait envoyé ses requêtes `pty`/`shell`. `tell()` attend maintenant (2 s max) la requête `shell` avant d'écrire le message de refus — appliqué aussi au message « cible injoignable ».
- Ma première hypothèse sur `/readyz` était fausse : `default_transaction_read_only=on` ne bloque pas les écritures de lib/pq (`BEGIN READ WRITE` l'emporte). La readiness est donc mesurée sur le chemin d'écriture lui-même, comparée à lui dans un test PostgreSQL, et la fonction de décision est testée à part.

**Ce que cette politique ne fait PAS :**
1. **Le recorder devient une dépendance de disponibilité de tout accès privilégié** — HA obligatoire (`docs/deployment/high-availability.md` : désormais Tier 0), et `/readyz` à superviser, pas `/healthz`.
2. **Pas de « break-glass » par défaut** : une procédure d'urgence existe (ADR-0009, section suivante) mais doit être activée, deux fois, et n'accorde que ce que son audit rend visible.
3. **Ne rend pas la capture exhaustive** : historique, complétion et déplacement du curseur ne sont pas reconstitués, et un secret dans les arguments d'une commande est enregistré tel quel (limites 2 et 6).
4. **Le mode `best-effort` peut dupliquer** : `AsyncRecorder` rejoue encore sur toute erreur, ambiguë ou non. La classification de `SyncRecorder` pourrait lui être appliquée ; non fait, car ce mode n'est pas destiné à la production.
5. **Un scope Vault reste en suspens** quand l'admission refuse après son émission par le Broker (jusqu'à expiration) — inoffensif (usage unique, jamais consommé), mais pas nettoyé.

## Break-glass : une dérogation d'urgence, bornée et auditée, à « enregistrer ou refuser » (ADR-0009)

Suite directe d'ADR-0008, que j'avais laissée en « reste à décider ». Quand le recorder tombe, plus personne ne peut ouvrir de session — y compris pour réparer ce qui a causé l'incident. ADR-0009 ajoute une issue d'urgence **qui ne retire qu'une chose : l'enregistrement acquitté d'une session**. Authentification, RBAC `session:create`, Vault, audit : rien d'autre ne change. J'ai marqué l'ADR « Accepté » sans validation préalable de Bony Kiss, à partir de « Go pour la prochaine étape » ; les choix ci-dessous sont les siens à renverser.

**Six verrous, tous nécessaires** (un seul manquant ⇒ session ordinaire, c'est-à-dire refusée) :
1. La demande dit explicitement `breakGlass: true` et porte une justification d'au moins 10 caractères (après `TrimSpace`, comptés en runes).
2. Une politique RBAC existe sur la ressource **distincte** `breakglass:account:{accountId}`. Découverte en le concevant : `Authorization.CheckAccess` ne regarde que le rôle et la ressource — l'action est **ignorée**. Un « droit `session:breakglass` » aurait donc été accordé à quiconque a déjà `session:create` sur le compte. D'où le choix d'une ressource à part, refusée par défaut même pour `platform-admin`.
3. Durée de 1 à `BREAKGLASS_MAX_MINUTES` (Broker). Absente ou `0` : désactivé. Un texte ou un négatif est fatal au démarrage — une faute de frappe ne doit pas ouvrir ni fermer la porte en silence.
4. Le proxy doit avoir `BREAKGLASS_ENABLED=true`, et seulement sous `RECORDING_POLICY=required` avec un `Sink` (l'`AsyncRecorder`) : le drapeau envoyé par le Broker est une demande, pas un ordre.
5. La dérogation ne sert que si le recorder n'est **pas** prêt à l'admission. Un recorder prêt ⇒ tap acquitté strict, aucun événement de dérogation. Elle ne dégrade jamais une session qui pouvait être enregistrée.
6. Audit **avant** le credential : `session.breakglass` est émis avant la récupération du scope Vault ; s'il ne peut pas être écrit, la session est refusée (la demande côté Broker, `session.breakglass_requested`, est elle aussi fail-closed). Une dérogation que personne ne peut voir n'est pas accordée.

Côté code : `proxycore.Admission` est une preuve à champs non exportés — seul `Listener.AdmitSession` peut en produire une, et `Serve` ne l'honore que si `For(meta.SessionID)` (une admission d'une autre session est ignorée). `Probe` est la version non engageante pour le plan de contrôle HTTP (elle audite un refus, pas une dérogation qu'elle accorderait : l'événement appartient au moment où elle sert). `RecordingConfig.NewTapFor(adm)` construit le tap qui va avec : acquittant, ou non bloquant pour une session dérogée. Désactiver `BREAKGLASS_MAX_MINUTES` au Broker agit **immédiatement**, même sur une session déjà accordée mais pas encore ouverte (`waiver := sess.BreakGlass && max > 0`).

**Découverte en chemin, qui dépasse le break-glass : le proxy ne coupait aucune session à son échéance.** Seul le Broker reflétait l'expiration, paresseusement, au prochain appel. Une session break-glass « de 20 minutes » aurait donc duré tant que l'opérateur gardait sa connexion ouverte. `Listener.Serve` lance maintenant `codec.Relay` sous `context.WithDeadline(ctx, meta.ExpiresAt)` **pour toutes les sessions** (zéro = sans limite) : à l'échéance, `session.expire` puis `session.terminate` (les deux `success = true` — une fin normale), l'opérateur lit « session ended because its time limit was reached », et l'audit comme la purge du credential s'exécutent sur le contexte **parent**, encore vivant. Une annulation de l'appelant, ou sa propre échéance, n'est pas une expiration.

**Preuves, à quatre niveaux, avec contre-épreuves :**
1. `pkg/proxycore` (47 → 65 tests) : ordre exact de l'audit (dérogation avant `Fetch`), refus si l'audit échoue, recorder prêt ⇒ aucune dérogation, admission d'une autre session ignorée, expiration distinguée d'une annulation, purge sur contexte vivant. **8 mutations tuées.**
2. `sshcodec` — vrai protocole SSH à trois participants, cible qui note chaque ligne reçue (+6 tests) : une session dérogée vit recorder arrêté et ses commandes atteignent la cible ; une session ordinaire au même moment est refusée. **4 mutations tuées.**
3. Session Broker (+10 tests) : chaque verrou testé isolément, audit fail-closed, extinction immédiate. **10 mutations tuées.**
4. PostgreSQL : aller-retour de `break_glass`, et **mise à niveau en place** d'une table `sessions` créée avant cette colonne (`ALTER TABLE … ADD COLUMN IF NOT EXISTS` dans le même `InitSQL` idempotent).
5. **Huit processus réels** (`breakglass_flow_test.go`) : recorder tué sous un déploiement vivant, session dérogée admise, `session.breakglass` observé **avant** l'accès au credential par un « audit spy », session ordinaire simultanée refusée en `503`, coupure à l'échéance faite par le proxy ; plus un test que le Broker refuse de démarrer sur une limite illisible. **5 mutations + 1 tuées.**

**Une erreur de ma part, rattrapée.** En préparant une mutation, j'ai sauvegardé deux `main.go` différents (ssh-proxy puis session-broker) sous le même nom de sauvegarde : la seconde copie a écrasé la première, et la restauration a remplacé `ssh-proxy/cmd/ssh-proxy/main.go` par la mauvaise version. Détecté par la compilation, restauré depuis `git HEAD`, puis mes modifications réappliquées ; les mutations E2–E5 ont été refaites avec des sauvegardes aux noms uniques, et le test à huit processus relancé. Leçon : une sauvegarde par fichier **et** par mutation, jamais par nom de fichier seul.

**Ce que ce mécanisme ne fait PAS :**
1. **~~Pas de double validation : une seule personne suffit.~~ Refermé par défaut par ADR-0011** (section suivante) : une demande break-glass attend désormais l'accord d'une *autre* personne. Reste vrai avec `BREAKGLASS_APPROVAL=disabled`. Il n'y a toujours **pas de revue obligatoire après incident**.
2. **~~Le drapeau `break_glass` circule du Broker au proxy sur un canal interne non authentifié.~~ Refermé par ADR-0010** : `establish-session` n'accepte que l'identité du Session Broker (un Vault ou un Gateway qui l'appelle avec `break_glass: true` est refusé à la porte, testé sur processus réels). Reste vrai en `INTERNAL_TLS=disabled`, où seuls les verrous 4, 5 et 6, locaux au proxy, protègent.
3. **La convention `breakglass:account:*` est la seule frontière** entre politique ordinaire et politique d'urgence : un motif trop large l'accorde partout. Un contrôle automatique du motif est à décider.
4. **Une session dérogée peut n'être que partiellement enregistrée**, voire l'être en double : `AsyncRecorder` rejoue sur toute erreur. Assumé — c'est le prix d'une session qui ne bloque jamais sur le recorder.
5. **L'enregistrement après coup n'est pas reconstitué** : une commande perdue pendant la panne est perdue ; l'audit dit seulement que la dérogation a servi.

## mTLS interne : l'identité de l'appelant vient du certificat (ADR-0010)

Trois décisions antérieures (ADR-0003, ADR-0009, le recorder) reposaient sur « le mTLS interne, qui viendra ». Je l'ai fait maintenant, et pas comme un simple chiffrement du transport : la question de fond était *qui décide qu'un appelant a le droit d'appeler cette route* — et la réponse est le service lui-même, à partir du certificat. J'ai marqué ADR-0010 « Accepté » sans validation préalable de Bony Kiss, à partir de « Continuer » ; les choix ci-dessous sont les siens à renverser.

**Ce qui est livré.**
- `pkg/mtls` (stdlib seulement) : identité = unique SAN URI `spiffe://<domaine>/<service>` ; `Credentials` (relecture à chaud, échange atomique, refus d'un remplacement invalide) ; `Guard` (table `{méthode, chemin|préfixe, appelants}`, première règle gagnante, **aucune règle = 403**, table mal formée = panique au démarrage, chemin non canonique = 400) ; `Setup(service)` ; `Client(peers…)` qui épingle l'identité de chaque pair ; `pki` et `openbastion-pki` (`init`, `issue`, `all`) ; `mtlstest`.
- Les sept services qui reçoivent des appels de services, chacun avec `internal/interfaces/callers.go` et `callers_test.go` (le Gateway n'a pas de table : son listener est public) ; les cinq qui appellent d'autres services (Gateway, Broker, proxy SSH, Vault, recorder) le font par un client épinglé à l'identité de chaque pair. L'identité `admin-cli` (outillage opérateur) n'ouvre que `POST /auth/v1/users` et `GET /audit/v1/verify-chain`.
- Vault : `fetch-credential` déduit le proxy du certificat ; `calling_proxy_id` est facultatif et une discordance est un 403 qui **ne brûle pas** le jeton.
- `make pki` ; `make run-*` sous mTLS par défaut ou `INTERNAL_TLS=disabled`.

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Requis par défaut**, `INTERNAL_TLS=disabled` à demander par son nom (avertissement). Conséquence : *tous* les tests d'intégration existants tournent désormais avec `INTERNAL_TLS=disabled` stipulé dans `buildEnv` — ils prouvent la logique, pas le transport. Le transport a ses trois tests.
2. **Les listes d'appelants sont dans le code, pas dans la configuration.** Une règle ne s'élargit pas par erreur de configuration ; en échange, changer la topologie est une livraison.
3. **Le listener public du Gateway reste en HTTP** (TLS à l'arête) ; le Gateway n'a une identité que pour ses appels sortants.
4. **Pas de CRL/OCSP** : certificats courts, et remplacement de l'autorité (testé, y compris l'ordre qui ne bloque personne : un service refuse de retirer l'autorité qui a signé son propre certificat).
5. **`PROXY_SERVICE_ID` est refusé sous mTLS** s'il diffère de `ssh-proxy` : l'identité du proxy est son certificat.
6. **Le mesh Envoy de `docs/architecture/system-overview.md` n'est pas remplacé ni exclu** : un sidecar qui termine le mTLS ferait du service un récepteur de connexions locales, qui ne saurait plus qui appelle — l'ADR dit pourquoi et comment SPIRE s'y raccorde.

**Preuves.** Tests de `pkg/mtls` (38 fonctions sur trois paquets, 20 mutations tuées au niveau unitaire) ; une table de règles testée par service (`callers_test.go` : qui peut appeler chaque route, et qu'une route inconnue est refusée à tous) ; trois tests d'intégration sur processus réels (`mtls_flow_test.go`, `mtls_lifecycle_test.go`) : (a) le parcours complet — création d'utilisateurs par `admin-cli`, puis uniquement la Gateway : politiques, compte, session, SSH interactif, replay relu par un auditeur — sous `INTERNAL_TLS=required` ; (b) **vingt-quatre appels forgés par une identité valide mais fausse** (vingt à l'origine, quatre ajoutés par ADR-0011), tous arrêtés à la porte avec le corps reconnaissable `forbidden` (et non par l'autorisation du service), puis la preuve que rien n'a eu lieu (pas de politique, pas de commande dans le replay, pas d'utilisateur) et le contrôle inverse que les appelants légitimes passent ; sans certificat, autre autorité, autre domaine, expiré : aucune poignée de main ; un jeton de scope volé est refusé à quatre autres identités, une revendication de corps contredisant le certificat est refusée **sans** brûler le jeton, puis le proxy le rachète ; un Broker dont l'adresse du Vault mène à un imposteur (certificat valide, mauvaise identité) n'envoie rien — l'imposteur compte zéro requête — et l'erreur dit `answered as "command-recorder", expected "password-vault"` ; (c) rotation d'un certificat, certificat d'une autre autorité refusé, certificat d'un autre service refusé, autorité ajoutée au bundle puis ancienne retirée, le tout sur un processus qui garde son PID ; (d) refus de démarrer : sans certificat, `INTERNAL_TLS` mal orthographié, certificat d'un autre service, expiré, autre domaine, `PROXY_SERVICE_ID` divergent. **Sept mutations au niveau intégration, toutes tuées** (serveur sans certificat client exigé, garde qui laisse passer une route sans règle, client sans épinglage d'identité, rotation qui garde l'ancien bundle, rechargement qui accepte une autre identité, démarrage qui accepte le certificat d'un autre service, Vault qui ignore le certificat).

**Une chose que j'ai vue en chemin et laissée telle quelle.** Le Gateway recopie le corps des erreurs de ses amonts (`io.Copy(w, resp.Body)`). Un échec de connexion interne montre donc à l'utilisateur, par exemple, `resolving account: Get "https://127.0.0.1:44663/…": mtls: … answered as "command-recorder", expected "password-vault"` — une adresse interne et un nom d'identité. C'était déjà vrai avec des erreurs de connexion en clair ; le mTLS y ajoute un texte plus bavard. À traiter à part (réponses génériques côté Gateway).

**Ce que cela ne fait PAS :**
1. **Les événements d'audit ne sont pas attribués par l'identité du certificat** : `actor_id` reste déclaratif sur `emit-event`, dont seuls le Broker et le proxy sont appelants autorisés.
2. **Un service compromis fait tout ce que sa table autorise** : le Gateway affirme les rôles des utilisateurs, donc un Gateway compromis agit en leur nom (RBAC d'Authorization comme limite).
3. **Le certificat est une dépendance de disponibilité de rang 1** : expiré = panne (`docs/deployment/high-availability.md` §4). Le service journalise l'approche (20 % restants) et l'échéance, mais rien ne surveille les fichiers d'un service qui ne tourne plus.
4. **Sondes kubelet** : elles ne présentent pas de certificat client ; `tcpSocket` ou un port de santé distinct (non fait).
5. **Le transport reste du HTTP/JSON** (pas de gRPC dans ce sandbox) ; la même garde se transposera en intercepteur.
6. **`INTERNAL_TLS=disabled` garde toutes les faiblesses antérieures.**
7. **Dans ce sandbox, rien ne tourne sur un vrai cluster** : les certificats sont ceux de `openbastion-pki`, générés par test ; l'émission par cert-manager/SPIRE n'a pas été exercée.

## Break-glass : la double validation (ADR-0011)

Suite directe d'ADR-0009, dont la première limite était « une seule personne suffit ». ADR-0011 la ferme : une demande break-glass n'ouvre plus rien, elle **attend** (`pending_approval`) qu'une **autre** personne l'approuve. J'ai marqué l'ADR « Accepté » sans validation préalable de Bony Kiss, à partir de « Go sur la prochaine étape, la double validation du break-glass » ; les choix ci-dessous sont les siens à renverser. C'est dans le Session Broker, pas un nouveau service : le Workflow Service du v0.0.1 reprendra l'idée avec des chaînes d'approbation, celle-ci ne contient qu'un décideur.

**Ce qui est livré.**
- `POST /sessions` avec `breakGlass: true` passe les verrous 1 à 3 d'ADR-0009, écrit `session.breakglass_requested` (fail-closed), puis enregistre la session `pending_approval` avec une échéance de décision (`BREAKGLASS_APPROVAL_WINDOW_MINUTES`, 15 par défaut, 1 à 1440). Pas de `session.create` : rien n'a été accordé.
- `POST /sessions/{id}/approve` et `/reject`. Le décideur doit détenir la ressource RBAC `breakglass-approve:account:{id}` — un préfixe **volontairement différent** de `breakglass:` : `Authorization.CheckAccess` ne compare que rôle et ressource, avec un `*` final comme seul joker, donc un motif `*` ou `breakglass*` accorderait les deux droits d'un coup (documenté, pas empêché).
- **Pas d'auto-approbation, par identifiant d'utilisateur et non par rôle** : celui qui a demandé ne décide pas, même avec les deux rôles. Un rejet exige la même autorité mais pas une autre personne (le demandeur peut retirer sa demande).
- **Qui décide vient du Gateway** : `decidedBy` et `actorRoles` sont ceux du jeton vérifié, le corps du client est jeté. Les routes `/sessions/...` du Gateway sont devenues une **liste blanche** : une route ajoutée plus tard au Broker n'est plus relayée telle quelle, avec le corps du client, par défaut.
- **La décision est auditée avant d'agir** (fail-closed), puis appliquée par un *compare-and-swap* atomique (`SaveIfStatus`, en mémoire sous verrou et en PostgreSQL par `UPDATE … WHERE status = $7`) : une seule décision par demande, y compris entre deux répliques du Broker.
- **La durée court à partir de l'approbation**, pas de la demande (`DurationMinutes` conservé). L'approbation revérifie **les règles du jour** : break-glass toujours activé, durée toujours sous la limite.
- **Seul le demandeur peut `connect`**, pour toutes les sessions (le Gateway injecte `callerId`) : sans cela, l'approbateur aurait pu ouvrir l'accès qu'il vient d'accorder. Le waiver n'est transmis au proxy que si la demande est approuvée (`DecidedBy != ""`).
- Config : `BREAKGLASS_APPROVAL=required|disabled` (valeur inconnue = fatale au démarrage ; `disabled` est annoncé au démarrage comme un mode faible). Le **zéro-valeur du service est strict**.
- Codes : 200 / 403 (pas l'autorité, ou auto-approbation) / 404 / 409 (déjà décidée, périmée, plus activée, au-dessus de la limite) / 503 (corps générique, la cause seulement dans le journal du Broker).

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Requis par défaut — cela change le comportement d'ADR-0009.** `BREAKGLASS_APPROVAL=disabled` le restaure ; les anciens tests break-glass tournent dans ce mode, ceux de l'approbation en mode strict.
2. **Fenêtre de décision de 15 minutes par défaut** : une urgence qui attend plus longtemps que ça n'attend plus.
3. **Un seul approbateur**, pas de quorum.
4. **Le demandeur peut rejeter sa propre demande** s'il a l'autorité d'approuver (il la retire).
5. **`connect` réservé au demandeur, pour toutes les sessions** — pas seulement le break-glass.
6. **Implémenté dans le Broker**, pas dans un nouveau service.
7. **404 pour une session inconnue**, y compris pour qui n'a pas l'autorité : l'existence d'une session n'est pas secrète pour un utilisateur authentifié du bastion, contrairement à celle d'un compte.

**Preuves.** Quatre niveaux. (1) Session Broker, application : 19 tests (verrous un à un, auto-approbation par rôle et par identifiant, audit fail-closed, expiration de la demande en attente, horloge qui démarre à l'approbation, règles du jour revérifiées, propriété du `connect`, waiver sans approbation), avec une horloge injectée. (2) Magasins : 2 tests en mémoire et 4 PostgreSQL — dont **six décisions concurrentes (cinq approbations et un rejet, sur des connexions distinctes), répétées sur 10 tours, dont une seule gagne à chaque tour** (50 tours en mémoire), la mise à niveau en place d'une base d'avant (`ALTER TABLE … ADD COLUMN IF NOT EXISTS`), et la preuve que `Save` ne peut pas réécrire un décideur. (3) HTTP : 4 tests du Broker et 5 du Gateway (identité du jeton et non du corps, liste blanche, 401 sans jeton). (4) **Huit processus réels** (`breakglass_approval_test.go`, ports 18711–18719) : recorder tué, demande, tentative d'auto-approbation refusée, approbation par une autre personne, `connect` par l'approbateur refusé, `connect` par le demandeur accepté, sessions break-glass sans approbation toujours refusées, journal d'audit relu avec les acteurs ; plus deux tests de configuration (valeur illisible = refus de démarrer, mode annoncé). Le test mTLS passe de 20 à **24 appels forgés** (approve/reject par une identité fausse, connect avec `callerId` forgé).

**25 mutations, 25 tuées** (sauvegardes uniques par fichier et par mutation, restauration vérifiée par `cmp`) : auto-approbation permise, politique d'approbation ignorée, politique de demande acceptée à la place, échec d'audit ignoré, pas de compare-and-swap, horloge démarrée à la demande, demande en attente qui n'expire jamais, pas de propriété du `connect`, waiver sans approbation, défaut faible, contrôles d'activation / de limite / d'état sautés, échéance de décision, compare-and-swap mémoire et PostgreSQL qui ignorent le statut, `Save` PostgreSQL qui réécrit le décideur, fuite de la cause dans un 503, règle d'appelant élargie, Gateway qui relaie le corps du client ou une route inconnue, défaut faible dans `main`, fenêtre à 0 acceptée, `BREAKGLASS_APPROVAL` inconnu toléré. **Une survivante, rattrapée** : sauter le contrôle « break-glass activé » à l'approbation passait inaperçu parce que le contrôle de la limite le couvrait ; le test vérifie maintenant que le refus dit « not enabled ».

**Ce que cela ne fait PAS :**
1. **~~Personne n'est prévenu~~ — refermé par ADR-0012** (section suivante) : liste des demandes en attente et webhook. Les limites propres à ces deux mécanismes y sont consignées.
2. **Une même personne avec deux comptes** s'approuve elle-même ; seule l'identité par utilisateur est comparée.
3. **Pas de revue obligatoire après incident.**
4. ~~**L'expiration d'une demande en attente n'est pas auditée** (elle est reflétée paresseusement au prochain appel).~~ **Levé par ADR-0034** : le Broker la marque `expired` en base et écrit `session.expire`.
5. **Une course perdue peut laisser un événement d'approbation sans effet** : l'audit est écrit avant le compare-and-swap, donc deux approbateurs simultanés produisent deux événements `session.breakglass` pour une seule décision effective. Le choix (fail-closed) l'emporte sur la propreté du journal.
6. **`terminate` n'est pas réservé au demandeur** : n'importe quel utilisateur authentifié peut encore terminer une session par son identifiant. Non traité ici.
7. **Le Gateway recopie toujours le corps des erreurs de ses amonts** (déjà signalé en ADR-0010).
8. **Avec `INTERNAL_TLS=disabled`**, un appelant interne qui forge `decidedBy` n'est pas arrêté à la porte.

## Break-glass : découvrir les demandes en attente, et en être prévenu (ADR-0012)

Suite directe d'ADR-0011, dont la première limite était « personne n'est prévenu » : une double validation que l'approbateur ne peut pas trouver est inutilisable à l'heure où elle compte. J'ai marqué l'ADR « Accepté » sur la réponse de Bony Kiss à ma proposition (« Oui, tu as raison. Tu peux poursuivre »), sans validation plus détaillée : c'est une décision de conception que l'on peut renverser.

**Ce qui est livré.**
- `GET /sessions?status=pending_approval` (Gateway → Broker) : les demandes que l'appelant peut **approuver maintenant** — en attente, non périmées, pas les siennes, compte couvert par sa politique `breakglass-approve:account:{id}`, break-glass encore actif, durée dans la limite du jour. Aucune autorité : liste **vide** en 200, jamais 403 (la liste n'est pas un oracle). Autre statut ou statut absent : 400.
- **Le Gateway reconstruit la requête** : seuls `status`, `page`, `pageSize` viennent du client ; `callerId` et `actorRoles` sont ceux du jeton vérifié.
- **Une question à l'Authorization Service par compte distinct**, jamais par demande ; si l'une échoue, 503 générique — **jamais de liste partielle**. Lecture bornée à 100 demandes (`MaxPendingScanned`), `truncated: true` si l'on a coupé ; pagination sur la liste filtrée.
- Port `ApprovalNotifier` (sans valeur de retour) et adaptateur webhook, `BREAKGLASS_NOTIFY_URL` : `breakglass.requested` / `approved` / `rejected`, émis seulement **après coup** (demande enregistrée, comparaison-échange gagnée). Asynchrone, sans nouvelle tentative, 5 s, 16 envois simultanés. Le message nomme session, compte, demandeur, décideur, durée, échéance — **ni justification ni rien de la cible** (la structure n'a pas ce champ ; un test par réflexion le fige).
- **L'URL du webhook est un secret** : seul son schéma et son hôte sont écrits dans le journal ; les erreurs de transport sont purgées de l'URL ; https exigé (http seulement vers une boucle locale) ; identifiants dans l'URL, absence d'hôte, autre schéma, URL illisible : fatal au démarrage, sans répéter l'URL ; redirections non suivies.
- **Verrou supplémentaire** : l'identifiant de compte d'une demande break-glass doit être un identifiant (`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`) — `targetAccountId` est de la saisie qui finit dans la liste et dans un canal de chat ; et le texte du webhook n'en reproduit que `[A-Za-z0-9._:-]`, 64 caractères au plus.
- `ListPending` dans les deux magasins (mémoire, PostgreSQL), index partiel idempotent `sessions_pending_approval_idx` (une base antérieure le reçoit au démarrage) ; au démarrage, le Broker annonce où il notifie, ou « no notification channel ».

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **La liste montre ce que l'appelant peut décider, pas ce qui existe** : un administrateur sans politique `breakglass-approve:` ne voit rien. Le contraire (voir toutes les demandes) révélerait quels comptes sont sensibles, qui les demande et pourquoi.
2. **Vide plutôt que 403** pour qui n'a aucune autorité.
3. **Un seul statut servi** : le reste de `GET /sessions` de `docs/api/rest/openapi.yaml` (« les siennes », « toutes pour un administrateur ») exige un modèle de visibilité que le RBAC sans sujet ne sait pas exprimer ; pas inventé ici.
4. **Prévenir est au mieux** (pas de retry, pas de file) : l'urgence ne dépend pas d'une messagerie ; la liste est le filet.
5. **Un port et un webhook, pas un Notification Service** (v0.0.1).
6. **La justification ne part pas dans le canal.**
7. **Les bornes** : 100 demandes lues, 5 s, 16 envois simultanés.
8. **Le verrou sur l'identifiant de compte** peut refuser un identifiant légitime qui contiendrait un caractère hors `[A-Za-z0-9._:-]` ; les identifiants que génère le Vault n'en contiennent pas.

**Preuves.** Quatre niveaux, mesurés : Session Broker, application : +19 tests (autorité, jamais les siennes, jamais une ligne qui n'est pas break-glass, règles du jour, fail-closed, une question par compte, bornes, événements de notification et leur absence sur une décision perdue, identifiant de compte) ; magasins : +16 (contrat de `ListPending` sur mémoire et PostgreSQL — dont le bord exact de l'échéance, l'ordre et le départage, la borne et `more` —, 10 tests du webhook sur serveurs réels : message, assainissement, retour immédiat, requête terminée, panne / refus / redirection / lenteur sans fuite de l'URL, bornage des envois, URL acceptées et refusées) ; HTTP du Broker : +6 ; Gateway : +4 (identité du jeton et non du client, rôles encodés, corps relayé nul) ; intégration : +4 sur **processus réels** (l'approbateur trouve la demande, le canal est prévenu ; puis le webhook refuse, bloque, disparaît sans que la demande ni la décision en souffrent ; refus de démarrer sur une URL inutilisable sans la répéter ; annonce du canal) ; mTLS : 24 → **27 appels forgés** refusés à la porte, plus un témoin.

**69 mutations, 69 tuées** (sauvegardes uniques par mutation, restauration vérifiée par `cmp`) : autorité de la liste ignorée, ses propres demandes incluses, ligne non break-glass incluse, limite de durée ignorée, lecture malgré break-glass coupé, une question par demande au lieu d'une par compte, compte muet sauté, erreur du magasin avalée, drapeau `truncated` perdu (page pleine et page au-delà), décalage de page, page 0 non bornée, appelant anonyme accepté, mauvaise ressource ou aucun rôle interrogés, chaque événement de notification, annoncé avant l'enregistrement, après une course perdue, avec le mauvais type ou sans décideur, mauvaise échéance, identifiant de compte non contrôlé (trois formes) ; magasins (mémoire et PostgreSQL : statut, expiration, bord de l'échéance, ordre, départage, borne, `more`, ligne en trop) ; webhook (redirection suivie, URL dans le journal d'une erreur ou d'un refus, envoi synchrone, annulation de la requête propagée, envois non bornés, http partout, identifiants acceptés, `Where` complet, texte non assaini ou non borné, URL illisible répétée, pas de délai, refus silencieux) ; HTTP du Broker (statut, rôles non séparés, appelant ignoré, cause dans le 503, `null` au lieu de `[]`, page non bornée, `truncated`, cause non journalisée) ; Gateway (`callerId`/`actorRoles` du client honorés, requête entière relayée, rôles non encodés, corps relayé, rôles vides) ; `main` (URL inutilisable non fatale, URL complète annoncée, annonce absente, notifieur jamais branché). **Ce que ces séries ont trouvé** : aucune défense manquante, mais **quatre mutants mal formés** (trois ne compilaient pas ; un « survivait » parce qu'il plantait le processus sur un pointeur nul, ce qui satisfaisait le test pour une mauvaise raison — réécrits) et **un test qui se bloquait au lieu d'échouer** (le serveur de test attendait des gestionnaires que le test n'avait pas libérés ; il échoue maintenant vite, avec un message). Côté méthode : un script lancé à la main avait été coupé par le délai de l'outil en laissant une mutation dans un fichier (détectée par `cmp` contre la sauvegarde, restaurée avant toute chose) ; le harnais borne désormais chaque mutation à 60 s et restaure sur SIGTERM.

**Ce que cela ne fait PAS :**
1. **Aucune nouvelle tentative** : une notification perdue est perdue ; la liste est le filet. Un réplica qui tombe entre l'enregistrement et l'envoi perd aussi la sienne.
2. **Un seul canal, sans routage par personne** : le Broker ne connaît pas les approbateurs ; les membres du canal apprennent qu'une demande existe, pour quel compte et de qui, sans avoir forcément le droit de l'approuver.
3. **Le message n'est pas signé** : l'URL est le seul secret que le destinataire ait. Une signature HMAC est possible sans changer le contrat ; elle n'est pas faite. — **fermé par ADR-0013** (signature optionnelle, voir plus bas).
4. **Pas de plafond de demandes en attente par demandeur** : qui détient `session:create` et `breakglass:` sur un compte peut noyer la liste et le canal. La borne de 100 est signalée (`truncated`), pas empêchée. — **fermé par ADR-0013** (plafond par demandeur, voir plus bas).
5. **Au-delà de 100 demandes en attente, les plus lointaines ne sont pas atteignables par la liste** (pas de curseur) tant que les premières ne sont pas décidées ou périmées : la liste dit qu'elle a coupé, elle ne permet pas d'aller plus loin.
6. **L'expiration d'une demande n'émet aucune notification** (pas de Scheduler ; ~~elle n'est pas non plus auditée, déjà consigné~~ — auditée depuis ADR-0034, toujours pas notifiée).
7. **Rien n'a été essayé contre un vrai Slack, Teams ou Mattermost** : les tests parlent à un récepteur local ; la clé `text` est la convention des webhooks entrants de type Slack, pas une compatibilité vérifiée.
8. **Les rôles voyagent séparés par des virgules** dans la chaîne de requête (comme pour le Vault et le Recorder) : un nom de rôle qui contient une virgule serait lu comme deux rôles.
9. **Avec `INTERNAL_TLS=disabled`**, un appelant interne peut écrire `callerId` et `actorRoles`.
10. **L'ajout au `.proto` (`ListPendingApprovals`) n'a pas été compilé** : `protoc` et `buf` ne sont pas disponibles dans ce sandbox ; le transport reste du HTTP/JSON.

## Break-glass : un plafond de demandes en attente par demandeur, et un webhook que l'on peut vérifier (ADR-0013)

Suite directe d'ADR-0012, dont deux des limites étaient « pas de plafond de demandes en attente par demandeur » et « message non signé ». J'ai marqué l'ADR « Accepté » sur la réponse de Bony Kiss à ma proposition (« Poursuis sur la prochaine étape »), sans validation plus détaillée : c'est une décision de conception que l'on peut renverser.

**Ce qui est livré.**
- **Un plafond par demandeur** : au plus `BREAKGLASS_MAX_PENDING_PER_REQUESTER` demandes break-glass en attente et non échues (défaut **3**, de 1 à 100). Au-delà : `429` (le corps dit le plafond), la demande est enregistrée `denied`, auditée (`session.breakglass_requested`, `success=false`), non notifiée, absente de la liste. Il ne s'applique que si l'approbation est requise : sans approbation rien n'attend, et le Broker ne compte même pas.
- **Atomique, y compris entre réplicas** : `SaveIfUnderPendingLimit` compte et enregistre en une opération — un seul verrou en mémoire ; en PostgreSQL une transaction sous `pg_advisory_xact_lock(0x0B7A, hashtext(requested_by))` (le demandeur se sérialise, pas la table). Une pré-vérification `CountPending` vient avant, **après** le contrôle de l'Authorization Service (seul qui a l'autorité de demander apprend qu'un plafond existe) : c'est elle qui rend le refus courant exact et audité avant toute écriture. La demande qui perd la course pour la dernière place laisse un second événement `session.breakglass_requested` avec `success=false` pour la même session (le dernier décide) et une ligne `denied`.
- **Fail-closed** : un décompte impossible est un `503` générique (la cause n'est que dans le journal du Broker), jamais une demande acceptée « au cas où » et jamais présenté comme un plafond atteint.
- **Webhook signé, si l'on veut** : `BREAKGLASS_NOTIFY_SECRET` (32 octets au moins, utilisé tel quel) ajoute `X-OpenBastion-Timestamp` (secondes Unix, à l'envoi) et `X-OpenBastion-Signature: v1=<hex HMAC-SHA256(secret, horodatage "." corps exact)>`. Un secret sans `BREAKGLASS_NOTIFY_URL`, ou trop court, est fatal au démarrage ; il n'est jamais journalisé ni répété dans une erreur ; le Broker annonce « signed » ou « not signed » et « at most N waiting ».
- Aucune migration : les index existants servent le décompte.

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Par demandeur, ni global ni par compte** : un plafond global ou par compte serait une arme — n'importe quel détenteur de `session:create` et `breakglass:` remplirait la file et empêcherait les autres de demander, en pleine urgence.
2. **Défaut 3, bornes 1 à 100, pas de valeur « illimité »**, valeur invalide fatale (une faute de frappe ne désactive pas la protection).
3. **`429`**, pas `403` ni `409` : le client doit pouvoir distinguer « pas le droit » de « trop de demandes en attente ».
4. **Une demande à son échéance exacte compte encore** (`expires_at >= now`) : la demande est décidable jusqu'à cet instant.
5. **Un seul secret**, sans chevauchement de rotation ; HMAC-SHA256 ; préfixe de version `v1=` pour pouvoir changer d'algorithme sans casser les récepteurs.
6. **Pas d'identifiant de livraison ni de nouvelle tentative** : la liste reste le filet (ADR-0012).

**Preuves.** Tests nouveaux, comptés par fichier : Session Broker application +13 (plafond par défaut, par demandeur, libération par décision / rejet / échéance, bord exact de l'échéance, réglage et valeurs nulles ou négatives, pas sans approbation — y compris des demandes laissées par un mode plus strict et un décompte en panne —, seul qui peut demander l'apprend, fail-closed, décompte périmé, 40 goroutines × 20 tours) ; magasins +6 (contrat de `CountPending` et de `SaveIfUnderPendingLimit` sur mémoire et PostgreSQL, course de 40 demandes sur mémoire, sur PostgreSQL, et sur **deux pools de connexions** = deux réplicas) ; signature +6 (le récepteur du test est écrit **d'après la description du contrat**, pas d'après le notifier, avec ses contre-épreuves : corps altéré d'un bit, autre secret, horodatage changé, hors tolérance des deux côtés ; secret absent de la livraison et du journal par chaque voie d'échec ; corps hostile) ; Broker HTTP +3 ; Gateway +1 (le `429` et son motif sont relayés tels quels) ; intégration +2 sur processus réels (rafale de 12 demandes d'un même demandeur sur cinq processus avec un plafond de 2 : une acceptée, onze refusées et auditées, une décision libère une place, signature vérifiée par un récepteur indépendant, secret absent du journal du Broker ; plafond ou secret invalide : le Broker s'arrête et ce qu'il annonce est vrai). L'extrait Python de `docs/administration/` a été exécuté contre une vraie livraison du notifier : elle se vérifie, et corps altéré, autre secret, horodatage périmé et horodatage illisible sont refusés.

**63 mutations, 63 tuées** (sauvegardes uniques par mutation, restauration vérifiée par `cmp`) : plafond ignoré, ou d'une place de trop (service, mémoire, PostgreSQL), plafond infini, défaut changé ou nul, quota appliqué sans approbation, demandé avant l'autorité, décompte en panne accepté ou présenté comme plafond atteint, décompte de personne, du mauvais statut, des demandes échues, de l'échéance exacte (deux sens), enregistrement sans le plafond atomique, verrou retiré ou posé par demande, transaction jamais validée, refus qui écrit quand même, course perdante non auditée / acceptée / non conservée `denied` / annoncée, 429 devenu 403 (service et Gateway), motif du 429 supprimé, 503 qui montre sa cause ou qui n'est pas journalisée, limite invalide non fatale ou hors bornes, secret sans canal ou trop court non fatal, annonce fausse, secret jamais donné au notifier ou annoncé, signature absente / horodatage absent ou non signé / séparateur / corps / clé / version / millisecondes / horloge non injectée, secret minimal refusé ou d'un octet accepté, secret conservé ou répété dans l'erreur ou dans le journal. **Honnêteté sur la première passe** : sur 33 mutants, 26 ont été tués d'emblée ; six étaient mal écrits (indentation, import inutilisé : corrigés et rejoués) et **un a vraiment survécu** — « le plafond s'applique sans approbation » : sans approbation rien n'attend, le décompte vaut toujours 0 et mon test ne pouvait pas le distinguer. Deux tests de plus l'ont tué (demandes laissées par un mode plus strict ; décompte en panne).

**Ce que cela ne fait PAS :**
1. **K identités × N places** : le plafond est par demandeur ; K identités qui détiennent les deux politiques occupent K × N places de la liste.
2. **Un demandeur au plafond ne peut plus rien demander pendant la fenêtre d'approbation** (15 minutes par défaut) : un jeton volé permet de remplir la file de son titulaire et de l'empêcher de demander. C'est le prix d'un plafond par demandeur.
3. **Deux comptes, deux plafonds** : la règle compte des identifiants, pas des humains (comme pour la double validation).
4. **Les tentatives refusées ne sont pas limitées en débit** : chacune écrit une ligne `denied` et un événement d'audit. Le plafond borne ce qui attend, pas ce qui est refusé.
5. **Un seul secret de signature, sans chevauchement de rotation** : changer le secret est une coupure brève à coordonner des deux côtés.
6. **Pas d'identifiant de livraison, pas d'anti-rejeu dans la tolérance du récepteur** : une livraison interceptée peut être rejouée pendant cette fenêtre. La signature ne chiffre rien.
7. **Slack, Teams et Mattermost ignorent ces en-têtes** : avec eux, l'URL reste le seul secret.
8. **Aucun récepteur tiers réel n'a été essayé** : le récepteur des tests est écrit d'après la description du contrat, et l'extrait Python du guide a été vérifié contre une livraison réelle — pas contre un produit.
9. **Le stockage en mémoire n'est pas partagé** : son plafond est celui d'un processus (il ne convient pas à plusieurs Brokers).

## Une limitation de débit par identité sur `POST /sessions`, et un limiteur du Gateway aux unités et à la mémoire justes (ADR-0014)

Suite directe d'ADR-0013, dont la limite n° 4 était « les tentatives refusées ne sont pas limitées en débit ». J'ai proposé cette étape en fin d'incrément précédent ; Bony Kiss a répondu « Go pour la prochaine étape » puis « Continuer » : l'ADR est marqué « Accepté » sur ces réponses, sans validation plus détaillée — c'est une décision de conception que l'on peut renverser.

**Ce qui a été mesuré avant d'écrire quoi que ce soit** (en lisant le limiteur existant du Gateway pour y adosser le nouveau) : trois défauts qui n'étaient pas des hypothèses.
1. **Les unités mentent.** Le second paramètre de `NewRateLimiter` est le temps pour accumuler *un* jeton. `(60, time.Minute)` était une rafale de 60 puis un jeton par minute — 10 requêtes acceptées sur 10 minutes de requêtes régulières — et non « 60 par minute » comme l'écrivait `main.go`. Le login, `(5, time.Minute)`, était déjà une rafale de 5 puis une par minute, **plus strict** que son commentaire.
2. **Rien n'était évincé.** 100 000 clés distinctes laissaient près de 98 000 seaux en mémoire, toujours là 48 heures plus tard ; sur `/auth/login`, public et dont la clé est l'IP, c'est une fuite de mémoire à la portée d'un attaquant.
3. **La clé est l'adresse du pair TCP**, qui est celle de Traefik pour tout le monde : un seul seau partagé par tous les utilisateurs.

**Ce qui est livré.**
- **Un budget par utilisateur vérifié sur `POST /sessions`** : `SESSION_REQUEST_BURST` (défaut **10**, de 1 à 1000) puis `SESSION_REQUEST_RATE_PER_MINUTE` (défaut **6**, de 1 à 600), clé = le `UserID` issu de la vérification du jeton (jamais l'adresse, jamais le corps). Chaque tentative coûte un jeton, **avant** la lecture du corps. Une demande refusée ici n'atteint pas le Broker : ni ligne `sessions`, ni événement d'audit.
- **`429` avec un `Retry-After` vrai** (secondes, arrondies au-dessus, au moins 1), message distinct de celui du plafond du Broker (« too many session requests from this user … » contre « too many break-glass requests are waiting … »). Les trois limiteurs du Gateway (login, requêtes authentifiées, sessions) disent maintenant la vérité sur `Retry-After`.
- **Une ligne de journal par utilisateur et par épisode de refus**, jamais une par requête, jamais le jeton. Rien dans l'audit (le Gateway n'est pas un émetteur autorisé, ADR-0010).
- **Le limiteur réparé sans être affaibli** : les seaux inactifs depuis assez longtemps pour être pleins sont évincés (un seau plein équivaut à un seau neuf : aucune décision ne change) ; les requêtes authentifiées reçoivent les unités que le commentaire promettait (60 par minute soutenu) ; le login **garde** sa rafale de 5 puis une par minute, et c'est le commentaire qu'on corrige.
- Défauts stricts, pas d'« illimité », valeur invalide fatale en nommant la variable, annonce au démarrage. Aucun changement du Broker ni du schéma.

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Par utilisateur, ni global ni par adresse** : un budget global serait une arme (un utilisateur le viderait pour que les autres soient refusés, y compris en urgence) ; l'adresse est la même pour tous derrière Traefik.
2. **Les tentatives comptent, pas les succès** : le Gateway ne sait pas ce que le Broker refusera, et une limite qui ne compte que les refus laisse écrire autant de succès qu'on veut.
3. **Défauts 10 puis 6 par minute** : choisis, pas déduits d'un usage mesuré ; réglables de 1 à 1000 / 1 à 600.
4. **Le journal, pas l'audit, pour les refus de débit** : un événement par refus recréerait le flux d'écritures que la limite borne.
5. **Le limiteur du login n'est pas relâché** pour ressembler à son commentaire ; **les requêtes authentifiées le sont en pratique** (60 par minute au lieu de « 60 puis une par minute ») : c'est ce que la documentation disait, ce n'est pas ce que le code faisait.
6. **Par processus**, pas d'état partagé (Redis) pour l'instant.

**Preuves.** Tests nouveaux : Gateway application +7 (3 → 10 : les unités sous leur nom, `Retry-After` vrai et arrondi au-dessus, un épisode annoncé une fois, défauts stricts et unités de la minute ; 3 d'éviction dont une **propriété** qui compare le limiteur à une référence qui n'évince jamais, 11 configurations × 5 graines × 20 000 opérations, choisies pour tomber sur la frontière flottante — par exemple capacité 1 et recharge de 13 ms donnent 0,9999999999999999 à l'instant « plein », d'où la marge d'éviction) ; Gateway interfaces +9 (25 → 34 : rafale puis refus et Broker jamais atteint par les refusés, par utilisateur et non par adresse ni par corps, chaque tentative comptée avant la lecture du corps, `Retry-After` vrai et reformation du jeton, seule `POST /sessions` est facturée, défaut strict et `nil` garde le défaut, une ligne de journal par épisode et jamais le jeton, le `429` propre du Broker relayé sans `Retry-After`, login et requêtes authentifiées disent la vérité) ; intégration +4 (29 → 33, sur processus réels : un utilisateur sans droit ne fait pas écrire au Broker plus que son budget ; 60 par minute et non une par minute après la rafale ; le login est une rafale de 5 puis une par minute ; une limite invalide arrête le Gateway et ce qui est annoncé au démarrage est vrai). `breakglass_quota_test.go` relève le budget par l'environnement (`SESSION_REQUEST_BURST=100`, `SESSION_REQUEST_RATE_PER_MINUTE=600`) : il envoie des rafales exprès.

**50 mutations, 50 tuées** (sauvegardes uniques par mutation, restauration vérifiée par `cmp`, `-timeout 60s`) : clé prise sur l'adresse ou sur le corps, contrôle après la lecture du corps, refusés qui atteignent quand même le Broker, tentative non comptée, bornes ou défauts changés, « illimité » accepté, valeur invalide tolérée, unités du limiteur rétablies à l'envers, `Retry-After` absent, tronqué ou faux, message confondu avec celui du Broker, ligne de journal par requête ou avec le jeton, éviction trop précoce (un seau encore vide effacé), éviction sans marge, éviction qui ne libère jamais, login relâché, épisode jamais refermé. Une de ces 50 (éviction immédiate de tout ce qui est inactif) est tuée par un **dépassement de délai** (un test attend un état qui ne revient jamais), pas par une assertion : elle est détectée, la preuve est plus brute. Deux autres n'ont d'abord pas compilé (import devenu inutile) et ont été réécrites ; elles et le survivant ci-dessous ont été rejouées après coup. Un survivant au premier passage (éviction sans marge) a conduit à choisir des configurations qui tombent sur la frontière flottante, puis à les ajouter à la propriété.

**Ce que cela ne fait PAS :**
1. **Seul `POST /sessions` a un budget par identité.** `approve`, `reject`, `connect`, `terminate` et la liste des demandes en attente ne dépendent que de la limite par adresse. *(Traité ensuite par ADR-0016 pour `approve`, `reject` et `connect`, puis par ADR-0017 pour `terminate` ; les lectures restent hors budget, par choix motivé.)*
2. **La limite par adresse reste fausse derrière Traefik** : tous les utilisateurs partagent le seau de l'adresse de l'arête — 60 requêtes authentifiées par minute pour **toute la plateforme** avec les unités corrigées, et une rafale de login de 5 qu'un seul peut épuiser pour tous. Corriger demande de décider à qui faire confiance pour `X-Forwarded-For` (une confiance mal placée permet de forger sa clé) : décision **non prise**, consignée.
3. **Un jeton volé peut priver son titulaire de son budget** (un jeton se reforme toutes les 10 secondes avec les défauts ; il va à qui arrive le premier) ; le remède est de révoquer le jeton.
4. **Les refus de débit ne sont pas dans l'audit**, seulement dans le journal du Gateway.
5. **K identités compromises, K budgets ; par processus, N réplicas donnent N fois le budget** ; un redémarrage rend un seau neuf.
6. **Les valeurs par défaut n'ont pas été éprouvées sur un usage réel.**

## Qui est « le client » derrière l'arête : `X-Forwarded-For` limité aux proxys déclarés, et des limites par adresse réglables (ADR-0015)

Suite directe d'ADR-0014, dont la première limite écrite était « la limite par adresse reste fausse derrière Traefik ». Bony Kiss a répondu « Go pour la prochaine étape » à ma proposition ; l'ADR est marqué « Accepté » sur cette réponse, sans validation plus détaillée — c'est une décision de conception que l'on peut renverser.

**Ce qui a été constaté avant de concevoir.** Le Gateway clé deux limiteurs (login, requêtes authentifiées) sur l'hôte de `RemoteAddr`, qui derrière Traefik est le même pour tout le monde (un seul seau pour la plateforme, et une rafale de login qu'un seul utilisateur épuise pour tous). Lire `X-Forwarded-For` est l'évidence, et c'est un piège : l'en-tête est écrit par qui l'envoie, et un limiteur qui prend la première valeur donne à l'attaquant une clé neuve à chaque requête — il **supprime** la protection contre la force brute qu'il devait fournir. Le dépôt n'a aucun fichier de déploiement Traefik (`deploy/*` est vide) : la règle vit dans le Gateway et dans les guides.

**Ce qui est livré.**
- **La confiance se déclare** : `TRUSTED_PROXY_CIDRS` (adresses ou CIDR, séparés par des virgules). Absente : **personne**, la clé est l'adresse du pair, comme avant (annoncé au démarrage).
- **`X-Forwarded-For` n'est lu que si le pair TCP immédiat est déclaré, de droite à gauche**, et on s'arrête à la première adresse qui n'est pas un proxy. La partie gauche, celle que le client écrit, n'est jamais lue tant qu'un élément non fiable à sa droite l'arrête. **Au moindre doute la clé est celle du pair** (en-tête absent, élément illisible, plus de 32 sauts, tout est proxy) : jamais une valeur choisie par le client.
- **Clés normalisées** : IPv4 écrite en IPv6 → IPv4 ; IPv6 → son **/64** (un abonné en possède 2⁶⁴) ; port, crochets et zone retirés.
- **Une configuration douteuse empêche de démarrer** (variable et entrée nommées) : entrée vide, ni adresse ni CIDR, **bits d'hôte non nuls** (`192.168.1.5/24`), et **tout réseau de longueur 0** — y compris sous la forme `::ffff:0.0.0.0/96`, qui aurait contourné un contrôle naïf de `0.0.0.0/0`. Pas de valeur « tout le monde ».
- **Les limites par adresse sont réglables** : `CLIENT_LOGIN_BURST` (5, de 1 à 100), `CLIENT_LOGIN_RATE_PER_MINUTE` (1, de 1 à 60), `CLIENT_REQUEST_BURST` (60, de 1 à 10000), `CLIENT_REQUEST_RATE_PER_MINUTE` (60, de 1 à 6000). Les défauts sont ce que le code faisait déjà : **rien n'est relâché** tant qu'on ne le demande pas par son nom. Pas d'« illimité » ; valeur invalide fatale en nommant la variable ; annonce au démarrage.
- Aucun changement des réponses, du schéma ni des autres services.

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Défaut : personne n'est de confiance.** Tant que l'opérateur n'a rien réglé, rien ne change — le problème reste entier et seule la ligne du démarrage le dit. Un défaut qui ferait confiance aux réseaux privés ferait confiance à tout pod du cluster.
2. **Adresse la plus à droite non fiable**, pas « la première » ni « N sauts depuis la droite » : le premier est forgeable, le second fait confiance à une position et se casse en silence quand la chaîne change de longueur.
3. **/64 pour l'IPv6**, non réglable.
4. **Les refus par adresse ne sont pas journalisés ligne à ligne** : la clé d'adresse tourne librement pour qui a beaucoup d'adresses, une ligne par épisode deviendrait une ligne par requête (contrairement au budget par utilisateur d'ADR-0014, dont la clé est une identité authentifiée). Ils sont dans le journal d'accès de l'arête.
5. **Seul `X-Forwarded-For`** est lu (ni `X-Real-IP` ni `Forwarded`).
6. **Bornes** 100 / 60 / 10000 / 6000, choisies, non déduites d'un usage.

**Preuves.** Tests nouveaux : Gateway application +8 (10 → 18 : sans confiance l'en-tête n'est jamais lu, y compris pour `nil` ; depuis un proxy déclaré, le client est la première adresse qui n'en est pas un — y compris plusieurs lignes d'en-tête, ports, crochets ; depuis un pair non déclaré l'en-tête est ignoré, avec les bornes exactes des réseaux ; tout doute retombe sur le pair, bornes de 32 sauts comprises et un en-tête de 100 000 éléments ; clés normalisées, zone, IPv4-mappée ; configuration acceptée ; **23 formes douteuses refusées** ; défauts des limiteurs = ce qu'ils ont toujours fait) ; Gateway interfaces +5 (34 → 39 : chaque client a son seau derrière un proxy déclaré, et pas sans lui — le défaut mesuré en ADR-0014 —, deux adresses d'un même /64 sont un client, rien ne se forge ni depuis un pair non déclaré ni à gauche de l'adresse du proxy, plusieurs lignes d'en-tête, le budget de `POST /sessions` reste celui de l'utilisateur, un Gateway construit à la main ne fait confiance à personne et `nil` ne fait pas oublier ce qui était déclaré) ; intégration +4 (33 → 37, sur processus réels, **dont un attaquant qui se connecte depuis `127.0.0.2` en écrivant l'adresse d'un autre** : il épuise sa propre rafale, pas celle du propriétaire de l'adresse, qui passe par le proxy ; configuration douteuse qui arrête le Gateway ; annonce du démarrage vraie ; limites réglées qui s'appliquent, avec des valeurs différentes des défauts).

**66 mutations, 65 détectées et 1 équivalente** (sauvegardes uniques par mutation, restauration vérifiée par `cmp`, `-timeout 60s`) : première adresse de l'en-tête prise pour le client, en-tête lu de n'importe quel pair, jamais lu, élément illisible sauté, bornes de sauts décalées ou absentes, lignes lues dans le désordre ou une seule, IPv6 en adresse complète ou en /56 ou /72, IPv4-mappée non ramenée, réseau de longueur 0 accepté (aussi sous sa forme mappée), bits d'hôte acceptés, entrée vide sautée, zone acceptée, défauts et bornes changés (huit constantes), un limiteur qui emprunte les défauts d'un autre, taux « par seconde », limiteur du login ou des requêtes facturé sur `RemoteAddr`, en-tête non transmis ou autre en-tête lu, câblage de la configuration (rafale et débit de chaque limiteur, bornes, minimum, annonce du démarrage). **Cinq survivantes à la première passe** : quatre étaient de vraies lacunes (la lecture de plusieurs lignes d'en-tête n'était testée ni quand la dernière ligne n'est faite que de proxys ni au niveau HTTP ; une adresse de pair écrite sans port n'était testée que pour l'IPv4, où le résultat est le même ; un réglage de débit était testé **avec sa valeur par défaut**, donc non discriminant) — comblées puis rejouées ; la cinquième (« une confiance `nil` répond oui ») est **équivalente** : tous les éléments sont alors sautés et la clé reste celle du pair, c'est observablement le même résultat.

**Ce que cela ne fait PAS :**
1. **Traefik n'a pas été essayé.** Les tests jouent le proxy ; le réglage `forwardedHeaders` de l'arête est un prérequis documenté, non vérifié. L'algorithme est choisi pour ne pas en dépendre (que le proxy écrase l'en-tête ou y ajoute son pair, la clé est la même), mais cela reste à voir sur un vrai déploiement.
2. **Rien ne change tant que l'opérateur ne règle pas `TRUSTED_PROXY_CIDRS`.**
3. **La confiance est celle de l'opérateur** : un réseau trop large laisse tout hôte qu'il contient choisir sa clé (seule la longueur 0 est refusée) ; un proxy qui n'ajoute pas l'adresse qu'il voit rend l'en-tête forgeable à travers lui.
4. **Une adresse n'est pas une personne** : un NAT partage un seau ; qui possède beaucoup d'adresses a beaucoup de seaux — **une force brute distribuée n'est pas bornée**, et aucune limite par compte n'est ajoutée.
5. **Par processus** : N réplicas, N fois le budget ; un redémarrage rend un seau neuf.
6. **Les refus par adresse ne sont ni audités ni journalisés par le Gateway.**
7. **Le protocole PROXY** n'a pas été essayé ; **les défauts et bornes n'ont pas été éprouvés sur un usage réel**.

## Un budget par identité sur les actions de session qui écrivent à chaque appel : `approve`, `reject`, `connect` (ADR-0016)

Suite directe d'ADR-0014, qui avait consigné « seul `POST /sessions` est couvert » ; j'avais proposé d'étendre le budget à `approve`, `reject`, `connect`, `terminate` et à la liste des demandes en attente. Bony Kiss a répondu « Go pour la prochaine étape » puis « Continuer » ; l'ADR est marqué « Accepté » sur ces réponses, sans validation plus détaillée — c'est une décision de conception que l'on peut renverser. **Elle n'étend pas tout ce que j'avais proposé** : la mesure a montré que deux des cinq routes n'en ont pas besoin, et je l'ai dit avant de coder.

**Ce qui a été mesuré avant de décider** (lecture du Broker, puis preuve sur processus réels) :
- `approve` et `reject` : un refus « qui dit quelque chose de l'appelant » écrit un **événement d'audit à chaque tentative**, après un appel à l'Authorization Service. Témoin sur cinq processus réels, **sans budget** : 6 approbations refusées + 6 rejets refusés = **12 événements d'audit**.
- `connect` : pour le demandeur d'une session active, un scope du Vault, un ticket du proxy et un événement d'audit **à chaque appel**. Pour un autre appelant : un refus sans écriture.
- `terminate` : une écriture **une fois** par session. Les lectures (`GET /sessions/{id}`, l'enregistrement, la liste des demandes en attente) : **aucune écriture** ; la liste coûte un appel à l'Authorization Service par compte distinct en attente.
- L'attaquant réaliste n'est pas « n'importe qui » : un refus de création ne révèle pas l'identifiant de la session, il faut en détenir une. C'est un titulaire de jeton qui a un droit — un compte compromis.

**Ce qui est livré.**
- **Le budget suit le coût** : `approve`, `reject`, `connect`. Pas `terminate` (jusqu'à ADR-0017), pas les lectures.
- **Un seul seau par utilisateur pour les trois routes**, **distinct** de celui de `POST /sessions` : changer de route ne donne pas de budget neuf ; et avoir trop demandé ne fait pas perdre le droit de se connecter à une session accordée, en urgence surtout.
- **Clé = l'identité vérifiée** (jamais l'adresse ni le corps), compte pris **avant** que le Broker soit appelé : une action refusée par le budget n'atteint ni le Broker, ni le Vault, ni le proxy, et n'écrit **rien**. Un `405` ou un `404` ne coûte rien.
- `SESSION_ACTION_BURST` (défaut **10**, de 1 à 1000) et `SESSION_ACTION_RATE_PER_MINUTE` (défaut **6**, de 1 à 600) ; pas d'« illimité » ; valeur invalide fatale en nommant la variable ; un Gateway construit à la main applique les défauts ; annonce au démarrage sur sa propre ligne (« approve, reject, connect, terminate: at most N at once per user … »).
- **`429` avec un `Retry-After` vrai**, message distinct (« too many session actions from this user … ») ; **une ligne de journal par utilisateur et par épisode**, jamais le jeton ; rien dans l'audit. Aucun changement du Broker ni du schéma.

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **`terminate` et les lectures ne sont pas couverts** (`terminate` l'est depuis ADR-0017, qui le fait écrire à chaque appel) : ils n'écrivent pas à chaque appel ; les limiter freinerait des interfaces qui interrogent l'état. À reconsidérer si une mesure montre une charge de lecture sur l'Authorization Service.
2. **Un seau pour les trois routes**, et non un par route (changer de route donnerait un budget neuf) ni un partagé avec `POST /sessions`.
3. **Mêmes défauts que `POST /sessions` (10 puis 6 par minute)**, choisis, **non mesurés sur un usage réel**.
4. **Le jeton est pris avant de savoir ce que le Broker dira** : un `connect` d'un autre utilisateur, qui ne ferait aucune écriture, coûte quand même un jeton. C'est le prix d'un compte fait avant tout travail.
5. **Les refus du budget ne sont pas audités** (un événement par refus recréerait le flux d'écritures borné) : ils sont dans le journal du Gateway.

**Preuves.** Tests nouveaux : Gateway application +1 (18 → 19 : défauts, bornes et unités du limiteur d'actions) ; Gateway interfaces +9 (39 → 48 : rafale puis refus pour chacune des trois routes avec le Broker qui ne voit jamais les refusés ; un seul seau pour les trois ; distinct du budget de `POST /sessions` **dans les deux sens** ; par utilisateur et non par adresse ni par session ; seules les trois routes sont comptées — `DELETE`, lectures, `405`, `404` ne le sont pas ; `Retry-After` vrai et seau qui se reforme ; Gateway construit à la main strict et `nil` qui ne le désactive pas ; une ligne de journal par épisode, qui nomme son budget, sans jeton ; la réponse du Broker relayée telle quelle) ; intégration +2 (37 → 39, sur processus réels : **le témoin sans budget** — 12 événements d'audit pour 12 refus — puis, avec une rafale de 3, **8 approbations ne laissent que 3 événements** et les 5 autres sont des `429` ; `reject` et `connect` refusés ensuite par le même seau sans atteindre le Broker ; un autre utilisateur a son propre seau, et son `connect` est compté comme les autres (`[403 403 403 429]`) ; lectures, liste et `terminate` non ralentis ; avec `SESSION_ACTION_RATE_PER_MINUTE=60`, `Retry-After` vaut 1 et attendre 1,15 s suffit ; limites invalides fatales ; annonce du démarrage vraie, et **chaque budget se règle sans déplacer l'autre**).

Un test existant a dû changer : les vérifications de l'annonce du démarrage du budget de `POST /sessions` cherchaient « at most 10 » dans toute la sortie, et la nouvelle ligne contient le même libellé : elles nomment maintenant leur ligne (« POST /sessions: at most … »). Aucun autre test d'intégration n'a été gêné par le budget : la suite complète passe sans relever aucune variable.

**44 mutations, 43 détectées et 1 équivalente** (sauvegardes uniques par mutation, restauration vérifiée par `cmp`, `-timeout 60s`) : défauts et maxima changés, budget d'actions qui emprunte les défauts du login, `terminate`, lecture d'une session, liste, enregistrement comptés à tort, `connect` / `approve` comptés avant la méthode (un `405` coûterait) ou **après** la réponse du Broker (les refus écriraient), un seau par route, un seau pour tout le monde, clé = nom d'utilisateur ou session, budget de `POST /sessions` partagé dans un sens ou dans l'autre, libellé, `Retry-After` décalé ou absent, statut 503, une ligne de journal par refus, jeton dans le journal, burst du mauvais budget dans le message, Gateway construit à la main laxiste, `nil` qui remplace le budget, setter sans effet, câblage de la configuration (rafale et débit, minimum, maximum, variable du budget voisin lue à la place, annonce permutée ou sans les noms de routes). **Une seule passe, aucune survivante à corriger, sauf une équivalente** : « le budget d'actions emprunte les défauts de `POST /sessions` » (A6) : les valeurs sont identiques aujourd'hui, aucun test ne peut distinguer les deux jeux de constantes. Que cette passe n'ait rien trouvé ne prouve pas l'absence de lacune : les mutations sont celles que j'ai imaginées, après avoir écrit les tests.

**Ce que cela ne fait PAS :**
1. ~~`terminate` n'a toujours ni contrôle d'appartenance ni politique propre~~ — **levé par ADR-0017** (voir la section suivante) ; le budget n'y changeait rien, et `terminate` rejoint maintenant ce seau.
2. **Les lectures ne sont pas limitées par identité** : seule la limite par adresse les borne ; la liste peut coûter un appel à l'Authorization Service par compte distinct en attente.
3. **En urgence, un jeton volé pèse plus** : qui détient celui d'un approbateur ou d'un demandeur peut épuiser son budget d'actions pendant l'incident. Le remède est de révoquer le jeton.
4. **Un utilisateur légitime très actif est ralenti** : plus de 10 actions d'un coup ou 6 par minute en continu, toutes sessions confondues. Les valeurs ne sont pas mesurées sur un usage réel.
5. **Par processus** : N réplicas, N fois le budget ; un redémarrage rend un seau neuf.
6. **Les refus du budget ne sont pas dans l'audit**, seulement dans le journal du Gateway.

## Mettre fin à une session : son demandeur ou une autorité déclarée, et au nom de celui qui le demande (ADR-0017)

Suite de la limite consignée par ADR-0014 et ADR-0016 (« `terminate` n'a ni contrôle d'appartenance ni politique propre »). Bony Kiss a répondu « Go pour la prochaine étape » puis « Continuer » à ma proposition ; l'ADR est marqué « Accepté » sur ces réponses, sans validation plus détaillée — le choix des règles ci-dessous est le mien et peut être renversé.

**Ce qui a été mesuré avant de décider** (lecture du code, puis test d'attaque sur processus réels, **rouge avant le correctif**) :
- Le Gateway relayait `DELETE /sessions/{id}` sans dire qui appelait ; `TerminateSession(ctx, id)` ne recevait aucun appelant. Bob (rôle `sre`, aucune politique) terminait la session d'Alice : **`200`**. Une session inconnue donnait **`409`**, pas `404`.
- L'événement d'audit `session.terminate` avait pour auteur `sess.RequestedBy` : la trace disait que le **demandeur** avait mis fin à sa session, même quand quelqu'un d'autre l'avait fait.
- Ce que `terminate` fait vraiment : il change l'enregistrement du Broker, donc empêche un **futur** `connect`. Le proxy n'expose que `establish-session` : **pas de route de révocation** — une connexion SSH déjà ouverte et un ticket déjà émis ne sont pas coupés avant leur expiration.
- `GET /sessions/{id}` renvoie n'importe quelle session (demandeur, compte, justification) à tout jeton valide (sondé avec un rôle `nobody` : `200`) — **non corrigé ici ; traité par ADR-0019** (section plus bas).

**Ce qui est livré.**
- **Qui** : le demandeur, toujours et sans politique ; ou une politique sur `session-terminate:account:{accountId}` (refusée par défaut ; préfixe distinct de `vault:`, `breakglass:`, `breakglass-approve:`). Approuver une urgence n'est pas terminer une session ; `platform-admin` n'y suffit pas.
- **Au nom de qui** : le Gateway construit `{callerId, actorRoles}` à partir du jeton vérifié, le corps du client est écarté ; sans `callerId`, `403`.
- **Ordre** : session (`404`) → appelant (`403`, quel que soit l'état) → état (`409`) ; Authorization injoignable : `503`, rien n'est terminé.
- **Audit** : l'acteur est l'appelant ; refus = `session.terminate` en échec sous son nom ; succès après l'action, au mieux ; `404`/`409` n'écrivent rien. Passage à `terminated` par comparaison-échange (`SaveIfStatus` depuis `active`).
- **Budget** : `DELETE` rejoint le seau d'actions d'ADR-0016, avant le Broker, après la vérification de la méthode ; la lecture reste gratuite. Annonce au démarrage : « approve, reject, connect, terminate: at most N … one budget for the four ».
- Aucun changement de schéma ni de proto (`TerminateSessionRequest` portait déjà `RequestContext`).

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Le demandeur peut toujours terminer sa session, sans politique** ; pour les autres, une politique **déclarée** (pas de rôle en dur).
2. **Une ressource à part** (`session-terminate:account:`), plutôt que de réutiliser `breakglass-approve:` : deux pouvoirs distincts.
3. **`403` pour un appelant sans droit, quel que soit l'état** de la session (il n'apprend rien de l'état) ; `404` seulement si la session n'existe pas.
4. **Le succès est audité après l'action, au mieux** : un audit en panne ne garde pas une session ouverte (c'est l'inverse d'un octroi, ADR-0011) — mais un refus reste audité.
5. **`terminate` rejoint le budget d'actions** : ses refus écrivent maintenant un événement d'audit à chaque tentative, donc il écrit à chaque appel.
6. **Aucune politique n'est créée par défaut** : après cette étape, seul le demandeur peut terminer tant que l'opérateur n'a pas écrit `session-terminate:account:…`.

**Preuves.** Tests nouveaux : Broker application +12 (71 → 83 : demandeur sans politique et sans appel à Authorization, refus audité sous le nom de l'appelant, autorité qui termine et que l'audit nomme, les autres politiques ne sont pas celle-ci, sans appelant, session inconnue, appelant avant état, session expirée, Authorization en panne, audit en panne, base en panne, course perdue) ; Broker interfaces +4 (19 → 23 : le corps du Gateway et rien d'autre, codes et qui peut, `503` sans la cause **et cause dans le journal**, Authorization interrogée avec les rôles du corps, la ressource du compte et l'action) ; Gateway interfaces +6 (48 → 54 : le Broker reçoit qui demande et avec quels rôles, pas le client ; sans jeton rien n'atteint le Broker ; un seul seau ; `Retry-After` vrai ; seau propre à l'utilisateur ; lecture et mauvaise méthode gratuites ; l'ancien test « seules les routes qui écrivent sont comptées » a été renommé) ; intégration +1 (39 → 40 : huit sous-tests sur processus réels, dont corps forgé, approbateur sans politique de terminaison, autre compte, double terminaison, refus jusqu'au budget : `[403 403 429 429 429 429]` et **2** événements d'audit).

Tests existants qui ont dû changer, par construction : la signature de `TerminateSession` (appels des tests du Broker), le test qui affirmait que `DELETE` n'est **pas** compté (renommé, `DELETE` retiré de la liste des routes gratuites), `brokerTerminateSession` de l'intégration (envoie `{callerId, actorRoles}` comme le Gateway) et le sous-test d'intégration d'ADR-0016 sur `DELETE` (attend maintenant `429`).

**53 mutations, toutes détectées** (sauvegardes uniques, restauration vérifiée par `cmp`, `-timeout 60s`) : appelant absent accepté, demandeur interrogé quand même, Authorization jamais interrogée, rôles perdus, ressource d'un autre pouvoir (`vault:`, `breakglass-approve:`, `breakglass:`), ressource `*` ou la session au lieu du compte, Authorization injoignable qui laisse passer ou qui devient un refus, état avant appelant, session inconnue en `409`, base en panne en `404`, session expirée vue active, session non active terminée, acteur de l'audit = demandeur (succès et refus), refus non audité ou audité comme un succès, succès non audité ou audité comme un échec, audit en panne qui refuse, événement émis avant la comparaison-échange, noms d'événements changés, comparaison-échange remplacée par une écriture simple, mauvais statut attendu, course perdue non signalée, date de terminaison perdue, statut `expired` au lieu de `terminated`, rôles ou appelant perdus au HTTP du Broker, corps illisible pris pour un appelant, codes `401`/`400`/`500`/`200` au lieu de `403`/`409`/`404`/`503`, cause renvoyée au client ou non journalisée, `DELETE` non compté ou compté **après** le Broker ou au seau de `POST /sessions`, lecture comptée, corps du client relayé, nom d'utilisateur au lieu de l'identifiant, rôles non envoyés ou ceux d'un administrateur, méthode changée, méthodes inconnues relayées. **46 d'emblée ; 3 survivants réels** — l'action passée à Authorization (**ignorée** par le service d'autorisation : le test épingle ce que dit le Broker), les rôles perdus entre le HTTP du Broker et le service, la cause du `503` non journalisée — comblés par deux tests ; **4 mutations qui ne compilaient pas** réécrites puis détectées. Rejeu des 43 mutations d'ADR-0016 contre les tests mis à jour (la mutation « `terminate` compté » est devenue le comportement voulu ; ajout de « l'annonce ne nomme pas `terminate` ») : 42 détectées, 1 équivalente (A6, déjà consignée).

**Ce que cela ne fait PAS :**
1. ~~**Terminer ne coupe pas une connexion déjà ouverte ni un ticket déjà émis**~~ — **levé par ADR-0018** (section suivante) : le proxy coupe et jette avant que le Broker marque la session terminée.
2. ~~**`GET /sessions/{id}` reste ouvert à tout utilisateur authentifié** (demandeur, compte, justification) : décision à prendre — qui peut **lire** une session.~~ — **levé par ADR-0019** (section plus bas).
3. **Un `platform-admin` sans politique ne peut plus terminer la session d'un autre** (le `docs/administration/audit-and-compliance.md` documente la politique à créer) ; une politique `session-terminate:account:*` est large par construction.
4. **La terminaison en masse est ralentie** par le budget d'actions (10 d'un coup, puis 6 par minute) ; `SESSION_ACTION_BURST` se règle.
5. **Le service d'autorisation ignore le champ `action`** : la décision se fait sur la ressource seule. Rien de nouveau, mais à savoir avant d'écrire une politique qui compterait dessus.
6. **Une autorité de terminaison compromise coupe ce qu'elle veut sur ses comptes** ; le remède est de réduire ses politiques et de révoquer le jeton.

## Rendre la terminaison réelle côté proxy (ADR-0018)

Suite de la première limite d'ADR-0017 (« terminer ne coupe pas la connexion ouverte »). Bony Kiss a répondu « Go pour la prochaine étape » à ma proposition ; l'ADR est marqué « Accepté » sur cette réponse, sans validation plus détaillée — les choix ci-dessous sont les miens et peuvent être renversés.

**Ce qui a été mesuré avant de décider** (test d'intégration sur processus réels, **rouge avant le correctif**) : l'opérateur ouvre un shell, le demandeur appelle `DELETE /sessions/{id}` → `200`, session `terminated` — et le shell reste ouvert (le test échouait à sa première assertion, « la session n'a pas été coupée » ; les assertions suivantes — ticket non consommé, mémoire de la révocation — n'étaient pas atteintes avant le correctif).

**Ce qui est livré.**
- **Ordre** : le Broker fait **révoquer au proxy d'abord**, puis change son enregistrement (`SaveIfStatus`, inchangé). Le proxy qui ne confirme pas ⇒ `503`, rien n'est terminé, `session.terminate` en échec sous le nom de l'appelant dans l'audit ; le même appel rejoué aboutit. Jamais d'appel au proxy pour une terminaison refusée, d'une session inconnue, non active, expirée, ou quand Authorization ne répond pas.
- **Route** : `POST /internal/v1/revoke-session` `{session_id, ttl_seconds}` sur le proxy SSH, **Broker seul** (ADR-0010). `200` si plus rien n'est ouvert, `503` sinon (attente ≤ 5 s), `400`, `405`, idempotente.
- **Registre** `proxycore.LiveSessions` (connexions ouvertes + mémoire des révocations, **un verrou**) partagé entre la route et `Listener.Serve` : `Begin` refuse atomiquement une session révoquée ; `Serve` enregistre **avant** l'admission, l'audit et le credential ; `relayCtx` dérive de `liveCtx` ; la connexion cible est fermée à l'annulation (`context.AfterFunc`, y compris pendant la poignée de main SSH). Sans registre, une session ne démarre pas (`ErrNotRevocable`, `503`).
- **Révoquer** = se souvenir (temps restant + 1 min, plafond 7 jours, comparé en secondes avant conversion), signaler, jeter les tickets non utilisés, attendre. `establish-session` refuse une session révoquée (`409`) avant d'interroger l'enregistreur, puis reprend le ticket si une révocation l'a croisé.
- **Audit** : le proxy émet `session.revoked` (succès) par connexion coupée, puis `session.terminate` (succès) ; un arrêt du proxy n'est pas une révocation. **Opérateur** : « openbastion: session ended because it was terminated. » — pas par qui.

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Mode strict seulement** : proxy injoignable ⇒ on ne peut pas terminer (`503`). Un `PROXY_REVOCATION=best_effort` rouvrirait le mensonge « terminé » pendant qu'une connexion tourne ; je ne l'ai pas ajouté.
2. **Proxy d'abord, enregistrement ensuite** : si le proxy a coupé et que l'enregistrement échoue, la session est coupée mais encore marquée `active` — le bon sens de l'erreur.
3. **Appel direct plutôt qu'événement sur le bus** : l'appel répond « a-t-on coupé ? », une diffusion non.
4. **Le message de l'opérateur ne dit pas qui** a terminé.
5. **Mémoire des révocations en mémoire** : un redémarrage l'oublie, sans danger (le Broker n'émet plus de ticket).

**Preuves.** Tests nouveaux : `pkg/proxycore` +24 (65 → 89 : registre — coupe toutes les connexions d'une session et elles seules, refus d'une session révoquée jusqu'à l'échéance, mémoire jamais raccourcie / prolongée / balayée, `Wait`, `End`, `OpenConnections`, `RevokedUntil`, course enregistrement/révocation 500 fois sous `-race` ; `Serve` — coupe du relais, session terminée jamais démarrée et rien d'extrait pour elle, coupe pendant l'extraction du credential, entre l'extraction et le relais, sans registre, session avec échéance, coupe après l'échéance, arrêt du proxy ≠ révocation, révocation qui n'attend pas l'audit) ; ssh-proxy infrastructure +4 (19 → 23 : tickets d'une session et elle seule, session inconnue, ticket utilisé, concurrence) ; ssh-proxy interfaces +9 (6 → 15 en comptant les règles d'appelants : route de révocation, 400/405, idempotence, `503` si une connexion ne se ferme pas, durée et plafond de la mémoire, débordement, sans registre, `establish-session` refusé / en vol) ; ssh-proxy sshcodec +1 (13 → 14 : coupe pendant la poignée de main) ; Broker application +7 (83 → 90 : ordre proxy puis enregistrement, marge exacte, date au moment de l'enregistrement, proxy jamais appelé pour une terminaison non faite, échec audité sous le nom de l'appelant — demandeur et autorité —, rejeu après panne, coupe sans enregistrement) ; Broker infrastructure +6 (42 → 48 : client HTTP de la révocation) ; Broker interfaces +1 (23 → 24 : `503` sans la cause, cause dans le journal) ; intégration +1 (40 → 41 : `session_revocation_test.go`, sur processus réels, **rouge avant le correctif**) et des appels forgés ajoutés à `mtls_flow_test.go` (Vault, Gateway compromis, outil d'exploitation → `revoke-session` ; Vault et proxy SSH → `DELETE /sessions/{id}`).

Tests existants qui ont dû changer, par construction : le test d'intégration d'ADR-0017 (proxy de substitution qui enregistre les révocations ; une terminaison refusée n'y touche pas), **`TestPostgresFlow_SessionSurvivesSessionBrokerProcessRestart`** (trouvé par la vérification complète, pas par la série sans base : il termine une session sur un Broker sans proxy ; proxy de substitution), les tests HTTP du proxy (`newServer` donne un registre au serveur), la fixture `fakeProxyClient` du Broker.

**96 mutations, toutes détectées** : ordre (proxy jamais appelé / appelé après l'enregistrement / appelé pour une terminaison refusée, non active ou sans droit), marge absente ou nulle, temps restant faux, échec non audité / audité en succès / sous le nom du demandeur / ignoré (échec ouvert) / en conflit, client (tout statut accepté, chemin, méthode, arrondi, plancher, identifiant, en-tête), route du proxy (mémoire oubliée aussitôt, tickets non jetés, attente omise, `200` malgré une connexion qui se ferme, validations, méthode, débordement, plafond, durée, refus d'`establish-session` absent ou unique, ticket non repris, sans registre, mauvaise session), règles d'appelants (Gateway, tout le monde, Vault, règle absente, toute méthode), registre (refus absent, signal absent ou de mauvaise cause, mauvaise session, mémoire raccourcie / jamais écrite / éternelle / non balayée / non prolongée, comptes, `End`, verrou), `Serve` (registre absent, erreur de refus, coupe pendant l'extraction ou avant le relais non vue, non auditée, credential non purgé, fin du relais non signalée, succès de `terminate`, coupe prise pour une échéance, contexte du relais ou de l'échéance, connexion non enregistrée, arrêt pris pour une révocation), codec (connexion cible non fermée à l'annulation), message de l'opérateur (absent, qui l'a décidé, celui de l'échéance), câblage du proxy (registre absent ou distinct). Série finale : 96 sur 96 ; rejeu des 53 mutations d'ADR-0017 : 53 sur 53. Un test qui compare à la constante qu'il teste ne prouve rien : la marge de révocation est désormais écrite en dur dans l'attendu (21 min pour 20 min restantes).

Vérifié sur le code final (`grep -c '^--- PASS'`, pas estimé) : 501 unitaires sans base (46 ignorés), 547 avec ; 52 PostgreSQL ; 35 d'intégration sans base (6 ignorés), 41 avec ; `-race` propre (unitaires et intégration).

**Ce que cela ne fait PAS :**
1. **Plusieurs réplicas du proxy SSH** : tickets, connexions et mémoire sont dans le processus ; la révocation n'atteint que l'instance que le Broker connaît. **Ne pas déployer plusieurs réplicas** (`docs/deployment/high-availability.md`).
2. **Les octrois de portée du Vault ne sont pas révoqués** : le proxy abandonne le jeton avec le ticket (usage unique, réservé à l'identité du proxy).
3. **Proxy en panne ⇒ on ne peut pas terminer** (mode strict).
4. **Une révocation pendant la poignée de main vers la cible** ferme cette connexion ; le proxy ne peut pas faire mieux sans contexte dans la bibliothèque SSH.
5. ~~**`GET /sessions/{id}` reste ouvert à tout utilisateur authentifié** (limite d'ADR-0017, inchangée).~~ — **levé par ADR-0019** (section suivante).
6. **Le nombre de révocations mémorisées n'est borné que par leur expiration.**

## Qui peut lire une session (ADR-0019)

Suite du constat voisin laissé par ADR-0017 et reporté par ADR-0018 (« `GET /sessions/{id}` reste ouvert »). Bony Kiss a répondu « Go pour la prochaine étape » à ma proposition ; l'ADR est marqué « Accepté » sur cette réponse, sans validation plus détaillée — les règles ci-dessous sont **mes choix**, qu'il peut renverser.

**Ce qui a été mesuré avant de décider** (lecture du Gateway et du Broker, puis test d'attaque sur processus réels, **rouge avant le correctif : 4 affirmations sur 6 en échec**) :
- Le Gateway relayait `GET /sessions/{id}` tel quel ; `GetSession(ctx, id)` ne recevait aucun appelant. `nobody` (aucun rôle, aucune politique) obtenait **`200`** avec le demandeur, le compte, la justification et l'échéance de la session d'un autre.
- La **justification d'une urgence en attente** était lisible par n'importe quel porteur de jeton, alors que la liste d'ADR-0012 la cache à qui ne peut pas la décider : filtrer la liste n'avait aucun sens tant que la lecture directe restait ouverte.
- L'ancien gestionnaire répondait **`404` à toute erreur du store** : une base muette disait « session inconnue ».
- Dès que le Broker lit `callerId`/`actorRoles` dans la requête, un client qui les écrit lit comme n'importe qui : le Gateway doit les construire **et** écarter ceux du client, ensemble. Le test les forge.

**Ce qui est livré.**
- **Qui** : le demandeur, toujours et sans politique ni appel à Authorization ; la personne qui a décidé la session (`DecidedBy` = appelant), pour cette session ; ou une politique sur `session-read:account:{privilegedAccountId}` (action `session:read`, refusée par défaut, préfixe distinct de `vault:`, `breakglass:`, `breakglass-approve:`, `session-terminate:`).
- **Au nom de qui** : `forwardRead` du Gateway construit `?callerId=&actorRoles=` (rôles encodés) à partir du jeton vérifié ; la requête et le corps du client sont écartés. Les lectures restent hors du budget d'actions.
- **Ordre** : appelant vide `403` → session `404` → appelant `403` → Authorization (`503` pour un tiers, échec fermé). Refus **générique** : ni compte, ni demandeur, ni justification, ni état, ni la raison de l'Authorization Service (elle nomme le compte). Erreur du store qui n'est pas `ErrNotFound` → `503` (cause dans le journal du Broker).
- **Une lecture n'écrit rien** : ni audit (pas même un refus), ni `Save` (prouvé avec un store qui compte ses écritures). *Amendé par ADR-0020 (section suivante) : une lecture servie n'écrit toujours rien ; le refus de politique est audité, dans une limite.*

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Qui lit** : demandeur + décideur + une politique de lecture déclarée. Un approbateur qui n'est ni l'un ni l'autre est refusé (la liste d'ADR-0012 est son outil).
2. **Une ressource à part** (`session-read:account:`) plutôt que de réutiliser `breakglass-approve:` ou `session-terminate:` : trois pouvoirs distincts.
3. **Un refus de lecture n'est pas audité** : sinon tout porteur de jeton aurait une écriture à volonté dans la trace signée (le problème d'ADR-0014/0016). **Coût déclaré** : une sonde d'identifiants n'est visible nulle part (le Gateway ne journalise pas les requêtes). Alternative décrite dans l'ADR : auditer les refus avec un budget d'échecs par identité.
4. **`404` pour un identifiant inconnu** (aléatoire sur 64 bits, comme ADR-0017), plutôt qu'un `403` partout.
5. **Aucune politique n'est créée par défaut** : après cette étape, seuls le demandeur et le décideur lisent tant que l'opérateur n'a pas écrit `session-read:account:…` pour ses auditeurs. **Changement visible.**

**Preuves.** Tests nouveaux : Broker application +14 (90 → 104 : demandeur sans politique et sans appel à Authorization, politique sur le bon compte avec les rôles de l'appelant, refus sans fuite — la raison d'Authorization comprise —, les autres politiques ne lisent pas, compte voisin refusé, décideur de cette session seulement, requérant exact, ordre, Authorization muette, base muette, une lecture n'écrit rien — audit, enregistrement et store compté —, échéance lue sans être écrite), Broker interfaces +6 (24 → 30 : l'appelant est la requête du Gateway et rien d'autre, codes et qui peut, refus sans rien de la session, Authorization interrogée avec les rôles de la requête sur le compte de la session, `503` sans la cause et cause dans le journal, une lecture ne change rien), Gateway interfaces +6 (54 → 60 : le Broker reçoit qui lit et avec quels rôles et pas le client, rôles encodés, sans jeton rien n'atteint le Broker, ce que le Broker répond est relayé tel quel, `502` sans adresse, lecture hors budget), intégration +1 (41 → 42 : le test d'attaque sur processus réels, six affirmations, et quatre lectures forgées dans la table d'attaque mTLS — Vault, proxy SSH, outil d'exploitation, enregistreur — plus le Gateway servi pour le demandeur).

Tests existants qui ont dû changer, par construction : la signature de `GetSession` (appels des tests du Broker), les `GET` des tests HTTP du Broker (ils nomment maintenant qui lit : `?callerId=alice`), `brokerGetSession` de `postgres_flow_test.go` (lit en tant que le demandeur, `it-user1`), et la vérification finale de la table mTLS, qui lisait la session par le Gateway sans nommer personne : elle lit désormais avec le jeton de l'opérateur, par le vrai Gateway. L'ancre de la mutation G4 d'ADR-0017 (« lire est compté ») visait l'ancien relais brut du `GET` : réalignée sur `forwardRead`.

**65 mutations** : garde de l'appelant, ordre, correspondance **exacte** du demandeur (casse, préfixe, espaces) et du décideur, ressource, compte, action et rôles de la question posée à Authorization, panne d'Authorization (accordée, refusée, « introuvable »), fuites du message de refus (raison, compte, demandeur), erreur du store, écritures et audit d'une lecture, codes et cause du gestionnaire HTTP, source de l'identité du Gateway, requête du client, encodage, méthode, budget, et règles mTLS. 58 détectées d'emblée ; **4 survivantes réelles** — un demandeur reconnu par préfixe de nom (R10), la raison de l'Authorization Service recopiée dans le refus (R22, le test ne contrôlait pas ce texte), une lecture qui ré-enregistre l'enregistrement tel quel (U3, invisible par comparaison : il a fallu un store qui compte les écritures), et le retrait de la garde « décideur vide » (R7) — dont **3 closes par des tests** et **1 équivalente** : cette garde est redondante tant que l'appelant vide est refusé en premier ; elle reste en défense en profondeur. **2 mutations ne compilaient pas** (P1, E1 : `roles` devenait inutilisé) : réécrites. La série finale donne 64 sur 64 hors l'équivalente ; régression : les 96 mutations d'ADR-0018 donnent 96 sur 96 et les 53 d'ADR-0017 donnent 53 sur 53 (G4 réalignée).

Vérifié sur le code final (`grep -c '^--- PASS'`, pas estimé) : 527 unitaires sans base (46 ignorés), 573 avec ; 52 PostgreSQL ; 36 d'intégration sans base (6 ignorés), 42 avec ; `go build`, `go vet` et `gofmt -l` propres ; `-race` propre (unitaires et intégration).

**Ce que cela ne fait PAS :**
1. ~~**Un refus de lecture ne laisse aucune trace** (ni audit ni journal).~~ **Levé par ADR-0020** (section suivante), dans une limite.
2. **`404` pour un identifiant inconnu** révèle qu'il n'existe pas (identifiants à 64 bits aléatoires).
3. **Une politique `session-read:account:*` est large** et lit les justifications d'urgence de tous les comptes qu'elle couvre.
4. **Lire une session n'est pas lire ce qui s'y est tapé** : le Command Recorder garde son rôle auditeur.
5. **Les octrois du Vault ne sont toujours pas révoqués, le proxy SSH est toujours en instance unique, le mode de révocation est toujours strict** (ADR-0018, inchangé).

## Auditer les refus de lecture (ADR-0020)

Suite directe de la limite n° 1 d'ADR-0019 (« un refus de lecture ne laisse aucune trace »), que cet ADR désignait comme la première à lever. Bony Kiss a répondu « Go pour la prochaine étape » à ma proposition ; l'ADR est marqué « Accepté » sur cette réponse, sans validation plus détaillée — les règles ci-dessous sont **mes choix**, qu'il peut renverser.

**Ce qui a été mesuré avant de décider** (tests écrits d'abord, **rouges avant** : un unitaire, un sur processus réels) : trois refus de Bob sur la session d'Alice laissent trois `403` et **zéro** événement `session.read`, aucune ligne de journal. Et ce qu'ADR-0016 a mesuré pour `approve` et `reject` vaut ici : auditer chaque refus sans borne, c'est une écriture à volonté dans la trace signée pour tout porteur de jeton (douze refus, douze événements). L'événement et sa borne vont ensemble.

**Ce qui est livré.**
- **Un événement** `session.read`, `resource_type=session`, `resource_id` = la session, `success=false`, écrit pour le **refus de politique** seulement (le `403` d'un appelant nommé, sur une session qui existe, après un « non » de l'Authorization Service). **L'auteur est l'appelant que le Gateway a vérifié** — jamais `sess.RequestedBy`, jamais une valeur de la requête du client (un test forge `?callerId=<le demandeur>&actorRoles=…`).
- **Un budget par identité** (`RefusalBudget`, `refusal_budget.go`, seau à jetons) dans le Broker : rafale `SESSION_READ_AUDIT_BURST` (10, de 1 à 1000), puis `SESSION_READ_AUDIT_RATE_PER_MINUTE` (6, de 1 à 600) ; invalide ⇒ le Broker s'arrête en nommant la variable ; pas d'« illimité » ni de « désactivé » ; un Broker construit à la main a le budget strict. La clé est l'**identité**, pas la session. Mémoire bornée (un seau revenu plein est oublié, avec une marge pour l'arrondi flottant), horloge qui recule sans effet (la référence n'avance que vers l'avant).
- **La réponse ne dépend jamais du budget** : le refus est identique que l'événement soit écrit, supprimé ou perdu par une panne de l'audit (au mieux, comme ADR-0017 ; ce n'est pas « enregistrer ou refuser », ADR-0008). Une ligne de journal **par épisode** quand un budget est épuisé, une ligne avec la cause quand l'audit est en panne. `404`, `503`, appelant vide et lecture servie n'écrivent rien et ne dépensent aucun jeton.
- Le Gateway ne change pas ; OpenAPI, `docs/api/grpc/README.md` et les guides disent le nouveau comportement.

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Auditer le refus** (et non le laisser sans trace, ni le journaliser seulement) : la sonde devient visible là où l'on cherche les tentatives.
2. **Un budget par identité**, 10 puis 6 par minute : des défauts stricts **choisis**, pas dérivés d'un usage réel. Réglables.
3. **Le refus ne dépend pas de l'audit** : lire n'engage à rien enregistrer ; faire d'une panne de l'audit une panne des lectures pénaliserait le demandeur.
4. **Pas d'événement de synthèse** à la fin d'un épisode : le nombre exact de refus supprimés n'est pas enregistré.
5. **Pas d'audit des lectures servies** aux titulaires de politique : décision d'une autre nature (volume, sens de « lire » pour un auditeur). *Repris par ADR-0021 (section suivante).*
6. **Un limiteur de plus** dans le Broker plutôt qu'un partage avec celui du Gateway (paquet `internal` d'un autre module, et il répond autre chose : un délai de reprise).

**Preuves.** Tests nouveaux : Broker application +22 (104 → 126 : le seau — rafale, débit et unités, plafond même avant le balayage, isolation par identité, premier refus non écrit, valeurs non positives, mémoire bornée, seau non rempli gardé par le balayage, horloge qui recule sans donner ni prendre, concurrence — et le service — événement au nom de qui a demandé, rien pour ce qui n'est pas un refus, budget par défaut strict et réglable, refus identique budget épuisé, audit en panne, une ligne de journal par épisode, horloge du service), Broker interfaces +3 (30 → 33 : l'événement sous le nom de l'appelant de la requête, ce qui n'est pas un refus n'écrit rien, même réponse quel que soit le budget), intégration +2 (42 → 44 : sur processus réels, onze refus de Mallory sur deux sessions, tous `403`, **trois** événements ; Bob garde son budget ; la requête forgée ne choisit pas l'auteur ; Alice, Carol et un `404` n'écrivent rien ; la chaîne d'audit se vérifie ; la configuration invalide arrête le Broker, les bornes passent, la ligne de démarrage dit le budget appliqué). Tests existants adaptés : l'ancien test « une lecture n'écrit rien, pas même un refus » est réécrit pour ADR-0020 (par construction) ; l'espion de `record_or_refuse_test.go` garde le type de ressource.

**81 mutations** sur le seau (arithmétique, plafond, unités, isolation, premier refus, balayage et marge, valeurs non positives, horloge, verrou), le service (nom, type, auteur, ressource et succès de l'événement, clé du budget, refus identique, audit en panne, lignes de journal, horloge, budget par défaut) et la configuration (noms des variables, bornes, défauts, ligne de démarrage, arrêt sur valeur invalide) : 73 détectées d'emblée, **4 survivantes réelles** (seau non plafonné, plafond relevé d'un, seau à moitié rempli supprimé par le balayage, horloge qui recule qui prend des jetons) closes par **3 tests**, **2 qui ne compilaient pas** (réécrites et détectées), **2 équivalentes** documentées (l'arrondi de `RatePerMinute` ; la marge du balayage) : 79 sur 79 hors équivalentes. Rejeu : ADR-0019 64 sur 64 (+ l'équivalente déjà documentée), ADR-0017 53 sur 53, ADR-0018 96 sur 96 (la reprise après qu'un processus du sandbox a été tué en cours de mutation — le fichier muté restauré depuis HEAD, vérifié — donne 15 + 81).

Vérifié sur le code final (`grep -c '^--- PASS'`, pas estimé) : 552 unitaires sans base (46 ignorés), 598 avec ; 52 PostgreSQL ; 38 d'intégration sans base (6 ignorés), 44 avec ; `go build`, `go vet` et `gofmt -l` propres ; `-race` propre (unitaires et intégration).

**Ce que cela ne fait PAS :**
1. **Le nombre exact de refus supprimés n'est pas enregistré** : on sait qu'un budget est épuisé et quand, pas combien d'essais ont suivi.
2. ~~**Une lecture servie à un titulaire de politique n'est pas auditée** : on voit qui est refusé, pas qui a lu.~~ **Levé par ADR-0021** (section suivante).
3. **Chaque refus interroge l'Authorization Service**, budget épuisé ou non : le budget borne ce qu'on écrit, pas ce qu'on interroge.
4. **Un jeton volé épuise le budget de son titulaire** (même limite qu'ADR-0016).
5. **Par processus** : *N* répliques, *N* fois la borne ; valeurs par défaut non mesurées sur un usage réel.
6. **Les octrois du Vault ne sont toujours pas révoqués, le proxy SSH est toujours en instance unique, le mode de révocation est toujours strict** (ADR-0018, inchangé).

## Enregistrer avant de servir une lecture à un titulaire de politique (ADR-0021)

Suite directe de la limite n° 2 d'ADR-0020 (« on voit qui est refusé, pas qui a lu »), que cet ADR désignait comme la suivante à lever. Bony Kiss a répondu « Go pour la prochaine étape » à ma proposition ; l'ADR est marqué « Accepté » sur cette réponse, sans validation plus détaillée — les règles ci-dessous sont **mes choix**, qu'il peut renverser.

**Ce qui a été mesuré avant de décider** (tests écrits d'abord, **rouges avant** : trois unitaires, et **5 sous-cas sur 7** du test sur processus réels) : Carol (rôle `auditor`, politique `session-read` sur le compte) lit la session d'Alice — `200`, avec la justification, le compte et le demandeur — et l'espion d'audit n'a vu **zéro** événement ; dix-sept lectures de suite, zéro ; et avec l'Audit Service rendu muet (l'espion répond `503`), Carol reçoit **toujours `200`** avec tout. Lu dans le code : `CreateSession` et l'approbation d'une urgence échouent déjà **fermés** quand l'événement ne s'écrit pas (« a grant nobody could record is not made », `docs/deployment/high-availability.md` §1) ; seule la lecture, qui accorde une connaissance, ne l'était pas. Vérifié aussi : la liste des demandes en attente (ADR-0012) et la lecture des enregistrements du Command Recorder (qui n'a aucun client d'audit) ne sont **pas** auditées — non traitées ici.

**Ce qui est livré.**
- **Un événement** `session.read`, `resource_type=session`, `resource_id` = la session, **`success=true`**, auteur = l'appelant vérifié par le Gateway (jamais le demandeur, jamais la requête du client), pour la lecture servie **sur la force d'une politique** (le chemin « oui » de l'Authorization Service) — pas pour le demandeur ni le décideur.
- **Écrit avant de servir ; sans lui, rien n'est servi** : `ErrUnavailable` (`503`), ni `ErrForbidden` ni `ErrNotFound` ; le message du service porte la cause (« recording the read: … ») pour que le gestionnaire HTTP l'écrive au journal, jamais au client. Le Gateway relaie le `503` ; il ne change pas.
- **Pas de budget** : un budget qui supprime un événement est une lecture que personne ne peut prouver. Le budget d'ADR-0020 est une autre chose : une lecture servie n'en dépense aucun jeton et un budget épuisé ne la fait pas taire.
- **Asymétrie voulue** : ce qui réduit un accès (terminer, un refus de lecture) reste au mieux ; ce qui accorde — session, approbation, connaissance — est fermé.
- Tests existants changés par construction : 4 unitaires/HTTP et 1 sous-cas d'intégration d'ADR-0020 (« une lecture servie n'est pas un événement »), qui comptaient comme « refus » tout `session.read` ; ils distinguent maintenant les refus (`success=false`) des lectures servies (`success=true`).

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Fermé, pas « au mieux »** : une panne de l'Audit Service rend la lecture d'un auditeur indisponible (le prix, y compris pour enquêter sur la panne). L'alternative « au mieux » laisse la divulgation continuer sans trace au pire moment.
2. **Pas de budget, pas de regroupement** : un événement par lecture servie, borné seulement par la limite par adresse du Gateway (ADR-0015). Le regroupement par lecteur et par session sur une fenêtre est repoussé (il perd des relectures alors que l'état change).
3. **Le demandeur et le décideur ne sont pas tracés** : rien de nouveau ne leur est divulgué ; un décideur qui perd son rôle relit sans trace.
4. **Un `503`, pas un `429`** : un code de plus pour une lecture serait pire qu'un volume.
5. **La liste des demandes en attente et la lecture des enregistrements restent hors de cet ADR** (le Recorder n'a pas de client d'audit).

**Preuves.** Tests nouveaux : Broker application +7 (126 → 133 : événement au nom de qui a lu, requérant et décideur sans événement ni dépendance de l'audit, un événement par lecture quelle que soit la quantité, le budget des refus indépendant, lecture non servie sans son événement et servie une fois l'audit revenu, un refus reste au mieux, rien d'autre n'est une lecture servie), Broker interfaces +2 (33 → 35 : l'événement sous le nom de l'appelant de la requête à chaque fois, `503` sans cause ni session avec la cause dans le journal, le demandeur lit toujours et un refus reste `403`), intégration +1 (44 → 45 : sur processus réels, la lecture de Carol laisse **un** événement sous son nom **à l'instant où la réponse arrive**, jamais sous celui d'Alice ni de la requête forgée ; dix-sept lectures, dix-sept événements ; Alice, trois lectures, aucun ; audit en panne : Carol `503` sans la justification, le compte, le demandeur ni l'identifiant, Alice `200`, Bob `403`, aucun événement pendant la panne ; audit revenu : la lecture de Carol est servie et laisse un événement ; la chaîne d'audit se vérifie). L'espion d'audit sait tomber en panne (`setDown`).

**23 mutations** (événement absent, panne ignorée / rendue en refus / en « introuvable », cause ou session dans le message, écriture en arrière-plan, nom, type, ressource, issue et auteur de l'événement, qui est enregistré — requérant, décideur, refus, Authorization muette, session absente, appelant sans nom —, budget de refus dépensé ou consulté, refus rendu strict) : les 23 sont tuées. Rejeu : ADR-0020 79 sur 79 hors 2 équivalentes ; ADR-0019 64 sur 64 hors 1 équivalente (R7, le garde du décideur vide, inatteignable tant que le refus de l'appelant vide tient) ; ADR-0017 53 sur 53 ; ADR-0018 96 sur 96. **Un incident à signaler** : la liaison de l'ordinateur à la session a tué la série de rejeu en cours (ADR-0019 coupée au 10ᵉ mutant, un fichier muté laissé en place) ; j'ai restauré le fichier depuis la sauvegarde d'avant mutation, vérifié que le diff ne contient que le bloc d'ADR-0021 (8 lignes), et relancé les séries concernées, détachées du shell.

Vérifié sur le code final (`grep -c '^--- PASS'`, pas estimé) : 561 unitaires sans base (46 ignorés), 607 avec ; 52 PostgreSQL ; 39 d'intégration sans base (6 ignorés), 45 avec ; `go build`, `go vet` et `gofmt -l` propres ; `-race` propre (unitaires et intégration).

**Ce que cela ne fait PAS :**
1. **Une panne de l'Audit Service rend la lecture d'un auditeur indisponible** (le prix choisi).
2. **Chaque lecture écrit, sans regroupement** : un titulaire de politique compromis remplit la trace de lectures vraies à la borne de la limite par adresse ; valeurs non mesurées sur un usage réel.
3. **Le demandeur et le décideur ne sont pas tracés.**
4. **L'événement ne dit ni ce qui s'affichait ni le compte**, et peut précéder une réponse perdue.
5. **La liste des demandes en attente (ADR-0012) et la lecture des enregistrements (Command Recorder) divulguent toujours sans événement** — la seconde est la plus lourde : ce sont les commandes tapées.
6. **Chaque refus interroge toujours l'Authorization Service** (ADR-0020, inchangé) ; budget des refus par processus.
7. **Les octrois du Vault ne sont toujours pas révoqués, le proxy SSH est toujours en instance unique, le mode de révocation est toujours strict** (ADR-0018, inchangé).

## Auditer la lecture des enregistrements du Command Recorder (ADR-0022)

Suite de la limite d'ADR-0021 (« la lecture des enregistrements divulgue sans événement — la plus lourde : ce sont les commandes tapées »). Bony Kiss a demandé « Continuer le développement » sur cette étape, proposée par le rapport précédent ; l'ADR est marqué « Accepté » sur cette demande, sans validation plus détaillée — les choix ci-dessous sont les miens et peuvent être renversés.

**Ce qui a été mesuré avant de décider** (test sur processus réels, **rouge avant le correctif** : 5 sous-cas sur 7 en échec) : Carol, titulaire de `recording:session:*`, lit `cat /etc/shadow` et `mysql -u root prod_customers` : `200`, **zéro** événement ; dix-sept lectures : zéro ; l'Audit Service en panne : `200` avec les commandes. Le Gateway ne transmettait au Recorder que les rôles, pas l'utilisateur ; le Recorder n'avait pas de client d'audit, et l'Audit Service refusait `command-recorder` sur `emit-event` (règle et test). En lisant le code : une Authorization muette se lisait `403`, et une erreur du store traversait le Gateway dans le corps du `500`.

**Ce qui est livré.**
- **Événement** `recording.read`, `resource_type=session`, `resource_id`=la session, `success=true`, auteur = l'utilisateur que le Gateway a vérifié ; **une par page servie**, page vide comprise ; **écrit avant de servir**, et **sans lui, rien n'est servi** (`503`) ; pas de budget.
- **Ordre** : appelant vide `403` → Authorization `403` / `503` (muette : n'est plus un `403`) → store `500` → audit `503` → servi. Le store est lu avant l'écriture, pour ne jamais écrire une lecture qu'une base en panne empêche ; un refus n'écrit rien.
- **Gateway** : `?callerId=` construit d'après le jeton vérifié, celui du client écarté (seuls `page` et `pageSize` sont recopiés). Proto : champ additif `actor_user_id = 5` dans `GetCommandRecordingRequest` (`docs/api/grpc/README.md` recopié).
- **Recorder** : `AUDIT_URL` (défaut `127.0.0.1:8082`, client mTLS épinglé à `audit-service`, aucun réglage pour s'en passer ; `make run-command-recorder` le passe) ; `503` et `500` au corps générique, cause au journal (« reading the recording of session … for user … not done: … »).
- **Audit Service** : `POST /audit/v1/emit-event` nomme `command-recorder` (cette méthode seulement).

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Une action distincte** (`recording.read`) sur la **ressource `session`**, plutôt que `session.read` ou une ressource `recording`.
2. **Un événement par page**, sans détail de page (le port d'audit n'a pas de champ de détail).
3. **Store lu avant l'écriture de l'événement.**
4. **Une Authorization muette est un `503`**, plus un `403` (le test existant `TestGetRecording_FailsClosedWhenAuthorizationIsUnreachable` attendait `ErrForbidden` : il encodait la confusion panne/refus que le commentaire de `statusFor` dénonçait ; il attend maintenant `ErrUnavailable`, toujours sans rien servir).
5. **Les refus ne sont pas audités** (pas de budget ADR-0020 côté Recorder).

**Deux changements d'environnement, sans rapport avec la sécurité**, nécessaires dans ce codespace (Go 1.27.1, `GOPATH=/go`, pas de PostgreSQL installé) :
- `buildEnv` des tests d'intégration transmet désormais `GOPATH` : il ne passait que `PATH` et `HOME`, et le cache de modules n'est pas toujours `$HOME/go` (ici `/go`) — sans cela aucun binaire ne se compilait (`module lookup disabled by GOPROXY=off`). Vide = défaut de Go, donc sans effet dans le sandbox d'origine.
- `TestSessionRoutes_OnlyKnownRoutesReachTheBroker` (Gateway) échouait **avant mon changement** (vérifié en le lançant sur le code d'origine) : le `ServeMux` de Go 1.27 répond `307` à un `POST` sur un chemin non canonique, là où le test attendait `301`. Ce que le test protège — la requête n'atteint pas le Broker — n'a pas changé ; il accepte maintenant l'une ou l'autre redirection.
- PostgreSQL 16 pour les tests : conteneur Docker local `postgres:16` (`docker run … -p 127.0.0.1:5432:5432`), à la place du `service postgresql start` de `settings.md` §7, qui n'existe pas ici.

**Preuves.** Test sur processus réels `test/integration/recording_read_test.go` (sept sous-cas, rouge avant : cinq en échec). Tests nouveaux : Command Recorder application +6 (12 → 18), infrastructure +1 (18 → 19 : client d'audit), interfaces +2 (~~1 → 3~~ 3 → 5 : les 2 tests d'appelants comptent aussi — corrigé à ADR-0024) ; tests existants changés : Gateway (le `callerId` du client écarté, celui du jeton transmis), règles d'appelants de l'Audit Service (`command-recorder` autorisé sur `emit-event`, refusé ailleurs), le test d'Authorization muette du Recorder (voir choix 4), et tous les tests d'intégration qui démarrent le Recorder reçoivent un `AUDIT_URL` (`TestPostgresFlow_RecordingSurvivesCommandRecorderProcessRestart` appelle le Recorder en direct et nomme maintenant un lecteur, comme le Gateway ; il a été trouvé par `make test-postgres`, pas par la série sans base). **32 mutations, toutes tuées** (détail dans ADR-0022). Vérifié sur le code final (`grep -c '^--- PASS'`, pas estimé) : 570 unitaires sans base (46 ignorés), 616 avec ; 52 PostgreSQL (`make test-postgres`, base PostgreSQL 16 dans un conteneur) ; 40 d'intégration sans base (6 ignorés), 46 avec ; `-race` propre sur les modules touchés et sur le test d'intégration nouveau ; `gofmt -l` vide sur les fichiers modifiés.

**Ce que cela ne fait PAS :**
1. **Une panne de l'Audit Service rend les enregistrements illisibles** (voulu, comme ADR-0021) ; le proxy continue d'enregistrer.
2. **Un refus de lecture d'un enregistrement n'est pas audité** : une sonde sur `recording:session:*` reste invisible.
3. **Le Recorder peut écrire dans la trace au nom de n'importe qui** s'il est compromis (événements non attribués par l'identité du certificat — limite connue, étendue à un troisième émetteur).
4. **L'événement ne dit ni la page ni le nombre de commandes servies.**
5. **Chaque page écrit, sans regroupement**, à la borne de la limite par adresse du Gateway.
6. **La liste des demandes en attente (ADR-0012) reste hors de la trace.**

## Auditer la liste des demandes en attente (ADR-0023)

Suite de la dernière limite d'ADR-0022 (« la liste des demandes en attente reste hors de la trace »). Bony Kiss a répondu « Go pour la prochaine étape » à ma proposition ; l'ADR est marqué « Accepté » sur cette réponse, sans validation plus détaillée — les choix ci-dessous sont les miens et peuvent être renversés.

**Ce qui a été mesuré avant de décider** (test sur processus réels, **rouge avant** : 5 sous-cas sur 8) : un approbateur liste les demandes — `200` avec la justification de l'urgence, **zéro** événement ; audit en panne — toujours `200` avec la justification. Le reste était déjà juste (appelant du jeton, appelant sans nom refusé, page vide, `503` sans liste partielle).

**Ce qui est livré.** Dans `ListPendingApprovals`, après la pagination : un `session.listed` en succès (ressource `session`, l'identifiant de la demande, auteur = l'appelant du Gateway) **par demande de la page servie**, écrits un par un **avant** de servir ; le premier qui échoue ⇒ `ErrUnavailable` (`503` générique déjà en place), rien n'est servi. Page vide : rien n'est écrit. Le Gateway, les schémas et le proto ne changent pas.

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Un événement par demande servie**, pas un par liste.
2. **Une action distincte** (`session.listed`), pas `session.read`.
3. **Une page vide n'écrit rien** et ne dépend pas de l'audit.
4. **Écritures séquentielles** (au plus 100 appels pour une page de 100), pas en parallèle.

**Preuves.** Test sur processus réels `test/integration/pending_list_read_test.go` (huit sous-cas) ; Broker application +5 (`pending_list_audit_test.go`). **14 mutations, toutes tuées** (détail dans ADR-0023). Vérifié sur le code final (`grep -c '^--- PASS'`) : 575 unitaires sans base (46 ignorés), 621 avec ; 52 PostgreSQL ; 41 d'intégration sans base (6 ignorés), 47 avec ; `-race` propre sur le Broker et les tests d'intégration de la liste ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. **Une panne de l'Audit Service cache les urgences en attente à leurs approbateurs** (la notification continue ; approuver dépend déjà de l'audit).
2. **Une interface qui interroge écrit un événement par demande et par interrogation**, sans regroupement.
3. **Écritures séquentielles** ; une panne au milieu d'une page laisse les premières demandes dans la trace sans qu'elles aient été vues.
4. **Le demandeur et le décideur d'une session ne sont toujours pas tracés quand ils la lisent** (ADR-0021, inchangé) ; les refus de lecture d'un enregistrement ne sont pas audités (ADR-0022, inchangé).

## Auditer les refus de lecture d'un enregistrement, et partager le seau à jetons (ADR-0024)

Suite de la limite d'ADR-0022 (« un refus de lecture d'un enregistrement n'est pas audité »). Bony Kiss a écrit « Tu peux poursuivre automatiquement sur les autres étapes » ; l'ADR est marqué « Accepté » sur cette consigne — les choix ci-dessous sont les miens et peuvent être renversés.

**Ce qui a été mesuré avant de décider** (processus réels, rouge) : un refus de politique ne laisse aucun événement ; l'identifiant de session du chemin n'était pas borné (257 octets : `200` vide et un événement pour un auditeur) ; l'Audit Service ne borne ni le corps ni les champs d'`emit-event` (lu dans le code).

**Ce qui est livré.**
- **Refus** : `recording.read` en échec, sous le nom de l'appelant vérifié, au mieux, dans un budget par identité (`RECORDING_READ_AUDIT_BURST` 10 de 1 à 1000, `RECORDING_READ_AUDIT_RATE_PER_MINUTE` 6 de 1 à 600, hors bornes fatal, annoncé au démarrage) ; même `403` quoi que disent le budget ou l'audit ; une ligne de journal par épisode.
- **Identifiant** : vide, plus de 256 octets ou pas UTF-8 ⇒ `400` « not a session id » (`domain.ErrNotASessionID`), avant toute question, sans événement.
- **`pkg/refusalbudget`** : le `RefusalBudget` du Broker déplacé (`git mv`, ses 13 tests avec lui), devenu `refusalbudget.Budget` ; module stdlib, ajouté au `go.work`, au `Makefile` (build, vet, test) et aux `go.mod` du Broker et du Recorder (`replace` local). Le Broker garde ses constantes publiques, qui renvoient au module ; son comportement ne change pas (125 tests du paquet `application` — 138 moins les 13 déplacés —, tous verts).

**Choix que j'ai faits et que Bony Kiss peut renverser :**
1. **Partager le seau dans un module** plutôt que le recopier.
2. **Les mêmes défauts qu'ADR-0020** (10 puis 6 par minute) et des variables propres au Recorder.
3. **Refuser (`400`) un identifiant impossible** plutôt que le tronquer ; cela change aussi la lecture servie d'ADR-0022 (un identifiant de 257 octets n'est plus une page vide).
4. **Ne pas borner l'Audit Service lui-même** dans cet incrément.

**Tests existants qui ont dû changer, par construction** : `TestGetRecording_ARefusalIsNotAServedRead` (ADR-0022) exigeait qu'un refus n'écrive rien ; il exige maintenant qu'un refus ne soit jamais écrit comme une lecture servie — ce que la règle amendée garde.

**Une erreur de ma part, corrigée** : la section d'ADR-0022 disait « Command Recorder interfaces +2 (1 → 3) » ; le paquet compte aussi les 2 tests d'appelants, c'était **3 → 5** (mesuré ici : 6 après le test ajouté par ADR-0024).

**Preuves.** `test/integration/recording_read_refusal_test.go` (deux tests : le parcours, sept sous-cas, et la configuration). Recorder application +6 (18 → 24), interfaces +1 (5 → 6). **25 mutations, toutes tuées** (une survivante réelle close par un test ; détail dans ADR-0024) ; rejeu d'ADR-0022 : 30 sur 30 applicables. Vérifié sur le code final : 582 unitaires sans base (46 ignorés), 628 avec ; 52 PostgreSQL ; 43 d'intégration sans base (6 ignorés), 49 avec ; `-race` propre (`pkg/refusalbudget`, Broker, Recorder, intégration des lectures) ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. **Le nombre exact de refus non écrits n'est pas enregistré.**
2. **Un jeton volé épuise le budget de son titulaire.**
3. **Chaque refus interroge l'Authorization Service** ; budget par processus.
4. **L'Audit Service ne borne toujours ni le corps ni les champs d'`emit-event`.**

## Borner ce que l'Audit Service prend dans la trace (ADR-0025)

Suite de la limite d'ADR-0024 (« l'Audit Service ne borne ni le corps ni les champs d'`emit-event` »), et de la policy §2.7 (« borne la taille des corps »). Pris sur la consigne « Tu peux poursuivre automatiquement » ; l'ADR est marqué « Accepté » sur elle — les choix sont les miens et peuvent être renversés.

**Mesuré avant** (processus réel, rouge) : corps de 1 Mio, action avec une espace ou des capitales, identifiant avec un saut de ligne, 257 octets — tous chaînés ; `GET` décodé ; messages du décodeur et du store renvoyés.

**Livré** : `validate` dans `AuditService.EmitEvent` avant tout verrou (action 1–64 `[a-z0-9_.]`, type 1–64 `[a-z0-9_]`, identifiant 1–256 et auteur 0–256 UTF-8 sans contrôle, `domain.ErrInvalidEvent`) ; `handleEmitEvent` : `POST` seulement, `MaxBytesReader` 16 Kio (`413`), `400` au message fixe ou nommant le champ, `500` générique et journalisé. Proto et `docs/api/grpc/README.md` : commentaires des bornes, aucun champ changé. Le Recorder (`usableSessionID`) refuse aussi un caractère de contrôle.

**Choix renversables** : un alphabet plutôt qu'une liste fermée d'actions ; refuser plutôt que tronquer ; ignorer (sans les stocker) les champs JSON inconnus.

**Preuves.** `test/integration/audit_bounds_test.go` (cinq sous-cas) ; Audit Service application +2 (5 → 7), interfaces +2 (1 → 3, avec les règles d'appelants). **24 mutations, toutes tuées** (deux survivantes closes par des tests ; détail dans ADR-0025). Vérifié : 586 unitaires sans base (46 ignorés), 632 avec ; 52 PostgreSQL ; 44 d'intégration sans base (6 ignorés), 50 avec ; `-race` propre ; `gofmt -l` vide.

**Trouvé pendant cet incrément, non corrigé ici :** `computeHash` concatène les champs **sans séparateur ni longueur** — un octet déplacé d'un champ au voisin laisse le hash inchangé, donc une modification rétroactive de cette forme n'est pas détectée ; et la chaîne n'a **pas de clé** : qui peut écrire en base peut recalculer toute la fin de la chaîne. Les documents affirmaient « toute altération d'un événement passé casse la chaîne » ; c'est faux dans ces deux cas. ADR-0026 traite le premier.

**Ce que cela ne fait PAS :**
1. **Un émetteur compromis écrit toujours des événements dans la forme, au nom de n'importe qui.**
2. **Le hash n'est pas canonique, et la chaîne n'a pas de clé** (voir ci-dessus).

## Un hash d'audit canonique et versionné (ADR-0026)

Suite du constat d'ADR-0025 (« `computeHash` concatène les champs sans séparateur »). Pris sur la consigne « Tu peux poursuivre automatiquement » ; l'ADR est marqué « Accepté » sur elle — les choix sont les miens et peuvent être renversés.

**Mesuré avant** (unitaire, rouge) : un octet déplacé entre deux champs voisins d'un événement stocké, sur les cinq frontières — 5 non détectés.

**Livré** : format 2 (étiquette `openbastion.audit.event.v2\x00`, chaque champ précédé de sa longueur sur 4 octets) pour tout événement écrit ; format 1 gardé pour vérifier ; `domain.Event.HashVersion` ; colonne `hash_version SMALLINT NOT NULL DEFAULT 1` ajoutée en place dans `001_init.sql` (additif, idempotent ; aucune table nouvelle, les `TRUNCATE` ne changent pas) ; `VerifyChain` refuse une version inconnue et une version qui recule. `docs/architecture/data-architecture.md` (colonne et rationale), `docs/security/`, README et ces notes corrigés : ils promettaient que « toute altération » est détectée.

**Choix renversables** : une longueur plutôt qu'un séparateur ; ne pas re-hacher l'histoire ; pas de clé dans cet incrément.

**Preuves.** `internal/application/canonical_hash_test.go` (+8 : les cinq frontières, nouveau format, chaîne héritée, versions qui reculent ou inconnues, version changée, vecteurs figés, pas de hash pour une version inconnue, hash vide) ; `TestPostgresStore_HashVersionRoundTrips` (PostgreSQL) ; `test/integration/audit_hash_format_test.go` (`TestPostgresFlow_…`, cinq sous-cas sur vraie base, mise à niveau en place). **14 mutations, toutes tuées** (trois survivantes closes par deux tests). Vérifié : 594 unitaires sans base (47 ignorés), 641 avec ; 54 PostgreSQL ; 44 d'intégration sans base (7 ignorés), 51 avec ; `-race` propre ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. **Les événements écrits avant restent au format 1**, sensibles au déplacement d'octets (asserté).
2. **La chaîne n'a pas de clé** : qui peut écrire en base peut recalculer toute la fin de la chaîne, et `verify-chain` la dira intègre.

## Une chaîne d'audit à clé, et l'émetteur de chaque événement (ADR-0027)

Bony Kiss a demandé les deux mécanismes contre la réécriture de la chaîne : une chaîne à clé (cet ADR) et un ancrage périodique hors de la base (ADR-0028). L'ADR est marqué « Accepté » sur cette demande ; les détails (format, identifiant de clé, rotation, émetteur dans le même format) sont mes choix et peuvent être renversés.

**Mesuré avant** (processus réel, vraie PostgreSQL, rouge) : une fin de chaîne réécrite et recalculée au format public — `200` ; démarrage avec base et sans clé.

**Livré** : format 3 (HMAC-SHA256, encadrement d'ADR-0026, émetteur et identifiant de clé couverts), seul format écrit ; `chain_keys.go` (`ParseChainKeys`, `RandomChainKeys`, `ChainKeyID`) ; `EmitEventAs` avec l'émetteur de `mtls.CallerFrom` ; `VerifyChain` par clé tenue ; colonnes `emitter` et `chain_key_id` ajoutées en place ; `AUDIT_CHAIN_KEY_HEX` obligatoire avec `DATABASE_URL`, `AUDIT_CHAIN_PREVIOUS_KEYS_HEX` pour la rotation. Guides Administrateur (configuration, sauvegarde, dépannage), PRA (la clé se sauvegarde à part), Sécurité, `docs/architecture/data-architecture.md` corrigés. Tests existants changés par construction : ceux d'ADR-0026 qui supposaient « le format courant est v2 », et les deux tests d'intégration qui démarrent l'Audit Service avec une base (ils fournissent maintenant une clé).

**Choix renversables** : HMAC plutôt qu'une signature asymétrique ; clé aléatoire en mémoire ; émetteur dans le même format.

**Preuves.** `test/integration/audit_chain_key_test.go` (`TestPostgresFlow_…`, quatre sous-cas) ; Audit Service application +7 (15 → 22), interfaces +1 (3 → 4), infrastructure : le test d'aller-retour relit aussi émetteur et clé. **21 mutations sur 21 tuées hors une équivalente** (une survivante close par un test). Vérifié : 602 unitaires sans base (47 ignorés), 649 avec ; 55 PostgreSQL ; 44 d'intégration sans base (8 ignorés), 52 avec ; `-race` propre ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. ~~**Une chaîne réécrite entièrement dans un format sans clé se vérifie** (ADR-0028 la trahit).~~ Refermé par ADR-0028 : `409` qui nomme l'ancre, sur processus réel.
2. ~~**La troncature de la fin de chaîne n'est pas vue par la clé seule** (ADR-0028, jusqu'à la dernière ancre).~~ Refermé par ADR-0028 jusqu'à la dernière ancre ; ce qui suit la dernière ancre reste exposé (ci-dessous).
3. **La clé est dans l'environnement du processus** ; une clé perdue rend l'histoire qu'elle a signée invérifiable.
4. **Pas de liste d'actions permises par émetteur.**

## Ancrer la tête de la chaîne d'audit hors de la base (ADR-0028)

Le second des deux mécanismes demandés par Bony Kiss. L'ADR est marqué « Accepté » sur cette demande ; le support (un fichier en ajout seul), la période par défaut et le format de l'ancre sont mes choix et peuvent être renversés.

**Mesuré avant** (processus réel, vraie PostgreSQL, rouge) : la chaîne entière réécrite depuis son premier événement au format v2 — `200` ; la fin de la chaîne coupée — `200` ; aucun fichier d'ancres demandé au démarrage.

**Un défaut trouvé en écrivant l'ancrage, avant de le livrer** : une ancre qui prenait la tête *telle que la base la donne* (`store.Last`) aurait validé une base falsifiée entre deux ancres. L'ancre nomme maintenant `tip`, le dernier événement que **ce processus** a écrit, avec le hash qu'il a calculé ; la base n'est lue qu'avant le premier ajout (un redémarrage).

**Livré** : `domain/anchor.go`, `application/anchors.go` (`Anchor`, MAC d'ancre étiqueté `openbastion.audit.anchor.v1`, `verifyAnchors`), `infrastructure/anchor_file.go` (`FileAnchorSink` : chemin absolu, 0600, ajout seul avec `fsync`, jamais recréé, ligne inconnue = erreur) ; `verify-chain` vérifie la chaîne contre ses ancres (`409` qui dit laquelle et pourquoi, `503` si elles sont illisibles) ; `AUDIT_ANCHOR_FILE` obligatoire avec `DATABASE_URL`, `AUDIT_ANCHOR_INTERVAL_SECONDS` (60 par défaut, 1 à 3600). Guides HA (Audit Service en instance unique, limite qui existait sans être écrite), Administrateur, PRA, Sécurité, `docs/architecture/data-architecture.md`, `architecture.md`, README. Tests existants changés par construction : les trois tests d'intégration qui démarrent l'Audit Service avec une base lui donnent un fichier d'ancres.

**Choix renversables** : un fichier plutôt qu'un service d'horodatage ou un stockage objet WORM (le port `AnchorSink` permet l'un ou l'autre sans toucher l'application) ; 60 s par défaut ; MAC sous la clé de chaîne plutôt qu'une clé à part.

**Preuves.** `test/integration/audit_anchor_test.go` (`TestPostgresFlow_TheChainIsAnchoredOutsideTheDatabase_ARewriteOrACutIsFound`, six sous-cas : configuration, réécriture entière, coupe, ancre modifiée, fichier disparu, une ancre par tête) ; Audit Service application +5 (22 → 27), infrastructure +4 (fichier d'ancres), interfaces +1 (4 → 5). **26 mutations : 24 tuées, 1 survivante équivalente (chemin vide) close par un test renforcé ; l'`fsync` retiré n'est observable par aucun test** (il ne se prouve qu'en coupant le courant). Vérifié : 612 unitaires sans base (47 ignorés), 659 avec ; 56 PostgreSQL ; 44 d'intégration sans base (9 ignorés), 53 avec ; `-race` propre ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. **Ce qui a été écrit depuis la dernière ancre peut être tronqué sans être vu** : la période est la fenêtre d'exposition.
2. **Qui écrit à la fois dans la base et dans le fichier d'ancres**, ou tient l'hôte de l'Audit Service (donc la clé), peut tout réécrire : la protection vaut la séparation des deux.
3. **Un fichier d'ancres vidé** (et non supprimé) ressemble à une installation neuve : seule une destination en ajout seul (WORM) l'empêche.
4. **L'Audit Service ne tourne qu'en une instance** : deux réplicas sur la même base feraient bifurquer la chaîne.

## Pas d'ORM (ADR-0029), et des migrations de schéma versionnées (ADR-0030)

Bony Kiss a choisi l'option A de l'analyse ORM (`docs/architecture/data-access-orm-analysis.md`) : l'accès aux données reste en `database/sql`, sans ORM (ADR-0029, Accepté). Il a ensuite donné son go pour ADR-0030. Deux règles ont été précisées avant le code, et l'ADR le dit : la clé de `schema_migrations` est `(component, version)` et le verrou est propre à chaque service, parce qu'en développement et en test **les six services partagent une seule base** — un fait du dépôt que le texte proposé ignorait.

**Mesuré avant** (rouge) : sur une base neuve, deux `psql` qui appliquent en même temps le schéma du Session Broker → l'un échoue dans 14 essais sur 20 ; puis sur processus réels, quatre Session Brokers démarrés ensemble, cinq tours → **15 réplicas sur 20 ne démarrent pas** (`postgres: pq: duplicate key value violates unique constraint "pg_type_typname_nsp_index"`, puis `log.Fatalf`).

**Livré** : `pkg/migrate` (nouveau module, bibliothèque standard seulement : `Load`, `Apply`, `LockKey`, `Result.Log`) ; dans les six services, `migrations.Files` (`embed.FS`, `*.sql`) remplace `migrations.InitSQL`, et `OpenPostgres` appelle `migrate.Apply` puis `res.Log`. `001_init.sql` n'a pas changé d'un octet : il est figé. `go.work`, `Makefile`, les sept `go.mod` concernés. `docs/architecture/data-architecture.md` (`schema_migrations`), guides Administrateur (§9 mise à jour, lire la version, revenir à un binaire précédent, trois lignes de dépannage), HA (réplicas qui démarrent ensemble), PRA (version des bases restaurées), Développeur, `.agents/architecture.md`, `.agents/tasks.md` §4 (le workflow « dans le même `InitSQL` » devient « une nouvelle migration numérotée »), README.

**Choix renversables** : migrations dans le binaire plutôt qu'un outil séparé ; une base plus récente que le binaire acceptée (avertissement) plutôt que refusée ; un verrou par service ; pas de migration descendante.

**Preuves.** `test/integration/schema_migrations_test.go` (processus réels : 20 réplicas sur 20 ; base d'avant ADR-0030 qui garde ses données et devient version 1 ; migration modifiée → refus de démarrer qui la nomme ; base plus récente → démarrage et `WARNING`) ; `test/integration/migrate_postgres_test.go` (6 tests PostgreSQL : 8 applicateurs × 20 tours sans échec, une fois et verrou relâché, six services qui créent la table ensemble, texte ou nom modifiés refusés, échec annulé et nommé, base en avance et services séparés) ; `pkg/migrate` 5 tests unitaires. **19 mutations : 18 tuées ; 1 équivalente (migration sur la connexion plutôt que la transaction, où `BEGIN` était déjà envoyé) remplacée par la vraie (aucune transaction), tuée par un test ajouté** (`TestPostgresMigrate_AMigrationAndItsRecordAreOne`). Vérifié : 617 unitaires sans base (47 ignorés), 664 avec ; 57 PostgreSQL ; 44 d'intégration sans base (17 ignorés), 61 avec ; `-race` propre sur `pkg/migrate` et les tests de migration et d'ancrage ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. **Pas de migration descendante** : revenir sur un schéma, c'est restaurer une sauvegarde.
2. **Une migration s'exécute en transaction** : pas de `CREATE INDEX CONCURRENTLY`.
3. **Une migration longue retarde le démarrage de tous les réplicas** du service, sous le verrou.
4. **Rien n'empêche d'écrire une migration non additive** : la règle « additive par défaut » est une règle de revue (`tasks.md` §4), pas un contrôle du code.
5. **Un schéma abîmé à la main n'est plus réparé au démarrage** (une table, une colonne ou un index supprimés) : la version 1 est enregistrée et n'est plus rejouée. Trouvé par la vérification complète : 25 tests PostgreSQL du Session Broker et un test d'intégration de l'Audit Service fabriquaient une « ancienne base » en retirant une colonne ou un index **sans** retirer la ligne de `schema_migrations` — ce qu'aucune vraie base d'avant ADR-0030 n'a. Ils retirent maintenant aussi cette ligne ; leurs affirmations n'ont pas changé.
6. Le partitionnement mensuel d'`audit_events` et `idempotency_keys` (`docs/architecture/data-architecture.md` §3) n'ont toujours pas d'équivalent dans le code ; ils ont maintenant une place (une migration numérotée).

## Pas de partitionnement d'`audit_events` (ADR-0031), la rétention d'abord (ADR-0032, proposé)

J'avais proposé comme étape suivante le partitionnement mensuel d'`audit_events` (`docs/architecture/data-architecture.md` §3). Je l'ai mesuré avant de l'écrire, sur PostgreSQL 16, dans un schéma jetable :
- `UNIQUE (id)` et `PRIMARY KEY (seq)` sont refusés sur une table partitionnée par `ts` ; avec `UNIQUE (id, ts)`, le même identifiant entre deux fois, dans deux mois ;
- une insertion hors de toute partition échoue, et l'audit est fail-closed ;
- la conversion prend 41 s par million d'événements, sous le verrou de migration ;
- `verify-chain` lit la chaîne 2,3 fois plus lentement (1,0 s → 2,3 s pour un million d'événements) ;
- et retirer une vieille partition casse la chaîne et les ancres, exactement comme retirer des lignes.

J'ai donc arrêté et demandé. Bony Kiss a choisi « la rétention d'abord » : ADR-0031 (Accepté) écarte le partitionnement ; ADR-0032 (**Proposé**, aucun code) conçoit une rétention par mois entiers vérifiés, archivés hors de la base, avec un point de contrôle sous la clé de chaîne ajouté au fichier d'ancres, d'où `verify-chain` repart. Deux documents étaient faux et sont corrigés (barrés) : le `docs/security/audit-integrity.md` (« archiver par partition plutôt que par ligne n'affaiblit pas la chaîne » — les deux la cassent ; et « la chaîne n'a pas de clé », périmé depuis ADR-0027) ; le `docs/architecture/data-architecture.md` dit maintenant que son DDL d'`audit_events` est une cible, pas le schéma réel. Le commentaire en tête de `001_init.sql` annonce encore le partitionnement : il **n'est pas corrigé**, parce que ce fichier est figé (ADR-0030, son checksum est en base) — c'est l'ADR qui fait foi.

## Une rétention de l'audit qui garde la chaîne vérifiable (ADR-0032)

Bony Kiss a donné son go pour ADR-0032, et demandé de continuer l'implémentation du MVP sans s'arrêter, sauf pour une validation. Trois précisions faites en écrivant le code, écrites dans l'ADR : `prev_hash` dans le point de contrôle (la série des points est chaînée) ; l'événement `audit.archived` écrit à la reprise s'il manque ; un lien (`link`) plutôt qu'un renommage pour mettre l'archive en place, parce qu'un renommage remplace un fichier existant.

**Mesuré avant** (rouge, sur `HEAD` dans un worktree jetable, processus réel, vraie PostgreSQL) : le service démarrait avec `AUDIT_ARCHIVE_DIR` seule (rien ne la lisait), et une chaîne de janvier et février 2025 restait en base — rien d'archivé en 10 s.

**Livré** : `application/archive.go` (`Archiver`, `WithArchive`, `ArchiveDue`, `checkpointMAC`, `startOfChain`, `checkpointsAgree`), `VerifyChain` qui repart du point de contrôle dont le `last_hash` est le `prev_hash` du premier événement ; `domain.Checkpoint`, `domain.ErrArchiveRefused` ; `infrastructure/archive_file.go` (`FileArchiver`) ; le fichier d'ancres lit et écrit des lignes `kind: checkpoint`, **les lignes d'ancre gardent leur format au caractère près** ; `Store.DeleteThrough` (mémoire, PostgreSQL : une transaction, le nombre exact ou rien) ; `main.go` (`AUDIT_ARCHIVE_DIR`, `AUDIT_RETENTION_MONTHS`, `archiveEvery`). `EmitEventAs` date l'événement avec l'horloge du service (`s.now`, `time.Now` en production) au lieu de `time.Now()` direct, pour les tests. Guides Administrateur (section rétention, sauvegarde, trois lignes de dépannage), PRA, Sécurité §9 et §12, `docs/architecture/data-architecture.md`, `architecture.md`, README.

**Choix renversables** : un mois civil comme unité ; une passe au démarrage puis toutes les heures ; les points de contrôle dans le fichier d'ancres ; l'archive en JSON lines.

**Preuves.** `test/integration/audit_retention_test.go` (`TestPostgresFlow_OldMonthsAreArchivedOutOfTheDatabase_AndTheChainStillVerifies` : huit configurations refusées ; deux mois archivés au démarrage, 3 et 2 événements, deux `audit.archived` de l'Audit Service, `verify-chain` `200` ; le premier événement restant supprimé → `409` ; le point de contrôle de février retiré → `409`) ; Audit Service application +15 (27 → 42), infrastructure +6 (dont 1 PostgreSQL : `DeleteThrough`). **31 mutations : 29 tuées (dont 3 par des tests ajoutés après coup), 1 équivalente retirée du code, 1 non prouvable** (relecture de l'archive). Vérifié : 637 unitaires sans base (48 ignorés), 685 avec ; 59 PostgreSQL ; 44 d'intégration sans base (18 ignorés), 62 avec ; `-race` propre sur l'Audit Service, `pkg/migrate` et les tests de rétention, d'ancrage et de migration ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. **Pas encore d'outil pour vérifier une archive hors ligne** (du `last_hash` du point de contrôle précédent au sien, avec la clé).
2. **Qui tient la clé peut écrire un point de contrôle** : même limite qu'ADR-0028.
3. **Un binaire d'avant ADR-0032 ne lit pas un fichier d'ancres qui contient des points de contrôle** (`409` « not an anchor »).
4. **Une horloge qui recule à cheval sur deux mois arrête l'archivage** (second segment du même mois refusé, « never overwritten ») — rien n'est perdu, rien ne part.
5. **Une archive détruite n'est plus consultable** ; sa destruction relève du stockage.

## Un déploiement `docker-compose` reproductible et le premier outil du CLI (ADR-0033)

Troisième critère de sortie du MVP (`docs/roadmap.md` §2), qui n'avait rien dans le dépôt. ADR « Accepté » sur la consigne de Bony Kiss de continuer l'implémentation du MVP ; les choix (une image, distroless, Compose plutôt que des binaires construits sur l'hôte, une cible SSH maison) sont renversables.

**Mesuré avant** : aucun `deploy/`, aucune image, aucun moyen de créer le premier utilisateur sans écrire une requête mTLS à la main (`POST /auth/v1/users` n'accepte que `admin-cli`, que rien ne portait).

**Livré** : `deploy/docker-compose/` (`Dockerfile`, `docker-compose.yml`, `init.sh`, `pki.sh`, `postgres-init.sh`, `README.md`) ; `cli/openbastion-cli` (nouveau module, stdlib + `pkg/mtls` : `user create`, `audit verify-chain`) ; `test/integration/cmd/demo-ssh-target` ; `test/integration/compose_test.go` ; `make test-compose` ; `go.work`, `Makefile`, `.dockerignore`. Guides Administrateur (§2 installation, §8 sauvegarde du `.env`), `.agents/architecture.md`, `.agents/settings.md` §7, `AGENTS.md`, README.

**Trouvé en chemin** :
1. **En le concevant** : monter le répertoire de certificats tel que `make pki` le produit aurait donné à chaque service la clé de l'autorité et celles des autres. L'autorité vit dans un volume monté par le seul job `pki` ; chaque service monte son sous-répertoire (`subpath`).
2. **En le lançant** : `authorization` est un mot réservé de PostgreSQL (`CREATE ROLE authorization` échoue, et les bases suivantes ne sont pas créées) — identifiants entre guillemets.
3. **En testant** : sonder la disponibilité par des connexions répétées épuise le budget de connexion par adresse de la Gateway (ADR-0014, 5 puis 1 par minute) — le test attend les lignes « listening ».
4. **Mon seuil deviné était faux** : « au moins 5 événements d'audit » ; le parcours en écrit **3** (`session.create`, `session.connect`, `recording.read`) — l'affirmation est maintenant cette suite exacte.
5. **Environnement** : dans ce codespace, deux conteneurs d'un même réseau Compose ne se joignent pas (une table `iptables-legacy` en `FORWARD DROP` qui n'accepte que `docker0`). Ma première tentative d'ajouter une règle a été refusée ; Bony Kiss l'a autorisée. Règle posée pour les tests (`-I FORWARD 1 -i br-+ -o br-+ -j ACCEPT`), **retirée ensuite** (`-D`), état d'origine vérifié.

**Preuves.** `TestCompose_TheMVPJourneyOnARealDockerComposeStack` (58 s, huit sous-cas) ; CLI : 2 tests unitaires (onze refus avant le réseau, pas d'appel sans mTLS). **11 contre-épreuves sur le déploiement, 11 tuées** (Recorder, Vault, Audit en mémoire ; clé de l'autorité aux services ; Authentication publié ; Gateway sans mTLS ; amorce de démonstration ; bases ouvertes à tous ; publication sur toutes les interfaces ; `init.sh` qui écrase ; `.env` lisible). Vérifié : 639 unitaires sans base (48 ignorés), 687 avec ; 59 PostgreSQL ; 63 tests d'intégration — 44 passent sans base (19 ignorés), 62 avec (1 ignoré : le test Compose, qui demande `COMPOSE_TEST=1` et passe à part, `make test-compose`) ; `-race` propre ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. **PostgreSQL en clair sur le réseau Compose** (`sslmode=disable`).
2. ~~**Images non épinglées par empreinte** : reproductible pour le code (`go.sum`), pas pour les images de base.~~ — fermé par ADR-0051.
3. **Une instance de chaque service** ; pas de Helm (`docs/development/repository-structure.md` §6 : cible, pas écrite).
4. **Le CLI ne fait que l'amorçage** ; politiques, comptes, sessions passent par l'API publique.
5. **Les certificats expirent après 720 h** si personne ne relance `up` (rien ne surveille l'échéance).
6. **L'amorce de démonstration de l'Authentication Service existe toujours hors Compose** (`demo-dba` / `demo-password` sans `SKIP_DEMO_SEED`) : Compose la coupe, le binaire la garde par défaut.

## Les expirations dans la trace : le Scheduler du MVP (ADR-0034)

Le Scheduler du MVP n'a qu'une tâche, l'expiration des sessions (`docs/roadmap.md` §2). Le proxy coupait déjà une connexion ouverte à l'échéance (`session.expire`) ; une session accordée et jamais connectée, ou une demande break-glass jamais décidée, expirait **sans trace**, et la base disait `active` pour toujours. Fait dans le Broker plutôt que dans un service à part (renversable : la tâche ne touche que ses lignes).

**Mesuré avant** (rouge, vrai Broker, vraie PostgreSQL) : `SESSION_EXPIRY_SWEEP_SECONDS=0` acceptée ; rien d'expiré en base en 10 s ; aucun événement.

**Livré** : `application/session_expiry.go` (`ExpireDue`, `ExpiryAuditGrace` 30 s, `ExpirySweepTimeout` 10 s) ; `ExpireDue`, `ExpiriesToAudit`, `MarkExpiryAudited` au port `SessionRepository` (mémoire et PostgreSQL) ; `migrations/002_session_expiry.sql` — **la première migration numérotée d'ADR-0030** ; `main.go` (`SESSION_EXPIRY_SWEEP_SECONDS`, `expireEvery`). `docs/architecture/data-architecture.md`, guides Administrateur et Sécurité, `architecture.md`, README.

**Deux défauts trouvés par les tests, avant de livrer** : `UPDATE … RETURNING` rend les lignes dans un ordre quelconque, le port promet l'échéance la plus proche d'abord (trié par une CTE) ; un service construit sans horloge faisait planter le Broker au premier balayage (`s.now` nil — c'est le test d'intégration qui l'a vu, un test unitaire le garde maintenant).

**Preuves.** `test/integration/session_expiry_test.go` (`TestPostgresFlow_SessionsPastTheirEndAreExpiredOnce_AndTheExpiryIsAudited`, cinq sous-cas) ; Broker application +4, infrastructure +3 (contrat mémoire et PostgreSQL, course de huit balayeurs sur 300 sessions). **12 mutations, 12 tuées.** Vérifié : 644 unitaires sans base (50 ignorés), 694 avec ; 62 PostgreSQL ; 64 tests d'intégration — 44 passent sans base (20 ignorés), 63 avec (le test Compose à part) ; `-race` propre sur le test d'expiration et celui des migrations. Le test d'ADR-0030 qui attendait « schema migrations [1] applied » attend maintenant `[1 2]` : changé par construction, et c'est la preuve que `002` s'applique à une base d'avant.

**Ce que cela ne fait PAS :**
1. **Une panne entre l'événement et sa marque peut doubler `session.expire`** (au moins une fois, voulu).
2. **L'expiration d'une demande n'est notifiée à personne** (le webhook d'ADR-0012 ne part pas).
3. **Entre l'échéance et le balayage**, la base dit encore `active` ; le Broker répond déjà `expired`.
4. **Le test Compose n'a pas été relancé** pour cet incrément (il demande la règle de pare-feu du codespace, retirée) ; rien de Compose n'a changé.

## La connexion fédérée OIDC (ADR-0035)

Bony Kiss a choisi la règle des rôles (une table déclarée des groupes vers les rôles) et une implémentation sans dépendance nouvelle (stdlib et `golang-jwt`). ADR-0007 (Keycloak comme IdP de plateforme) n'est pas contredit : l'Authentication Service est un client OIDC de n'importe quel fournisseur conforme, Keycloak compris, et reste le seul émetteur des jetons.

**Mesuré avant** (rouge, sur `HEAD` dans un worktree jetable) : une configuration OIDC à moitié faite était ignorée (le service démarrait), aucune route de connexion fédérée.

**Livré** : `internal/infrastructure/oidc_provider.go` (découverte, JWKS RSA ≥ 2048 et EC P-256, URL d'autorisation PKCE S256, échange du code avec le secret du client, vérification du jeton d'identité) ; `internal/application/oidc.go` (`StartOIDC`, `FinishOIDC`, `RoleMap`, `LoadRoleMap`) ; `domain.User` porte `IdentitySource`/`ExternalSubject`, `LoginAttemptRepository` ; magasins mémoire et PostgreSQL ; `migrations/002_oidc.sql` ; routes internes `/auth/v1/oidc/start|callback` (réservées à `api-gateway`) ; Gateway : `POST /auth/oidc/start`, `POST /auth/oidc/callback` dans le budget de connexion ; `main.go` (tout ou rien). OpenAPI, guides Administrateur (§6 et dépannage) et Sécurité, `docs/architecture/data-architecture.md`, `architecture.md`, `TRUNCATE` du `Makefile` et de `settings.md` (`oidc_login_attempts`), README.

**Trouvé en chemin** :
1. **Le magasin mémoire de l'Authentication Service rendait l'objet qu'il garde** : un appelant qui modifiait l'utilisateur lu modifiait le magasin, ce que PostgreSQL ne fait pas. Une mutation (« rôles non enregistrés à la connexion ») survivait grâce à lui. Il rend maintenant des copies.
2. **Une connexion fédérée prend deux fois dans le budget de connexion par adresse** (ADR-0014) : vu par le test, qui atteignait `429` au bout de trois connexions ; c'est voulu (les deux routes sont publiques), et écrit.
3. Mes premiers tests de l'application figeaient l'horloge à midi alors que le jeton se vérifie sur l'horloge réelle : le jeton « expirait » avant d'être lu. Corrigé dans le test.

**Preuves.** `test/integration/oidc_flow_test.go` (neuf sous-cas, fournisseur joué par le test, RS256 en stdlib) ; Authentication infrastructure +6 (client OIDC : jeton valide RS256 et ES256, **20 jetons forgés ou mal adressés refusés**, rotation et rythme de relecture des clés, PKCE et secret du client, fournisseur refusé ; PostgreSQL : comptes fédérés et 20 retours simultanés pour un seul `state`), application +6. **21 mutations, 21 tuées.** Vérifié : 655 unitaires sans base (51 ignorés), 706 avec ; 64 PostgreSQL ; 65 tests d'intégration — 44 passent sans base (21 ignorés), 64 avec (le test Compose à part) ; `-race` propre sur l'Authentication Service, la Gateway et le test OIDC ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. **Un rôle retiré chez le fournisseur reste dans le jeton OpenBastion jusqu'à son expiration** (1 h).
2. **Ni déconnexion fédérée, ni jeton de rafraîchissement** du fournisseur.
3. **Les connexions ne sont pas des événements d'audit** (locales non plus).
4. **La table des rôles n'est relue qu'au démarrage.**
5. ~~**Pas de page de retour** : `OIDC_REDIRECT_URL` doit être une page qui renvoie `code` et `state` à `/auth/oidc/callback` — ce sera l'Admin UI (incrément suivant).~~ **Levé par ADR-0036** : `/ui/oidc/callback`.
6. **Compose ne configure pas OIDC** (les variables et la table sont à ajouter au service `authentication`).

## L'Admin UI (ADR-0036)

Bony Kiss a choisi React, Vite et TypeScript, et avec eux les dépendances npm. L'interface ne parle qu'à l'API publique de la Gateway, qui la sert sous `/ui/` (même origine : aucune origine à ouvrir).

**Mesuré avant** : rien sous `web/` ni sous `/ui/` (`404`).

**Livré** : `web/admin-ui/` (connexion locale et OIDC avec la page de retour `/ui/oidc/callback`, comptes privilégiés, création de politiques, demandes d'urgence à décider, session par identifiant et terminaison, relecture d'un enregistrement) ; Gateway `internal/interfaces/ui.go` (`NewUIHandler`, `WithUI`) et `ADMIN_UI_DIR` ; image Compose avec une étape Node (`npm ci`) ; `make ui-test`, `make ui-build` ; README de l'interface, guides Administrateur et Sécurité, `architecture.md`, `AGENTS.md`.

**Mesures des dépendances** : 3 paquets à l'exécution (`react`, `react-dom`, `scheduler`), 94 avec les outils de construction et de test, versions exactes, `package-lock.json` commité ; `npm audit` : 0 vulnérabilité connue (30 octobre 2026). `jest-dom` n'a pas été pris : les tests comparent le texte.

**Trouvé en chemin** : `http.ServeFile` redirige `…/index.html` vers `…/` — la page est servie par `http.ServeContent`. Le test Compose a été relancé avec la règle de pare-feu du codespace, posée puis retirée comme la première fois.

**Preuves.** UI : 17 tests (Vitest) ; Gateway : 4 tests du service de `/ui/` ; Compose : l'interface servie avec ses en-têtes (105 s, avec ADR-0034 et ADR-0035 dans la pile). **12 contre-épreuves, 12 tuées.** Vérifié : 659 unitaires Go sans base (51 ignorés), 710 avec ; 64 PostgreSQL ; 65 d'intégration (64 avec la base, le test Compose à part — et passé, 105 s) ; 17 tests de l'interface (Vitest) ; `-race` propre ; `gofmt -l` vide ; `tsc --noEmit` propre.

**Ce que cela ne fait PAS :**
1. **Pas de test dans un vrai navigateur** (Playwright demanderait des navigateurs téléchargés) : jsdom et Go seulement.
2. **Recharger la page déconnecte** (jeton en mémoire, voulu).
3. **Pas de liste des politiques ni des événements d'audit** : l'API publique n'en a pas.
4. **Pas de traduction** : l'interface est en français.

## Constaté : la rotation d'un secret ne touche pas la cible

En faisant le point sur le périmètre MVP (`docs/roadmap.md` : « rotation manuelle et post-usage »), j'ai lu `VaultService.Rotate` : il tire un secret, l'enregistre comme nouvelle version — **et rien ne le pose sur la cible**. Aucun composant ne change un mot de passe sur une cible (`grep passwd chpasswd` : rien). Après une rotation, le Vault injecte un mot de passe que la cible refuse : **le compte devient inutilisable**. `post_use` et `scheduled` sont acceptés et enregistrés, et rien ne les exécute. `docs/administration/` présentait la rotation comme fonctionnelle.

Fait tout de suite : le bouton « Renouveler le secret » que l'Admin UI (ADR-0036) venait d'ajouter est **retiré** (un test vérifie qu'il n'y est plus) ; le `docs/administration/privileged-accounts.md` et `docs/security/known-limitations.md` disent la limite. ~~**Non fait** : appliquer la rotation sur la cible — une décision de conception (avec quel compte la cible est-elle modifiée, comment on sait que c'est fait, que faire d'une rotation à moitié faite), soumise à Bony Kiss.~~ **Refermé par ADR-0037** (section suivante) ; le bouton est revenu.

## La rotation atteint la cible (ADR-0037)

Bony Kiss a choisi le modèle du compte de réconciliation. Un défaut de plus trouvé en concevant : l'ancienne rotation remplaçait la version courante **avant** d'écrire la nouvelle, hors transaction — une panne entre les deux laissait un compte sans secret courant ; la version en attente et sa promotion en une transaction le ferment.

**Mesuré avant** (rouge, sur `HEAD`, huit processus réels et une vraie cible SSH) : après une rotation, l'ancien mot de passe ouvrait encore la cible, et la session suivante échouait ; sans compte de réconciliation et l'audit coupé : `202`.

**Livré** : Vault — `application/rotation.go` (`RotateAs`, `RotateAfterUse`, `settlePending`, `OnboardAccountWithReconciliation`, `SetReconciliationAccount`), `infrastructure/ssh_target.go` (`chpasswd`, `sudo -S`), `infrastructure/audit_client.go`, `migrations/002_rotation.sql`, magasins (version en attente, promotion en une transaction), routes (`reconciliationAccountId`, `actorId`, `/vault/v1/rotate-after-use` réservée au Broker), `AUDIT_URL` ; `golang.org/x/crypto` ajouté au module (même version et miroir que le proxy, `go.sum` régénéré par `go mod tidy`). Broker — `after_use.go` (terminaison et expiration d'une session accordée). Gateway — `actorId`. Audit — le Vault peut émettre. Admin UI — le bouton revient, avec le champ du compte de réconciliation. Compose — `AUDIT_URL` du Vault. OpenAPI, guides Administrateur (§4 et dépannage) et Sécurité, `docs/architecture/data-architecture.md`, `architecture.md`.

**Trouvé en chemin** : j'ai d'abord ajouté des lignes à `go.sum` à la main, ce que la politique interdit — rétabli, puis régénéré par `go mod tidy`. Le test Compose d'ADR-0033 échouait **une fois sur deux** : au redémarrage, la connexion ouverte par le test est coupée et le proxy écrit parfois `session.terminate` avant l'arrêt de l'audit ; l'affirmation exigeait une trace sans cet événement légitime — elle exige maintenant la trace d'avant intacte en tête et la nouvelle lecture en dernier (trois passes sur trois). Deux tests modifiés par moi lançaient l'Audit Service sur le port d'un autre processus.

**Preuves.** `test/integration/rotation_flow_test.go` (huit processus, cible SSH à mots de passe changeants : rotation manuelle, après usage, sans réconciliation, audit coupé, acteurs) ; Vault application +8, infrastructure +3 (dont 1 PostgreSQL) ; Broker +1 ; Admin UI +1. **17 mutations, 17 tuées.** Compose relancé (trois passes vertes, règle de pare-feu posée puis retirée). Vérifié : 670 unitaires Go sans base (52 ignorés), 722 avec ; 65 PostgreSQL ; 66 d'intégration (65 avec la base, Compose à part — vert) ; 18 tests de l'Admin UI ; `-race` propre sur le Vault, le Broker et le test de rotation ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. ~~**La clé d'hôte de la cible n'est pas vérifiée** (comme par le proxy).~~ **Refermé par ADR-0039** : le Vault ne se connecte qu'à la clé épinglée du compte (`ssh.FixedHostKey`), et un compte sans clé n'est pas renouvelé.
2. ~~**`scheduled` n'est exécuté par rien.**~~ **Refermé par ADR-0040** : le Vault balaie et fait tourner les comptes planifiés échus.
3. ~~**Une rotation après usage échouée n'est pas réessayée.**~~ **Refermé par ADR-0044** : dette enregistrée au Broker et au Vault, renvoyée et payée jusqu'au bout.
4. **Quelques secondes** entre la pose et la promotion où une nouvelle connexion reçoit l'ancien secret.
5. **Les comptes de réconciliation eux-mêmes ne tournent que si on leur en donne un** (un `root` qui se réconcilie lui-même est refusé).

## SFTP et SCP à travers le proxy (ADR-0038)

Bony Kiss a choisi d'enregistrer chaque transfert (sens, chemin, taille, SHA-256, pas le contenu) et `github.com/pkg/sftp` **v1.13.7** dans les tests seulement — la plus récente compatible avec `golang.org/x/crypto` v0.24 du dépôt (v1.13.8 demande v0.31) ; ajoutée par `go get`, `x/crypto` reste v0.24 ; elle tire `kr/fs`.

**Commits faits pendant ce travail, hors de moi** : le propriétaire a committé et poussé mon travail SFTP **en cours** (`ef94fbb`, à 16 h 57, avant les corrections de cet après-midi), puis un environnement de développement Base44 (`0b0dc77`, `1e24491`, la PR n° 1, `1f043c7`). `0b0dc77` corrige **un vrai défaut de l'Admin UI que j'avais livré** (ADR-0036) : la valeur par défaut `api = new Api()` du composant `App` était recréée à chaque rendu, le jeton posé à la connexion se perdait, et tous les appels suivants partaient sans en-tête (`401`) ; mes tests passaient tous un `api` explicite et ne le voyaient pas. La correction (`main.tsx`) est gardée ; j'ai de plus rendu le client de `App` stable lui-même (`useRef`) et ajouté le test qui le voit (une contre-épreuve le confirme). Le rouge-avant d'ADR-0038 est mesuré sur `da1180b`, le commit qui précède `ef94fbb`. L'arbre de travail montre `.agents/skills.md` revenu et `.agents/skills/open-bastion/SKILL.md` absent (renommé par `1f043c7`, contenu identique) : je n'y ai pas touché et ne l'ai pas committé.

**Mesuré avant** (rouge) : `sftp`, `scp` et `scp -O` à travers le proxy échouaient (seul le shell était accepté).

**Livré** : `pkg/proxycore` `RecordingTap.RecordEvent` ; `sshcodec/sftp.go` (SFTP v3 lu dans les deux sens, enregistrement avant transmission, empreinte par fichier) ; `sshcodec/scp.go` (`ParseSCPCommand`, `scpStream`) ; `codec.go` (modes, statut de sortie puis fermeture du canal) ; `ssh_server.go` (attente de la première demande : shell, `sftp`, `scp` accepté — rien d'autre). Guides Administrateur (§4 et dépannage) et Sécurité, `architecture.md`, README.

**Trouvé en chemin** : `sftp -b` (mode batch) désactive l'authentification par mot de passe — les commandes passent par l'entrée standard ; ma cible de test bloquait (`exec.Cmd` avec `Stdin` sur le canal attend la fin du canal, puis le tube d'entrée n'était pas fermé) ; `CombinedOutput` attend une sortie que garde ouverte le `ssh` lancé par `scp` (`WaitDelay`) ; le chemin SCP enregistré joignait à tort la destination et le nom ; le proxy fermait seulement l'écriture du canal et attendait 5 s ; un `pkill -f` a tué mon propre shell (code 144) — les orphelins de passes interrompues sont depuis arrêtés par PID, après les avoir listés.

**Preuves.** `test/integration/transfer_flow_test.go` (huit processus, OpenSSH 9.6 : `sftp`, `scp`, `scp -O` dans les deux sens, `exec` refusé, relecture par un auditeur avec les empreintes) ; ssh-proxy `sshcodec` +9 ; `pkg/proxycore` +1 ; Admin UI +1. **17 mutations, 17 tuées** ; Admin UI 1 contre-épreuve tuée. Compose relancé (vert, règle posée puis retirée). Vérifié : 680 unitaires Go sans base (52 ignorés), 732 avec ; 65 PostgreSQL ; 67 d'intégration (66 avec la base, Compose à part) ; 19 tests de l'Admin UI ; `-race` propre sur le proxy, `pkg/proxycore` et le test de transfert ; `gofmt -l` vide.

**Ce que cela ne fait PAS :**
1. **Le contenu des fichiers n'est pas gardé** (choix).
2. **Un téléchargement est enregistré à la fermeture**, ses octets déjà chez le client (l'ouverture l'est avant).
3. **Pas d'empreinte pour un transfert non contigu** (parallèle) — la taille, si.
4. **Pas d'`exec` arbitraire, pas de `rsync`, pas de redirection de ports** : refusés.
5. ~~**La clé d'hôte de la cible n'est toujours pas vérifiée.**~~ **Refermé par ADR-0039** (section suivante) : le proxy n'envoie le mot de passe qu'à la clé épinglée au Vault.

## La clé d'hôte de chaque cible est épinglée (ADR-0039)

Demandé par Bony Kiss : « épingler la clé d'hôte de chaque cible (enregistrée au Vault, vérifiée par le proxy et le Vault), car c'est la seule protection contre quelqu'un qui s'interpose et lit les secrets en transit ».

**Mesuré avant** (rouge, sur 2e9166f) :
- un serveur qui présente une autre clé à l'adresse de la cible reçoit le mot de passe `the-target-root-password`, et le relais répond `nil` ;
- `SSHTargetChanger` (rotation) se connecte en `root` à des cibles dont il n'a jamais vu la clé : son propre test le faisait, avec une clé aléatoire par cible.

**Livré** :
- Vault :
  - `application/hostkey.go` : `NormalizeHostKey`, `OnboardPinned`, `SetHostKey` (RBAC `vault:account:pin`, `vault.host_key_set` avant le changement), `Delivered` ;
  - `AuthorizeScope`, `FetchCredential` et la rotation refusent un compte sans clé (`ErrNoHostKey`, `409`) ;
  - `ssh_target.go` : `ssh.FixedHostKey` ;
  - `migrations/003_host_key.sql` et les deux magasins ;
  - `PUT /vault/v1/accounts/{id}/host-key` ; `fetch-credential` rend `target_host` et `host_key` ; le compte rend `hostKey` et `hostKeyFingerprint`.
- `pkg/proxycore` : `Fetched`, `Credential.TargetHost` et `HostKey`, `ErrHostKeyMismatch`, `EmitHostKeyMismatch` (`session.host_key_mismatch`).
- ssh-proxy :
  - `codec.go` : le mot de passe ne part qu'à la clé épinglée, et l'adresse de session doit être celle du Vault ;
  - `ssh_server.go` : l'adresse passée au codec, et le message à l'opérateur ;
  - `vault_client.go`.
- Gateway : `PUT /vault/accounts/{id}/host-key`, où seule la clé vient du client.
- Admin UI : colonne « Clé d'hôte » (empreinte, ou « non épinglée »), « Épingler / Changer la clé d'hôte », champ obligatoire à l'enregistrement.
- Démonstration : `demo-ssh-target` a une clé stable, dérivée de son mot de passe, et l'écrit dans son journal ; le test Compose l'y relève. Les seeds (`acc_demo`, Vault et Base44) épinglent une clé dont la moitié privée a été jetée à sa création : la cible est fictive, aucune machine ne recevra ce secret.

**Trouvé en chemin** :
- Le repli `known_hosts` de `NormalizeHostKey` était du **code mort** : une mutation l'a montré. `ParseAuthorizedKey` lit déjà les noms d'hôtes en tête de ligne comme des « options ». Je l'ai retiré, et j'ai ajouté le refus de `@revoked` / `@cert-authority` : `@revoked <clé>` était accepté.
- Le journal du ré-épinglage affichait la **nouvelle** empreinte comme ancienne : le magasin mémoire rend son propre enregistrement, et l'ancienne valeur était lue après l'écriture. Elle est maintenant lue avant.
- La rotation d'un compte sans clé répondait `403` au lieu de `409` (`adminErrorStatus` ne connaissait pas l'erreur), et `authorize-scope` aussi.
- `TestPostgresStore_PendingVersion_Lifecycle` (ADR-0037, de moi) utilisait un nom et un hôte fixes : il échouait au deuxième passage sur une base qui garde ses lignes (unicité `(target_host, name)`). Il prend maintenant l'identifiant comme nom.

**Choix renversables** :
- La comparaison d'adresse est une égalité de chaînes : le Broker transmet l'adresse que le Vault lui a donnée.
- ~~L'enregistrement et l'épinglage sont deux écritures. Si la seconde échoue, le compte reste sans clé : inutilisable, donc sûr.~~ Refermé par ADR-0040 : le compte est écrit en une fois.
- ~~Le motif d'un `409` n'est pas relayé par le Broker : l'opérateur lit « authorize-scope: status 409 ».~~ Refermé par ADR-0042 : l'opérateur lit que le compte doit être épinglé, et par qui.

**Preuves** :
- `test/integration/hostkey_flow_test.go`, huit processus et le vrai client OpenSSH :
  - un imposteur à l'adresse de la cible reçoit **zéro** mot de passe ;
  - l'opérateur est prévenu et `session.host_key_mismatch` est audité ;
  - un opérateur ne ré-épingle pas (`403`) ;
  - un administrateur ré-épingle, l'audit l'attribue au nom du jeton, et la session suivante passe ;
  - un enregistrement sans clé, avec une clé vide, illisible ou privée : `400`.
- Tests unitaires ajoutés :
  - Vault application +4 ;
  - Vault infrastructure +2, dont 1 PostgreSQL ;
  - Vault interfaces +1 ;
  - `pkg/proxycore` +1 ;
  - `sshcodec` +4, dont un à travers le vrai `SSHServer` ;
  - Gateway +1 ;
  - Admin UI +2.
- **25 mutations, 25 tuées.** Deux survivaient d'abord :
  - le repli `known_hosts`, code mort, retiré ;
  - « rotation sans clé = `403` » : mon test HTTP passait par un compte sans réconciliation, qui répond déjà `409` pour cette raison. Il a maintenant un compte de réconciliation et exige le motif.
- Une race dans **mon** test (un même `bytes.Buffer` lu et écrit par les deux goroutines du relais), trouvée par `-race` et corrigée ; le paquet passe sous `-race`.

**Ce que cela ne fait PAS :**
1. **La clé vaut ce que vaut la façon dont on l'a relevée** : relevée par le réseau qu'on veut protéger, elle peut déjà être celle de l'imposteur. Le guide d'administration dit de la relever sur la cible.
2. **Une seule clé par compte**, et pas d'autorité de certificats SSH.
3. **Une cible qui change de clé refuse les sessions** jusqu'au ré-épinglage : c'est voulu, et c'est une panne si personne ne la prévoit.
4. **Les comptes enregistrés avant ADR-0039 n'ouvrent plus de session** tant qu'ils ne sont pas épinglés : c'est une opération de mise à jour.

## Instructions des agents réorganisées par thème

Demandé par Bony Kiss, qui a donné l'arborescence. Les sept fichiers plats de `.agents/` (`architecture.md`, `personas.md`, `policies.md`, `rules.md`, `settings.md`, `tasks.md`, et `skills.md`, qui avait remplacé `.agents/skills/open-bastion/SKILL.md` dans sa copie de travail) sont répartis en un fichier par sujet :

| Ancien | Nouveau |
|---|---|
| `architecture.md` §1–§9 | `.agents/architecture/` : `README.md` (produit, où est la vérité), `invariants.md`, `repository-layout.md`, `service-pattern.md`, `service-identities.md`, `transport-and-contracts.md`, `data.md`, `known-gaps.md` — découpés section par section, sans perte |
| `policies.md` (+ `rules.md` §5) | `.agents/policies/` : onze fichiers (sécurité, développement sûr et fichiers protégés, secrets, autorisation, cryptographie, audit, données, tests et honnêteté, dépendances, licence, livraison) ; « quand demander » et le vocabulaire dans `AGENTS.md` |
| `rules.md` | `.agents/rules/` : dix fichiers, dont `completion-gates.md` (« terminé » et format du rapport, ancien `tasks.md` §0 et `rules.md` §10) et `frontend.md` (nouveau : les règles de l'Admin UI d'ADR-0036) |
| `personas.md` | posture commune dans `AGENTS.md` ; dix personas dans `.agents/personas/` |
| `settings.md` + `skills.md` | `.agents/settings/*.yaml` (dont l'usage des outils dans `development.yaml`) et `environments/{local,ci,production}.yaml` |
| `tasks.md` | `.agents/tasks/` : `README.md` (index, reprise), `backlog.md`, `roadmap.md`, workflows par domaine |
| — | dix compétences par domaine dans `.agents/skills/<nom>/SKILL.md` ; les compétences génériques `better-*` et autres restent |

**Emplacement** : l'arborescence donnée plaçait les dossiers à la racine, hors de `.agents/` ; je les y ai d'abord créés, puis le propriétaire les a déplacés sous `.agents/` pendant le travail. C'est cet emplacement qui est retenu.

**Faits corrigés en chemin** : l'ancien `architecture.md` disait que l'UI « n'existe pas encore » (elle existe depuis ADR-0036) et citait `.agents/` comme « ce dossier ». `settings/security.yaml` reprend les bornes des variables de sécurité, vérifiées dans les `main.go` (`BREAKGLASS_APPROVAL_WINDOW_MINUTES` manquait).

**Ce que cela ne fait PAS :**
1. **Pas de CI** : `settings/ci-cd.yaml` et `environments/ci.yaml` décrivent ce qu'elle devra lancer, pas une CI qui tourne.
2. **Aucun outil ne lit les YAML** : ce sont des réglages pour les agents ; les valeurs réelles restent celles des `main.go`, qui font foi.
3. Les YAML ont été validés par `gopkg.in/yaml.v3`, depuis le cache de modules et hors du dépôt : PyYAML n'est pas installé dans le codespace.

## Les rotations planifiées sont exécutées (ADR-0040)

Demandé par Bony Kiss : « exécuter les rotations scheduled. Elles sont acceptées à l'enregistrement mais rien ne les lance aujourd'hui ».

**Mesuré avant** (rouge, sur `8d76787`) : vraie base PostgreSQL, vraie cible SSH, un compte `scheduled` en retard de deux jours — quinze secondes plus tard, la cible a toujours son mot de passe.

**Livré** :
- domaine : `RotationIntervalDays`, `RotationAttemptedAt`, `RotationDueAt` ; ports `ListDueForRotation`, `ClaimRotation` ;
- migration `004_rotation_schedule.sql` (30 jours aux comptes `scheduled` d'avant) ;
- les deux magasins ; le magasin mémoire rend désormais des **copies**, comme une base : il rendait ses propres enregistrements, ce qui avait faussé le journal d'ADR-0039, et aurait été une race avec un balayage de fond ;
- `application/schedule.go` : `checkSchedule`, `RotateDue`, `WithClock`, `RotationRetryAfter` = 1 h, `RotationsPerSweep` = 20 ;
- `OnboardPinned` écrit le compte **en une fois** (clé, réconciliation, intervalle) et exige un compte de réconciliation pour `scheduled` ;
- `main.go` : `ROTATION_SWEEP_SECONDS` (300, de 1 à 86 400, hors bornes fatal) ;
- HTTP : `rotationIntervalDays` à l'enregistrement (`400` hors bornes), `rotationIntervalDays` et `nextRotationAt` dans la réponse ;
- Admin UI : champ d'intervalle pour une rotation planifiée, cadence et prochaine échéance dans la liste.

**Trouvé en chemin** : une mutation mal écrite (la prise avait lieu avant que je la force) passait pour une survivante : réécrite, elle est tuée. Une vraie survivante, « l'échéance ignore la dernière rotation », n'était couverte que par le SQL : un test du domaine la couvre maintenant. Mon test PostgreSQL vérifiait trop tôt un compte repris à +61 min : c'était le test qui se trompait, pas le code.

**Choix renversables** :
- l'intervalle est en jours, par compte ; le délai avant un nouvel essai (1 h) et la taille d'un passage (20) sont des constantes ;
- le balayage n'a pas d'interrupteur, comme celui du Broker (ADR-0034) ;
- les comptes `scheduled` existants reçoivent 30 jours ;
- pas de route pour changer la politique ou l'intervalle d'un compte existant (comme avant pour la politique).

**Preuves** :
- `test/integration/schedule_flow_test.go` : deux Vaults réels sur la même base, balayage chaque seconde ; le compte non échu ne tourne pas ; échu, il tourne **une fois**, sur la cible, comme action du système, et le Vault injecte ce que la cible prend ; un compte manuel aussi ancien n'est pas touché.
- Tests unitaires ajoutés : Vault domaine +1, application +6 (dont deux Vaults au même instant, `-race`), infrastructure +1 PostgreSQL, interfaces +1 ; Admin UI +2.
- **19 mutations, 19 tuées.**

**Ce que cela ne fait PAS :**
1. ~~**Pas de fenêtre horaire**~~ (refermé par ADR-0041, `ROTATION_WINDOW_UTC`) : un compte pouvait tourner en pleine journée ; la session ouverte garde sa connexion, la suivante reçoit le nouveau secret.
2. ~~**Un échec est retenté chaque heure, sans limite ni alerte**~~ (refermé par ADR-0041 : échecs comptés, `vault.rotation_overdue` tous les N) autre que le journal et `vault.rotate` en échec ; un compte sans réconciliation ou sans clé ne laisse qu'une ligne de journal par heure.
3. **Les comptes `scheduled` d'avant tournent dès la mise à jour** s'ils ont plus de 30 jours (20 par passage).
4. **Le Scheduler complet** de la feuille de route n'existe toujours pas : c'est le Vault qui balaie.

## Une rotation planifiée qui échoue se voit, et se tient dans une fenêtre (ADR-0041)

Go de Bony Kiss pour l'étape proposée : alerter après plusieurs échecs, fenêtres horaires.

**Mesuré avant** (rouge, sur `cc081f7`, même test d'intégration) : le Vault démarrait avec une fenêtre illisible ; hors fenêtre, il tournait les deux comptes échus ; la cible injoignable ne laissait aucune alerte. Trois sous-tests sur quatre échouaient ; le quatrième, « dans la fenêtre », passait déjà, ce qui est attendu.

**Livré** :
- migration `005_rotation_failures.sql` ; `RotationFailures` ; port `RecordRotationFailure` (un `UPDATE … RETURNING`), remis à zéro par `MarkRotated` ;
- `RotationWindow`, `ParseRotationWindow` (UTC, passage de minuit, refus de ce qui ne se lit pas ou dure zéro), `WithRotationSchedule`, `countFailure` ;
- `ROTATION_WINDOW_UTC` et `ROTATION_ALERT_AFTER_FAILURES` (3, de 1 à 100), fatals hors bornes ;
- `rotationFailures` dans la réponse d'un compte ; « en échec (N) » dans l'Admin UI.

**Choix renversables** : l'alerte est un événement d'audit (pas un webhook) ; le rappel tous les N échecs ; une fenêtre pour la plateforme, en UTC ; la rotation manuelle n'est pas tenue par la fenêtre ; on continue de retenter.

**Preuves** :
- `test/integration/rotation_alert_flow_test.go` (vraie base, Vaults réels) : fenêtre illisible ou seuil 0 refusés au démarrage ; hors fenêtre, rien n'est pris ; dans la fenêtre, le compte échu tourne ; une cible injoignable compte un échec et écrit `vault.rotation_overdue` sous le système.
- Tests unitaires ajoutés : Vault application +5, infrastructure +1 PostgreSQL ; Admin UI +1 (et une assertion de plus).
- **17 mutations, 17 tuées** (deux survivaient d'abord : deux trous de **mes** tests, corrigés).

**Ce que cela ne fait PAS :**
1. **Pas de notification poussée** : l'alerte est dans l'audit ; il faut un SIEM ou une revue pour la voir.
2. **Une seule fenêtre, en UTC**, sans jour de la semaine ni fenêtre par compte.
3. **Les comptes qui attendent la fenêtre s'y accumulent** (20 par passage).

## Un refus dit son motif à l'opérateur, une panne jamais sa cause (ADR-0042)

Go de Bony Kiss pour l'étape proposée : relayer le motif d'un `409` du Vault.

**Mesuré avant** (rouge, sur `9cd7be3`, processus réels, vraie base, à travers la Gateway) : pour un compte non épinglé, l'opérateur lisait « authorizing vault scope: authorize-scope: status 409 ». Et, **trouvé en écrivant le test**, Vault arrêté, il lisait en `409` « resolving account: Get "http://127.0.0.1:18481/vault/v1/accounts/…": dial tcp 127.0.0.1:18481: … » : l'adresse interne du Vault.

**Livré** :
- Vault : `authorize-scope` refuse en JSON `{"code", "error"}` — `no_pinned_host_key` (`409`), `refused` (`403`) ;
- Broker : `domain.ErrAccountNotPinned` lu du code (jamais du texte, `409` seulement) ;
- `connect` : `404` (session inconnue), `409` (état, ou compte non épinglé, avec ce qu'il faut faire), `503` générique (dépendance, cause au journal) ;
- `POST /sessions` : les pannes d'Authorization, d'audit et de magasin sont des `ErrUnavailable` → `503` sans la cause, comme le `docs/api/rest/openapi.yaml` le promettait ; un refus reste `403` motivé.

**Jumeaux** : `connect` et `POST /sessions` laissaient sortir des causes internes ; terminer, décider et lire une session ne le faisaient déjà plus (ADR-0018 à ADR-0021). Les routes d'administration relayées vers le Vault renvoient encore le texte de leurs refus d'écriture : non revues ici.

**Un test d'attaque existant a changé, et pourquoi** : `TestMTLS_TheWholeProductOverMutualTLS…` vérifiait que le refus d'un Vault imposteur s'expliquait par l'épinglage d'identité **en lisant la réponse du Broker** — c'est-à-dire le texte interne qu'ADR-0042 cesse de laisser sortir. La garantie (l'imposteur ne reçoit rien) est intacte ; la cause se vérifie maintenant dans le journal du Broker, et le test exige en plus qu'elle **ne** soit **pas** dans la réponse (`503`).

**Choix renversables** : codes en JSON plutôt qu'un en-tête ; la phrase donnée à l'opérateur ; `404` pour une session inconnue à `connect` (c'était un `409`) ; un test existant qui fixait `409` pour une panne du proxy, remplacé (ce `409` n'était pas un état).

**Preuves** : `test/integration/refusal_reason_flow_test.go` ; tests unitaires ajoutés : Broker interfaces +3 (et un remplacé), infrastructure +1 ; Vault interfaces : une assertion de plus. **11 mutations, 11 tuées.**

**Ce que cela ne fait PAS :**
1. ~~**Une session peut encore être créée** sur un compte non épinglé ; c'est `connect` qui la refuse.~~ Refermé par ADR-0043.
2. ~~**Les autres routes publiques** n'ont pas été passées en revue de la même façon.~~ Refermé par ADR-0043 (section suivante).

## Aucune route publique ne rend une erreur interne ; une session ne se crée que sur un compte utilisable (ADR-0043)

Go de Bony Kiss pour l'étape proposée : revoir les autres routes publiques, refuser dès `POST /sessions` un compte non épinglé.

**La revue** (chaque `err.Error()` qui part vers un client, dans les services que relaie la Gateway) :
- Vault, routes d'administration (enregistrer, lister, lire, supprimer, renouveler, épingler) : le texte de toute erreur, y compris Authorization injoignable, audit coupé (son adresse), erreur PostgreSQL (le nom de la contrainte) ; `GET` d'un compte répondait `404` à une panne de la base ;
- Authorization, `POST /policies` : `403` avec le texte de toute erreur du magasin ; `check-access` : `500` avec le texte (route interne) ;
- Broker : break-glass, Authorization injoignable : `403` avec son adresse ;
- Gateway : six `500` avec le texte de ses propres erreurs ;
- Command Recorder : déjà protégé (ADR-0022) ; Authentication : seulement des `400` de lecture de corps.

**Mesuré avant** (rouge, sur `3fe3d4c`, processus réels, vraie base, à travers la Gateway) : sessions créées sur un compte non épinglé et sur un compte inexistant ; Authorization arrêtée, `403` « checking access (fail-closed): Post "http://127.0.0.1:18483/authz/v1/check-access": dial tcp … ». **Trouvé en écrivant le test de la Gateway** : `GET /vault/accounts/acc%0a1`, par n'importe quel utilisateur authentifié, renvoyait l'URL interne du Vault (`parse "http://127.0.0.1:…/vault/v1/accounts/acc\n1": net/url: invalid control character in URL`).

**Livré** :
- Vault : `ErrAccessDenied`, `ErrAuditUnavailable`, `domain.ErrAlreadyExists` (code PostgreSQL `23505` ; le magasin mémoire refuse aussi, au lieu d'**écraser**) ; `writeAdminError` sur toutes les routes d'administration ;
- Authorization : `ErrAccessDenied`, `domain.ErrAlreadyExists` (`409`), `503` générique ;
- Broker : `AccountLookup.CheckAccount` (lit au Vault l'existence et la présence d'une empreinte, jamais la clé) ; `POST /sessions` refuse `ErrAccountNotFound` (`404`) et `ErrAccountNotPinned` (`409`), enregistrés et audités ; Vault injoignable `503` ; break-glass, Authorization coupée `503` ;
- Gateway : `internalError` (`500` « internal error », cause au journal).

**Tests changés, et pourquoi** :
- `TestListAccounts_ClampsPageAndPageSize` enregistrait trois comptes du même nom sur la même cible, ce que la base refuse depuis toujours : il passait parce que le magasin mémoire était plus lâche. Corrigé (un nom par compte).
- L'attaque du Vault imposteur (`TestMTLS…`) a lieu maintenant à la création de la session, premier appel au Vault ; la garantie (l'imposteur ne reçoit rien, la cause est au journal, pas dans la réponse) est intacte.
- Neuf scénarios qui ne testent que le Broker (break-glass, lectures, terminaisons, budgets) pointaient vers un Vault qui n'existait pas : la création d'une session ne l'interrogeait pas. Ils jouent maintenant la lecture de compte du Vault (`playVaultAccounts`, `test/integration/hostkey_helpers_test.go`), qui ne répond qu'à cette lecture.
- Trois de mes tests HTTP du Broker (ADR-0042 compris) envoyaient `privilegedAccountId` au lieu de `targetAccountId` : ils passaient sans compte. Corrigés.

**Choix renversables** : la réponse d'une cible qui refuse une rotation reste relayée à l'administrateur (`502`) ; la lecture du compte se fait après la décision d'accès, pour qu'un appelant refusé n'apprenne rien ; le magasin mémoire d'Authorization accepte un doublon de politique (sans effet).

**Preuves** : `test/integration/refusal_reason_flow_test.go` (réécrit) ; unitaires ajoutés : Vault interfaces +1, infrastructure +2 (dont 1 PostgreSQL) ; Authorization interfaces +1, infrastructure +1 PostgreSQL ; Broker application +2, interfaces +2, infrastructure +1 ; Gateway +1 (rouge mesuré sur l'ancien handler). **18 mutations, 18 tuées.**

**Ce que cela ne fait PAS :**
1. **Le Vault est une dépendance de la création d'une session** (il l'était de la connexion).
2. **Les scénarios du Broker seul** jouent la lecture de compte du Vault.
3. **Pas de garde à la Gateway** sur les corps qu'elle relaie : la règle se tient dans chaque service.

## Correctif : un opérateur dont l'entrée se termine lit encore ce que la cible répond (proxy SSH)

**Trouvé** en vérifiant ADR-0043 : `TestHostKeyFlow…` échouait une fois sur plusieurs (« the session did not run: Connection to 127.0.0.1 closed by remote host »). Le mot de passe arrivait bien à la cible ; c'était sa réponse qui se perdait.

**Cause** : en mode shell, `Codec.Relay` rendait la main dès que **l'une** des deux copies se terminait. Un client dont l'entrée est finie (`ssh … < /dev/null`, `echo cmd | ssh …`, un script) la termine aussitôt : le proxy coupait la session sans attendre ce que la cible avait encore à dire. Défaut antérieur à cette série : le test passait selon l'ordre d'arrivée des paquets.

**Rouge d'abord** : `TestRelay_AnOperatorWhoseInputEnds_StillReadsWhatTheTargetAnswers` — l'opérateur ne recevait rien (« shown "" »).

**Correctif** : la fin de l'entrée de l'opérateur ferme l'entrée de la cible (comme un client SSH), et le relais continue jusqu'à ce que la cible termine le shell. Une erreur de ce côté — une commande qui ne peut pas être enregistrée surtout (ADR-0008) — termine toujours la session aussitôt.

**Jumeaux** : le relais des transferts (SFTP, SCP, ADR-0038) fermait déjà l'entrée de la cible et attendait sa fin.

**Preuves** : deux tests (`sshcodec`, +2) : la réponse tardive arrive ; une cible qui ne répond qu'à la fin de son entrée (comme `sort`) répond. **3 mutations, 3 tuées** (rendre la main à la fin de l'entrée ; ne pas fermer l'entrée de la cible ; attendre après une erreur d'enregistrement).

## Une rotation après usage n'est plus perdue (ADR-0044)

Go de Bony Kiss pour l'étape proposée : réessayer une rotation après usage échouée.

**Deux pertes, pas une** : le Broker prévenait le Vault dans une goroutine (Vault injoignable ou Broker redémarré : la demande était perdue) ; le Vault qui l'avait reçue ne réessayait pas une rotation refusée par la cible.

**Mesuré avant** (rouge, sur `3e2acd4`, processus réels, vraie base) : Vault arrêté à la fin d'une session `post_use`, puis relancé — 90 s plus tard, la demande était perdue et l'ancien mot de passe ouvrait toujours la cible.

**Livré** :
- Broker : `sessions.after_use_owed` (migration `003_after_use_owed.sql`), écrit par la terminaison (dans son compare-échange) et par l'expiration d'une session **active** (dans son `UPDATE`) ; `deliver` l'efface quand le Vault répond `200` ou `404` ; `DeliverAfterUse` renvoie, une minute après la fin, à chaque balayage (`SESSION_EXPIRY_SWEEP_SECONDS`) ; la demande porte `endedAt`.
- Vault : `privileged_accounts.rotation_owed_since` (migration `006_rotation_owed.sql`) ; `RotateAfterUse(accountID, endedAt)` : rien n'est dû si le compte a tourné depuis ; sinon la dette est enregistrée, puis le compte est pris et tourné ; « reçu » (`200 {"owed","rotated"}`) que la rotation ait réussi ou non ; un échec est compté et alerté (ADR-0041) ; le balayage paie les dettes, **hors fenêtre aussi** ; `MarkRotated` efface la dette.
- API et Admin UI : `rotationOwedSince`, « renouvellement dû ».

**Trouvé en chemin** : une seconde session finie moins d'une heure après une rotation attendait l'heure de délai prévue pour les échecs — une **nouvelle** dette lève maintenant ce délai, une dette qui échoue le garde.

**Changé en chemin** : `make test-postgres` lançait `TestPostgresFlow_*` avec `-timeout=60s` ; le nouveau scénario dure 67 s (la minute d'attente avant un renvoi) — la limite est portée à 300 s, comme celle de `make test-integration`. `TestPostgresFlow_ReplicasStartingTogether…` attend désormais les trois migrations du Broker.

**Vu une fois, cause non établie** : `TestPostgresFlow_SessionsPastTheirEndAreExpiredOnce…` a échoué une fois sous `-race`, dans le lot des tests PostgreSQL, sortie non conservée ; il a passé seul, puis trois fois de suite dans le même lot (43 à 131 s : la machine était chargée par la pile de prévisualisation Base44). L'hypothèse d'un balayage du Broker ralenti par les renvois d'ADR-0044 ne tient pas dans ce test (Vault sur `127.0.0.1:1`, refus immédiat ; aucune session due en base). Relancé le 2026-10-31, `GOFLAGS=-race make test-postgres`, sortie conservée : tout passe (76 tests, aucune course signalée), ce test en 8,84 s. Pas reproduit ; ses attentes sont à délai fixe (10 et 15 s), si bien qu'une machine très chargée reste l'explication la plus probable, sans preuve. À surveiller : au prochain échec, garder la sortie.

**Choix renversables** : le délai avant un renvoi (une minute) ; le Vault tourne avant de répondre (simple ; un renvoi peut donc attendre la cible) ; une session break-glass accordée sous l'ancien régime à une personne est tournée après usage.

**Preuves** : `test/integration/after_use_flow_test.go` (67 s) ; unitaires ajoutés : Vault application +5, infrastructure +1 PostgreSQL, interfaces +1 ; Broker application +2, infrastructure +2 (dont 1 PostgreSQL) ; Admin UI +1. **20 mutations, 20 tuées** (une survivante d'abord : l'ordre des dates dans mon test, corrigé).

**Ce que cela ne fait PAS :**
1. **Tant que la cible est injoignable, le secret utilisé reste en place** : retenté chaque heure, visible et alerté, pas résolu.
2. **Le Vault tourne avant de répondre** : un renvoi peut attendre jusqu'à 60 s.

## Documentation : `docs/` réorganisé par public, un sujet par fichier

Demande de Bony Kiss (31 octobre 2026) : une arborescence cible pour `docs/`. Choix tranchés par lui : les **44 ADR éclatés tels quels** (numéros et titres gardés, la liste proposée « 0001-record-architecture-decisions… 0012 » n'est pas reprise, elle aurait renuméroté des décisions acceptées que le code cite) ; **ne créer que le réel** (une page n'existe que si son contenu décrit le code ; le prévu est listé dans le `README.md` de sa section).

**Livré** : `docs/README.md` (plan, publics, table « ancien document → nouveau fichier », 74 lignes) ; `architecture/` (8 pages), `adr/` (44 ADR, `README.md` index lié, `template.md`), `api/` (`conventions.md`, `rest/openapi.yaml` extrait du doc 05, `grpc/README.md`), `security/` (12 pages, dont `known-limitations.md`, l'ancien Guide Sécurité §12), `development/` (6), `deployment/` (9), `administration/` (7), `user-guide/` (6), `roadmap.md` ; `operations/` et `compliance/` : index seulement. Contenu repris à l'identique par un script (titres renumérotés dans les fichiers découpés ; numérotation gardée dans les documents déplacés en entier : doc 02, 04, 06, 07, 08, HA, PRA) ; retirées seulement les sections qui décrivaient l'ordre de rédaction (« Prochaine étape », « Document suivant », « Clôture de la séquence »).

**Vérifié** : chaque ligne non vide des 15 anciens documents se retrouve dans un nouveau fichier, sauf les 62 lignes de ces sections retirées et les 14 de l'en-tête et de l'index des ADR, réécrits avec des liens (contrôle par script) ; `rest/openapi.yaml` chargé par `yaml.safe_load` (OpenAPI 3.1.0, 18 chemins) ; chaque lien relatif sous `docs/` et chaque chemin `docs/…` cité dans le dépôt existe ; 475 renvois réécrits automatiquement (`doc NN §N`, `Guide Sécurité §N`, `OpenBastion_*.md`) dans le code, `proto/`, `.agents/`, `AGENTS.md`, `README.md` et ce fichier, puis une trentaine à la main (« §N » internes devenus orphelins, un nom tronqué par mon premier motif : `OpenBastion_01_Diagrammes_C4.md`). `make build vet` et `make test` passent ; trois messages d'erreur Go citaient un document, aucun test ne les compare.

**Ce que cela ne fait PAS** : les commentaires des migrations SQL déjà appliquées gardent les anciens noms (leur texte ne change plus, ADR-0030) — la table de `docs/README.md` sert à les lire ; les pages de la liste sans contenu réel (Kubernetes, Helm, bus de messages, Postman, gRPC `buf.yaml`, MFA, métriques, runbooks, conformité…) n'existent pas ; les diagrammes restent dans les pages, sans copie `.mmd` ; `openapi.yaml` reste un seul fichier (pas de découpage `openapi-admin/sessions/secrets/audit`). Le contenu n'a pas été revu sur le fond : certaines pages reprises citent des cibles de conception initiale absentes du `Makefile` (`make dev-up`, `make proto-gen`) — signalé dans `docs/development/README.md`, pas corrigé.

**Choix renversables** : `roadmap.md` à la racine de `docs/` ; `architecture/data-access-orm-analysis.md` et `security/known-limitations.md`, hors de la liste demandée ; `deployment/prerequisites.md` plutôt que les prérequis dans `deployment/README.md` ; le break-glass sous `administration/approval-workflows.md` ; les noms de fichiers des ADR tirés de leur titre (60 caractères au plus).

## Une alerte écrite à l'audit est poussée par un webhook signé (ADR-0045)

Go de Bony Kiss (31 octobre 2026) pour le point 1 ter du backlog, sous la forme proposée : « Webhook signé ». ADR-0041 avait écarté ce webhook ; ADR-0045 y revient sans rien retirer à ADR-0041.

**Mesuré avant** (rouge, sur `4d1b5a5`, `test/integration/alert_push_flow_test.go` copié dans un worktree) : 3 sous-tests sur 4 échouent — un canal à moitié configuré démarre, rien n'est poussé, rien n'est annoncé. Le quatrième (« l'alerte du Broker n'est pas poussée ») passe trivialement : rien ne l'était.

**Livré** :
- `pkg/webhook` (stdlib) : l'URL vérifiée (https, ou http vers le bouclage ; ni identifiants ni autre schéma), jamais répétée (`Where()` = schéma et hôte), signature `v1` d'ADR-0013, pas de redirection, erreur de transport sans l'URL, `SafeText`. Le notificateur break-glass du Broker l'utilise désormais ; ses tests passent sans changement.
- Audit Service : `application/alerts.go` — une alerte est un couple (action, émetteur du certificat), aujourd'hui `vault.rotation_overdue` ← `password-vault` ; poussée après l'écriture, jamais une écriture refusée ; sans TLS interne, l'alerte sans émetteur est poussée (annoncé). `infrastructure/alert_webhook.go` — un seul livreur, 5 tentatives (transport, `408`, `429`, `5xx`), attente doublant à partir de `ALERT_NOTIFY_RETRY_SECONDS` (30 par défaut, 1 à 600), au plus 256 alertes en cours, `Notify` ne bloque jamais.
- `main.go` : `ALERT_NOTIFY_URL` et `ALERT_NOTIFY_SECRET` (≥ 32 octets) ensemble ou rien ; toute valeur fausse arrête le service sans répéter l'URL ni le secret ; le démarrage dit ce qui est poussé, vers quel hôte, combien de fois.
- Documentation : `docs/administration/notifications.md` (nouvelle page, avec un vérificateur Python exécuté contre une signature réelle), dépannage, limites, contrats internes (§7), `.agents/` (backlog, réglages, écarts connus).

**Preuves** : unitaires +7 (application), +8 (adaptateur contre un vrai récepteur HTTP), +9 (`pkg/webhook`) ; intégration +2 sur processus réels (mTLS : certificats réels du Vault et du Broker ; sans TLS interne). **24 mutations : 23 tuées, 1 équivalente** (retirer le cas « URL sans secret » du `main.go` laisse le refus à `WithSecret`, même arrêt, même variable nommée). Deux mutations n'échouaient d'abord qu'à la compilation : réécrites pour compiler, elles sont tuées par les tests.

**Ce que cela ne fait PAS** : ~~pas de file durable~~ (levé avec une base par ADR-0057 ; sans base, une alerte en attente d'un renvoi est perdue si l'Audit Service s'arrête ; elle reste dans la chaîne et le Vault la réécrit N échecs plus tard) ; un récepteur qui répond `2xx` est cru ; pas d'anti-rejeu propre au canal (tolérance d'horodatage et `eventId` côté récepteur) ; la liste des alertes est dans le code ; sans TLS interne, n'importe quel écrivain pousse une alerte ; les fichiers compose ne règlent pas le canal (optionnel, à poser par l'exploitant).

**Choix renversables** : le canal à l'Audit Service plutôt qu'au Vault ; signature obligatoire (optionnelle pour le break-glass) ; 5 tentatives et 256 en cours (constantes, non réglables) ; `408` et `429` renvoyés, une redirection abandonnée ; le texte anglais de `text`, comme le break-glass.

## Plusieurs instances du proxy SSH (ADR-0046)

Go de Bony Kiss (31 octobre 2026) pour l'étape proposée : le point 4 du backlog. Lecture retenue sans redemander : le Broker connaît toutes les instances et fait révoquer chez toutes, en mode strict (ADR-0018).

**Le défaut était double** : la révocation n'atteignait qu'une instance, et la connexion elle-même ne tenait pas — chaque instance annonçait `127.0.0.1:SSH_PORT`, et un ticket n'est connu que de l'instance qui l'a émis.

**Mesuré avant** (rouge, sur `13a90c0`, `test/integration/proxy_instances_flow_test.go` copié dans un worktree) : le Broker démarrait avec une liste illisible, ignorait `SSH_PROXY_URLS`, et le premier `connect` répondait `503`.

**Livré** :
- Proxy SSH : `SSH_PUBLIC_ENDPOINT` (`hôte:port` de cette instance, rendu avec chaque ticket ; défaut `127.0.0.1:SSH_PORT` ; illisible : fatal, lu avant tout le reste).
- Broker : `SSH_PROXY_URLS` (1 à 16 URL distinctes, chacune une instance, client mTLS épinglé sur `ssh-proxy`), exclusif de `SSH_PROXY_URL` ; `infrastructure.ProxyPool` derrière le port `ProxyClient`, sans changer l'application : ticket chez une instance à tour de rôle (la suivante si elle échoue, le refus d'enregistrer l'emporte), révocation chez toutes en parallèle, confirmée par toutes ou par aucune.
- Documentation : configuration, HA (limite barrée), dépannage (trois lignes), contrats internes, OpenAPI (texte de `DELETE /sessions/{id}`), limites ; ADR-0018 : limite barrée « Levé par ADR-0046 » ; `.agents/` (backlog, écarts connus, production, réglages, persona SRE, compétence résilience).

**Preuves** : unitaires +7 (pool) ; intégration +1 sur deux proxys réels (tickets à tour de rôle avec l'adresse de leur instance, ticket refusé ailleurs puis valable chez lui, les deux shells coupés, une autre session intacte, instance arrêtée : `connect` à l'autre, `DELETE` `503` sans adresse interne puis `200` au retour ; refus de démarrer du Broker et du proxy). **12 mutations, 12 tuées** ; une survivait d'abord parce que mon test annonçait la valeur par défaut (`127.0.0.1:<port>`) : il annonce désormais `localhost:<port>`.

**Ce que cela ne fait PAS** : une instance injoignable empêche **toute** terminaison (le Broker ne distingue pas arrêtée de coupée ; l'exploitant retire une instance qu'il sait arrêtée de `SSH_PROXY_URLS` et redémarre le Broker) ; pas d'équilibreur possible devant les ports SSH ; tour de rôle par processus du Broker, sans mesure de charge ; pas de découverte des instances (liste statique) ; les fichiers compose gardent une instance.

**Choix renversables** : révoquer chez toutes plutôt que retenir l'instance de chaque ticket (pas de migration, pas de course à fermer) ; 16 instances au plus ; tour de rôle plutôt qu'aléatoire ; le repli sur l'instance suivante pour tout échec d'`establish-session`.

## Une CI GitHub Actions (ADR-0047)

Go de Bony Kiss (31 octobre 2026) pour le point 5 du backlog ; choix des « actions officielles épinglées » (actions/checkout v7.0.1, actions/setup-go v7.0.0, actions/setup-node v7.1.0, par empreinte de commit vérifiée auprès de GitHub ; `postgres:16` par son empreinte d'index, `sha256:1beaa308…`).

**Livré** : `.github/workflows/ci.yml` — cinq jobs en parallèle (`go`, `race`, `integration`, `postgres`, `ui`), sur chaque `push` vers `main` et chaque pull request ; `permissions: contents: read`, `persist-credentials: false`, aucun secret lu ; Go 1.27.1 et Node 24.21.0. `.agents/settings/ci-cd.yaml` et `environments/ci.yaml` décrivent la CI réelle ; `docs/development/contributing.md` barre la CI imaginée de la conception initiale (`buf breaking`, filtrage par chemins).

**Mesuré** : première exécution (run `41212800565`, `cf95a4f`) verte en 8 min 24 s ; intégration 50 sans base, 74 avec, `make test-postgres` 76 — les mêmes comptes que la vérification locale ; 32 paquets unitaires `ok` sans base, sous `-race` et avec base ; Admin UI 25.

**Ce que cela ne fait PAS** : la CI ne bloque rien tant que la protection de `main` n'exige pas ses jobs (réglage du dépôt, au propriétaire) ; pas de test Compose, pas de `govulncheck` ni de `npm audit`, pas de construction d'images ; les empreintes ne se mettent pas à jour seules ; les tests à délai fixe peuvent échouer sur un runner lent.

**Choix renversables** : cinq jobs plutôt qu'un ; `ubuntu-24.04` ; Go 1.27.1 (les modules déclarent 1.26.0, aucune CI ne prouve ce minimum) ; `GOPROXY=direct` comme le Makefile, sans cache de proxy.

## Une cible reconnue par une autorité de certificats SSH (ADR-0048)

Go de Bony Kiss (31 octobre 2026) pour le point 6, et choix du modèle « par compte, au choix » (parmi « autorités de plateforme » et « ne pas le faire ») : l'invariant « secret envoyé seulement à la clé d'hôte épinglée » devient « à la cible que le compte reconnaît — sa clé, ou un certificat de l'autorité épinglée pour son nom » (`AGENTS.md`, `invariants.md`).

**Mesuré avant** (rouge, sur `30c4214`, `test/integration/hostcert_flow_test.go` dans un worktree) : la ligne `@cert-authority` est refusée (`400`).

**Livré** :
- `pkg/hostkey` (sur `golang.org/x/crypto/ssh`, déjà une dépendance du Vault et du proxy) : `Normalize`, `Parse`, `Trust.Configure` — la clé épinglée exacte, ou un certificat **d'hôte** de **cette** autorité, avec une liste de noms **non vide** contenant **ce** nom (pas l'adresse), dans sa période, **avec une fin**, sans option critique ; sous autorité, certificats proposés d'abord puis clés nues.
- Vault : `NormalizeHostKey` et la rotation (`SSHTargetChanger`) passent par `pkg/hostkey` ; l'empreinte d'un compte d'autorité est celle de l'autorité. Proxy : `sshcodec` passe par `pkg/hostkey`, chaque refus reste un `ErrHostKeyMismatch` (audité `session.host_key_mismatch`). Le contrat ne change pas de forme : `hostKey` accepte une valeur de plus.
- Admin UI : le libellé du champ dit la forme d'autorité. Documentation : administration (procédure `ssh-keygen` exécutée pour de vrai), dépannage, OpenAPI, limites, ADR-0039 (limite barrée).

**Preuves** : `pkg/hostkey` 6 tests (dont un certificat fabriqué par le vrai `ssh-keygen`) ; Vault +1 (rotation par autorité, trois imposteurs) ; intégration +1 sur processus réels et le vrai client OpenSSH (la cible certifiée ouvre la session ; six imposteurs ne reçoivent aucun mot de passe, et leur refus est audité). **16 mutations, 16 tuées par un test** (le lanceur écarte désormais une mutation qui ne fait qu'empêcher la compilation).

**Trouvé en chemin** : ne proposer que les algorithmes de certificats faisait échouer la négociation avec une cible sans certificat avant toute vérification — rien n'était envoyé, mais le refus n'était ni dit ni audité. Corrigé (clés nues proposées après les certificats), et le test le garde.

**Ce que cela ne fait PAS** : pas de liste de révocation (un certificat volé vaut jusqu'à sa fin) ; pas de durée maximale imposée aux certificats ; une autorité par compte ; pas d'autorités de plateforme ; un nom partagé par plusieurs serveurs les rend interchangeables pour le compte.

**Choix renversables** : le format `known_hosts` dans le même champ plutôt qu'un champ séparé ; le refus des certificats sans fin ; l'ordre certificats puis clés nues ; un nom en minuscules.

## Les clés de chiffrement gardées par Transit (ADR-0049)

Go de Bony Kiss (31 octobre 2026) pour le point 7, et choix de « Transit OpenBao/Vault » (parmi AWS KMS, PKCS#11 et « reporter »).

**Mesuré avant** (sur `02e7ad8`, binaire du Vault construit dans un worktree, vrai OpenBao) : `TRANSIT_*` ignorées — sans `KMS_KEY_HEX`, refus de démarrer ; avec, démarrage silencieux et tout scellé sous la clé locale.

**Livré** :
- `pkg/transit` (stdlib) : `encrypt`/`decrypt` d'une clé nommée, données associées obligatoires, `https` (ou `http` vers le bouclage), autorité facultative, pas de redirection ni de proxy de sortie, 5 s par appel ; jeton lu dans un fichier `0600`/`0400` (lisible par d'autres : refusé), jamais dans une erreur ; `Probe` (aller-retour d'essai).
- Vault : `TransitKMS` — une clé de données neuve par secret (AES-256-GCM), enveloppée par Transit ; le secret ne quitte pas le processus ; format `OBT1`. `Keyring` : on scelle avec la clé courante, on ouvre avec la clé que la version nomme ; `Encryptor.Open` reçoit désormais `encryption_key_id`. `domain.ErrKeysUnavailable` : `fetch-credential` rend `503` (message fixe) au lieu de `403` avec le texte de l'erreur.
- Recorder : `TransitKEK` ; `NewPostgresStore(…, previous...)` lit les enregistrements enveloppés sous une clé précédente (`kek_id`).
- `main.go` des deux services : Transit configuré → aller-retour au démarrage (sinon refus), `KMS_KEY_HEX` devient une clé précédente en lecture seule ; sinon, comme avant.
- Documentation : `docs/security/key-management.md` (nouvelle ; commandes OpenBao exécutées pour de vrai), configuration, dépannage, HA (Transit en tier 0), limites, secrets ; `.agents/` (backlog, réglages, écarts connus).

**Preuves** : `pkg/transit` 6 tests ; Vault +5 (enveloppe, trousseau, clé locale) ; Recorder +1 sur PostgreSQL (passage à Transit sans rien rendre illisible) ; intégration +1 contre un vrai OpenBao 2.7.2 en conteneur (image épinglée par empreinte), processus réels et vraie PostgreSQL — refus de démarrer sur six configurations douteuses, anciens secrets lus, nouveaux sous Transit, Transit en pause = `503`, Transit seul = ancien secret refusé, jeton limité refusé ailleurs. **19 mutations, 19 tuées par un test.**

**Trouvé en chemin** : `fetch-credential` rendait `403` pour toute erreur, en recopiant son texte (l'adresse de Transit serait partie dans la réponse) ; et mon test laissait OpenBao en pause quand il échouait, ce qui faisait échouer tous les suivants (corrigé par un `defer`).

**Ce que cela ne fait PAS** : ~~pas d'AppRole ni de renouvellement du jeton~~ (ADR-0058, ADR-0053) ; pas de ré-enveloppement en masse ; un appel réseau par secret ouvert et par clé d'enregistrement ; sans Transit, la clé reste locale ; les fichiers compose n'ont pas de Transit (à poser par l'exploitant) ; le test contre OpenBao demande Docker (sinon il se saute).

**Choix renversables** : l'enveloppe côté Vault plutôt qu'un chiffrement direct par Transit ; le jeton seulement par fichier ; l'identifiant `transit:<montage>/<clé>` ; le refus d'un fichier de jeton lisible par le groupe ; `503` pour une clé que le service ne tient plus.

## Le transport entre services reste HTTP/JSON sous mTLS (ADR-0050)

Go de Bony Kiss (31 octobre 2026) pour le point 8, après la mesure de son coût, et choix de « clore par un ADR » (parmi un pilote sur `EmitEvent`, la migration complète, le report).

**Mesuré avant de décider** : 6 contrats `proto/`, 19 RPC ; 29 routes internes dans 8 services ; 29 fichiers de tests d'intégration qui les appellent ; `google.golang.org/grpc` v1.85.0 apporte `protobuf`, `genproto`, `x/net`, `x/text`, exige Go 1.26 dans les modules et `x/sys` v0.48 (forcé à v0.21 aujourd'hui) ; aucun `protoc` ni `buf` installé.

**Livré** : `test/integration/contract_test.go` — 17 paires route ↔ message vérifiées dans les deux sens par lecture des sources (`go/parser`) et des `.proto`, chaque divergence déclarée avec sa raison (pas de `RequestContext`, durées plutôt qu'échéances, pas de `signature` ni de `valid_until`, la révocation qui répond par ses compteurs) ; une raison périmée échoue ; toute structure interne aux champs `snake_case` est dans la table ou déclarée sans contrat (7). ADR-0050 ; `.agents/architecture/transport-and-contracts.md` et `rules/api-contracts.md` (une nouvelle route se déclare dans ce test) ; `docs/api/grpc/README.md`, `README.md`, écarts connus, backlog.

**Preuves** : 2 tests ; **6 mutations, 6 tuées**. Trouvé en écrivant le test : une divergence que j'avais mal déclarée (`reason` n'est pas un champ du `TerminateSessionRequest` du proxy), refusée par le contrôle des déclarations périmées.

**Ce que cela ne fait PAS** : les noms sont vérifiés, pas les types ; les corps construits par une `map` côté client (dix appels, listés dans l'ADR) ne le sont pas ; pas de code généré, pas de flux, `buf breaking` ne garde pas les numéros de champs.

**Choix renversables** : la vérification par lecture des sources plutôt qu'un test par service ; les sept structures déclarées sans contrat ; les critères de reprise de gRPC.

## Les images tirées sont épinglées par empreinte (ADR-0051)

Go de Bony Kiss (31 octobre 2026) pour le point 9.

**Mesuré avant** : `test/integration/images_test.go`, écrit d'abord, échoue sur huit références épinglées par étiquette seule (`golang:1.23` ×2, `golang:1.23-alpine`, `node:24-alpine`, `gcr.io/distroless/static-debian12:nonroot`, `postgres:16` ×2, `node:22`).

**Livré** : chaque image tirée porte `name:tag@sha256:<empreinte d'index>` (relevée par `docker buildx imagetools inspect`) ; le test lit `deploy/*/Dockerfile*`, `deploy/*/docker-compose*.yml` et `.github/workflows/*.yml` et refuse toute image tirée sans empreinte (exemptées : les images `openbastion*` construites par Compose, et les étapes d'un même Dockerfile). Policy des dépendances, point 6 : « TOUJOURS épingler » remplace « ne sont pas épinglées » ; ADR-0033 : limite barrée ; `deploy/docker-compose/README.md` : comment mettre une empreinte à jour.

**Preuves** : rouge puis vert ; les trois images construites (déploiement, outils, Base44), un binaire démarre dans l'image distroless ; **3 mutations, 3 tuées**.

**Pas lancé** : `make test-compose` — sa règle de pare-feu temporaire a été refusée par le mode de permission de cette session ; la pile n'a donc pas été démarrée avec les nouvelles images.

**Puis, le même jour** : les images de construction passent de Go 1.23 (plus corrigé) à `golang:1.27.1` et `golang:1.27.1-alpine`, épinglées par empreinte — la version de la CI. Les trois images se construisent, `go version` y dit `go1.27.1`, un binaire démarre dans l'image distroless. `make test-compose` a d'abord été refusé deux fois (règle de pare-feu temporaire) ; autorisé ensuite explicitement par Bony Kiss, il passe sur ces images : **9 scénarios sur la vraie pile, 147 s** (Admin UI sous sa politique, seuls la Gateway et le proxy publiés, clés par service, bases cloisonnées, pas de compte de démonstration, l'auditeur relit ce que l'opérateur a tapé, chaîne vérifiée par le CLI, aucun secret dans les journaux, tout survit au redémarrage de la pile) ; règle retirée après (0 restante). La pile Base44 qui tourne garde son ancienne image jusqu'à `docker compose -f deploy/base44/docker-compose.yml up -d --build`.

**Ce que cela ne fait PAS** : pas de mise à jour automatique des empreintes ; l'image OpenBao des tests (dans le code Go) n'est pas lue par le test ; rien de plus.

## Les vulnérabilités connues, cherchées et corrigées (ADR-0052)

Demande de Bony Kiss (31 octobre 2026) : « traite d'abord les reliquats et fais un check sur les vulnérabilités ».

**Trouvé** (`govulncheck` v1.9.0, mode symboles, 17 modules ; `npm audit` sur deux lockfiles) :
- 12 vulnérabilités **appelées** de la bibliothèque standard de Go 1.27.1 (HTTP/2, `net/http`, `crypto/tls`, `crypto/x509`, `net/textproto`), corrigées en 1.27.2 et 1.27.3 ;
- 1 appelée dans `golang-jwt/jwt/v5` v5.2.1 (GO-2025-3553, Authentication) ;
- **un angle mort** : `golang.org/x/crypto` v0.24.0 était remplacé par le miroir `github.com/golang/crypto` (posé quand `golang.org` était injoignable du bac à sable) ; sous ce nom, le scan ne le reconnaissait pas et ne disait rien. Sous son vrai nom, la même version a 21 vulnérabilités publiées avec correctif (et `openpgp`, abandonné), dont une dizaine touchent un serveur SSH (le proxy) et un contournement des restrictions de certificat (GO-2026-5014, ADR-0048) ;
- npm : 1 de gravité faible, `esbuild` 0.27.7 (construction de la bibliothèque d'icônes, serveur de développement sous Windows). Un premier relevé l'avait manquée (sortie mal lue).

**Corrigé** : Go 1.27.3 (CI, images `golang:1.27.3` et `golang:1.27.3-alpine` épinglées) ; `x/crypto` v0.58.0, `x/sys` v0.49.0, `jwt/v5` v5.3.1 ; directive `go 1.26.0` dans les cinq modules concernés et `go.work` (exigée par `x/crypto`) ; miroir retiré (les modules viennent de `golang.org`, `GOPROXY=direct`) ; `esbuild` ramené à 0.27.2 par `npm audit fix`. **Aucune dépendance nouvelle.**

**Mis en place** : `make vuln` (`govulncheck` épinglé sur chaque module du `go.work`, `npm audit` sur les deux lockfiles) ; job `vulnerabilities` dans la CI, à chaque commit et **chaque lundi** ; policy des dépendances : plus de remplacement d'un module externe par un autre chemin sans ADR ; portes de qualité d'un jalon.

**Mesuré après** : `make vuln` sous Go 1.27.3 — 0 vulnérabilité appelée sur 17 modules, 0 sur npm ; contre-épreuve : `jwt` remis en v5.2.1, le scan échoue sur GO-2025-3553. Vérification complète sur la nouvelle chaîne : unitaires 778 sans base, 838 avec ; `make test-postgres` 78 ; intégration 54 sans base, 79 avec ; `-race` 34 paquets, aucune course ; Admin UI 25 ; `gofmt` vide ; **`make test-compose` vert (172 s)**.

**Trouvé en chemin** : sous `-race`, un test du proxy (`TestStrictRecording_ASessionIsRefusedBeforeTheCredentialIsFetched`) échouait environ une fois sur vingt : le proxy ferme une session refusée avant que le client ait la réponse à sa demande de shell (`EOF`). Comportement correct ; l'aide du test le tenait pour impossible. Corrigée, 100 passages sous `-race`.

**Ce que cela ne fait PAS** : pas d'analyse des images (paquets Alpine, Debian, Node) ; pas de mise à jour automatique (Dependabot ouvrirait des pull requests) ; la base de Go et celle de npm seulement.

## Reliquat d'ADR-0050 : les corps construits par une `map` sont vérifiés

Les clients internes construisaient neuf corps et réponses par une `map` ou une structure anonyme (le Broker vers le proxy, le proxy vers le Vault et l'audit, le Vault vers l'audit et l'Authorization, le Recorder vers l'Authorization) : le test de contrat ne les voyait pas. Ce sont désormais des structures nommées, ajoutées à la table (**24 paires**, contre 17), et le test **refuse** toute structure anonyme ou `map` littérale à champs `snake_case` dans `internal/interfaces` et `internal/infrastructure` (seul `oidc_provider.go` en est exempté : formats d'un fournisseur tiers). Le JSON envoyé ne change pas. **3 contre-épreuves, 3 tuées** ; unitaires des quatre services verts ; intégration sans base verte (178 s).

## Reliquat d'ADR-0049 : le jeton Transit se renouvelle de lui-même (ADR-0053)

Un jeton périodique (la procédure recommandée) expirait sous le Vault et le Recorder au bout de sa période : panne programmée. **Mesuré avant** (sur `3ff50c0`, vrai OpenBao) : jeton périodique de 4 s, au bout de 10 s, `fetch-credential` → `503`. **Livré** : `pkg/transit` `TokenLife` (`lookup-self`), `RenewSelf` (`renew-self`), `KeepAlive` (à mi-vie ; échec retenté au quart du temps restant, au moins toutes les 5 s ; jeton sans fin ou non renouvelable laissé tel quel et annoncé) ; lancé par le Vault et le Recorder après l'aller-retour d'essai ; politique minimale documentée + `lookup-self` et `renew-self`. **Après** : le secret est livré au bout de 10 s, les deux services annoncent le renouvellement. `pkg/transit` +4 tests ; **6 mutations, 6 tuées**. **Reste** : pas d'AppRole ; le fichier du jeton n'est pas relu à chaud ; un jeton à sa durée maximale se remplace à la main.

## Reliquat d'ADR-0048 : une clé d'hôte certifiée se révoque (ADR-0054)

Un certificat d'hôte volé valait jusqu'à sa fin. **Mesuré avant** (sur `10dc071`) : la ligne `@revoked` est refusée à l'épinglage (`400`). **Livré** : `pkg/hostkey` lit, sous une ligne `@cert-authority`, 0 à 64 lignes `@revoked <nom ou *> <clé>` (format de `known_hosts`) ; une clé révoquée est refusée même certifiée, par le proxy et par la rotation ; refusés : sous une clé épinglée, avant l'autorité, pour un autre nom, de l'autorité elle-même, d'un certificat, au-delà de 64 ; doublons fondus, liste rangée. Même champ, même route, même audit. **Après**, sur processus réels et OpenSSH : clé révoquée = aucun mot de passe, `session.host_key_mismatch` ; révocation levée = la session tourne. `pkg/hostkey` +4 tests ; **6 mutations, 6 tuées** (une survivait : mon test d'ordre, avec deux clés seulement). **Reste** : par clé, pas par numéro de série (pas de KRL) ; compte par compte.

## Reliquat d'ADR-0049 : le ré-enveloppement en tâche de fond (ADR-0055)

Tant qu'une ligne nommait `KMS_KEY_HEX`, la clé locale ne pouvait pas partir. **Mesuré avant** (sur `3e11ddf`, vrai OpenBao) : le secret d'avant reste sous `local-dev-key-v1`, 30 s plus tard. **Livré** : Vault — `SealedUnder` (par page, après un curseur) et `ResealIf` (compare-échange) dans les deux magasins, `RewrapDue` (audit `vault.secret_rewrapped` avant, ligne illisible sautée et comptée) ; Recorder — `RewrapDue` du magasin PostgreSQL (clé de session renveloppée sous le nouvel identifiant, compare-échange) ; les deux `main.go` lancent une passe toutes les `KEY_REWRAP_SWEEP_SECONDS` (60) quand ils tiennent une clé précédente, et disent quand `KMS_KEY_HEX` peut partir. **Après** : rescellé en 1,2 s, audité, relu par Transit seul. Vault +6 tests (dont 1 PostgreSQL), Recorder +3 (PostgreSQL, dont une course jouée entre lecture et écriture), intégration +1 scénario. **8 mutations, 8 tuées** (une survivait : le compare-échange du Recorder, jamais mis à l'épreuve). **Trouvé en chemin** : la première version s'arrêtait à la première ligne illisible — une ligne d'une autre époque bloquait tout le reste ; et mon test avait oublié que, sans audit, le Vault ne rescelle rien. **Reste** : le Recorder ne l'écrit qu'au journal ; retirer la clé reste un geste de l'exploitant.

## Reliquat d'ADR-0053 : un jeton Transit remplacé sur disque est pris à chaud (ADR-0056)

**Mesuré avant** (sur `eacf0cf`, vrai OpenBao) : fichier réécrit avec un nouveau jeton, ancien révoqué → `fetch-credential` `503`. **Livré** : `pkg/transit` `ReloadToken` (lu avec les règles du démarrage, puis présenté à `lookup-self` avant d'être pris ; sinon l'ancien reste) et `WatchTokenFile` (toutes les `TRANSIT_TOKEN_RELOAD_SECONDS`, 30 ; un échec répété dit une fois ; jamais un jeton au journal) ; lancé par le Vault et le Recorder. **Après** : le secret est livré, l'ancien jeton révoqué. `pkg/transit` +2 tests ; **5 mutations, 5 tuées** (une d'abord écrite de façon à ne pas compiler, réécrite). **Reste** : jusqu'à une période entre le remplacement et la prise — l'ordre sûr est documenté.

## Reliquat d'ADR-0045 : les alertes en attente survivent à un redémarrage (ADR-0057)

**Mesuré avant** (sur `42996d4`, processus réels, vraie PostgreSQL) : récepteur en `503`, Audit Service tué avant le renvoi, un nouveau sur la même base → aucune alerte en 15 s. **Livré** : une interface `AlertQueue` (`alert_queue.go`) et deux mises en œuvre — mémoire (sans base, comme avant) et `alert_outbox` (migration `002_alert_outbox.sql`, clé = identifiant de l'événement, borne de 256 inchangée) ; le livreur prend ce qui est dû dans l'ordre de son heure, livre, repose ou oublie ; `main.go` prend la file PostgreSQL avec `DATABASE_URL` et le dit au démarrage. **Après** : livrée une fois après le redémarrage, même corps, signature valable, file vide. Audit +3 tests (joués chacun sur la mémoire et sur PostgreSQL) et +1 (une alerte écrite pendant que le livreur attend part aussitôt), intégration +1 scénario. **9 mutations, 9 tuées** (une survivait : le réveil du livreur, jamais mis à l'épreuve). **Trouvé en chemin** : une file pleine au démarrage fait écrire le livreur au journal avant `WithLogf` — course corrigée par un verrou. `alert_outbox` est ajoutée aux purges des tests. **Reste** : gardée après l'écriture de l'événement, pas dans la même transaction ; une seule instance de l'Audit Service.

## Reliquat d'ADR-0049 : AppRole pour Transit (ADR-0058)

Un jeton arrivé à sa durée maximale ne se renouvelait plus : il fallait qu'un tiers en écrive un autre. **Mesuré avant** (sur `aedb217`, vrai OpenBao) : AppRole donné avec un jeton est ignoré sans un mot ; sans jeton, `TRANSIT_TOKEN_FILE` est exigé. **Livré** : `pkg/transit/approle.go` — `TRANSIT_ROLE_ID_FILE` et `TRANSIT_SECRET_ID_FILE` (règle du jeton, relus à chaque connexion), `TRANSIT_APPROLE_MOUNT` ; une seule façon de se connecter ; `Probe` se connecte d'abord ; `KeepAlive` renouvelle à mi-vie et se reconnecte quand le renouvellement est refusé ou rend moins que la vie d'origine ; une connexion refusée est retentée et dite, le jeton en usage reste. **Après**, sur un vrai OpenBao : jetons de 3 s (5 s au plus), le Vault livre 12 s plus tard, le Vault et le Recorder disent s'être reconnectés, aucune valeur au journal ; trois configurations refusées par les deux services. `pkg/transit` +4 tests ; intégration +1 scénario. **8 mutations, 8 tuées** (deux survivaient : la reconnexion à la durée maximale — mon test ne regardait qu'un appel ; et le masquage, à cause du défaut ci-après). **Trouvé en chemin** : le masquage du jeton dans les erreurs remplaçait la chaîne vide pour un appel sans jeton (la connexion), et mettait « [token] » entre chaque lettre. **Reste** : le jeton précédent n'est pas révoqué ; un `secret_id` emballé n'est pas déballé ; un `secret_id` à usage limité s'épuise.

## Outillage : Dependabot (ADR-0059)

**Livré** : `.github/dependabot.yml` — 17 modules Go, 2 paquets npm, actions, `Dockerfile`, compose ; chaque lundi ; une version n'est proposée qu'à 7 jours (`cooldown`) ; une pull request par dépendance, la même dans tous les modules (`group-by: dependency-name`), jamais en masse (policy des dépendances, point 3, complétée) ; fusion humaine après la CI entière. **Pas vérifiable localement** : la configuration est lue par GitHub après le push (YAML vérifié avec Ruby : 5 sources). **Constaté à la première passe** : acceptée, 5 passes réussies, 6 pull requests (#3 à #8) ; pour Go, `lib/pq` est une pull request sur 7 modules ; pour les images, `node` en deux (une par `Dockerfile`) — le regroupement ne joue pas entre dossiers pour Docker. Intégration demandée par Bony Kiss le 31 octobre 2026 : #6 (`pkg/sftp` 1.13.12) fusionnée, CI verte ; #5 (`lib/pq` 1.12.3, 7 modules) et #7 (`tsup` 9.0.0) rebasées par Dependabot, fusionnées après une CI verte sur les 7 jobs (Trivy compris) — la première CI de #7 était tombée sur l'échec intermittent de `scp -O` ; **non intégrées** — #3 et #4 (Node 25, fin de vie le 1ᵉʳ juin 2026 : 24 et 22 LTS restent) et #8 (TypeScript 7 : `rollup-plugin-dts requires the TypeScript compiler API`, mesuré aussi avec `tsup` 9 ; le contourner ajouterait `@typescript/typescript6`, une dépendance nouvelle à demander). Ces majeures ne sont plus proposées (`ignore` de `dependabot.yml`) ; Dependabot a fermé #3, #4 et #8 lui-même à la prise en compte de la règle. **Reste** : les alertes et mises à jour de sécurité de Dependabot sont un réglage du dépôt, à activer par le propriétaire ; `go.work`, `GO_VERSION` et l'image OpenBao des tests restent manuels.

## Outillage : les images analysées par Trivy (ADR-0060)

**Mesuré** (Trivy 0.76.1) : l'image d'OpenBastion (cible `runtime`) — 0 vulnérabilité HIGH/CRITICAL corrigée, Debian 12.15 et 11 binaires ; `postgres:16` épinglée — 0 dans Debian, 26 dans `gosu` (Go 1.24.6 ; HIGH 25, CRITICAL 1), et la dernière `postgres:16` publiée est la même empreinte. **Livré** : job `images` et `make scan-images` (échec sur HIGH/CRITICAL corrigée) ; Trivy = l'archive vérifiée contre `TRIVY_SHA256`, **jamais** `trivy-action`/`setup-trivy` (CVE-2026-33634, mars 2026 ; policy des dépendances, point 5 ter) ; `.trivyignore.yaml` : les 26 constats de `gosu`, par chemin, jusqu'au 31 janvier 2027. **Éprouvé** : telle que commitée, la porte passe ; sans le fichier, elle échoue ; `gosu` copié sous un autre nom, elle échoue malgré le fichier ; entrées expirées, elle échoue. **Reste** : « non atteignable » est jugé ; images `tools` et Base44 non analysées ; signature Sigstore non vérifiée ; version de Trivy à relever à la main ; le nom du job est à ajouter au ruleset.

## v0.0.1, premier lot : la connexion par annuaire LDAP et Active Directory (ADR-0061)

Choisi par Bony Kiss le 31 octobre 2026 (point 10), avec `go-ldap` v3.4.15 (MIT) et des tests contre OpenLDAP et Samba AD ; ADR accepté le même jour. **Mesuré avant** (sur `f4ca8a7`) : la configuration LDAP est ignorée, aucune connexion par annuaire. **Livré** : `POST /auth/ldap/login` et `GET /auth/ldap` (Gateway, budget de connexion ; Authentication, routes réservées à `api-gateway`) ; `application/ldap.go` (port `Directory`, `LoginLDAP` : mot de passe vide et nom invalide refusés avant l'annuaire, rôles de la table seulement, compte `ldap:<id stable>`, code partagé avec OIDC dans `externalUser`) ; `infrastructure/ldap_directory.go` (TLS toujours, StartTLS pour `ldap://`, compte de service, nom échappé, une seule entrée, bind de l'utilisateur sur une connexion à part, groupes imbriqués en `ad`, GUID dans l'ordre d'AD) ; `main.go` (tout ou rien ; un annuaire muet au démarrage n'arrête pas le service) ; l'Admin UI propose « Annuaire de l'entreprise ». **Après** : contre OpenLDAP et Samba AD réels — les annuaires sont construits depuis `debian:13-slim` épinglée (`test/integration/testdata/ldap/`, vérifiés par `images_test.go`, suivis par Dependabot), sans privilège (Samba range ses ACL dans un `tdb`) — connexion, rôles, refus, `503`, budget, aucun mot de passe au journal (détail dans l'ADR). Authentication +9 tests unitaires, intégration +2 scénarios, Admin UI +3. **13 mutations, 12 tuées** ; la treizième a fait retirer le contrôle d'un compte AD désactivé, que l'annuaire fait déjà. **Trouvé en chemin** : sans StartTLS, le bind du compte de service partait en clair (le test du premier message le prouve désormais côté client) ; une course dans la page de connexion perdait le choix « Compte local » ; mon test démarrait le service avant `slapd`. **Reste** : le temps de réponse trahit l'existence d'un nom ; les échecs comptent pour le verrouillage de l'annuaire ; pas d'audit des connexions ; ni Kerberos, ni référence suivie, un seul annuaire.

## v0.0.1, deuxième lot : le second facteur TOTP par rôle (ADR-0062)

Choisi par Bony Kiss le 31 octobre 2026 avec ses deux décisions (par rôle, enrôlement par code d'administrateur) ; ADR accepté le 1ᵉʳ novembre 2026. **Mesuré avant** (sur `e6cdad8`) : un `platform-admin` obtient son jeton avec son seul mot de passe. **Livré** : `MFA_REQUIRED_ROLES` et `MFA_SECRET_KEY_HEX` ; `application/mfa.go` (TOTP RFC 6238 sur la stdlib, défi en deux temps, un code une fois, enrôlement par code d'administrateur, remise à zéro) ; `domain/mfa.go` et `infrastructure/mfa_store.go` (mémoire et PostgreSQL, migration `003_mfa.sql`), `mfa_sealer.go` (AES-256-GCM lié au compte) ; routes `/auth/v1/mfa/*` (utilisateur par la Gateway, administrateur par `admin-cli` seul) ; Gateway `/auth/mfa/*` dans le budget de connexion ; CLI `mfa enrollment-code`, `mfa reset` ; Admin UI : écran du code, écran d'enrôlement. **Après** : sur processus réels et PostgreSQL, du refus sans code à l'enrôlement, au redémarrage, au rejeu, à une autre clé, au budget et à la remise à zéro (détail dans l'ADR). Authentication +10 tests unitaires (dont 1 sur PostgreSQL), CLI +5 cas, appelants +14 cas (dont 4 pour les routes LDAP du lot précédent, qui n'y étaient pas), intégration +1 scénario, Admin UI +3. **15 mutations, 15 tuées** (une survivait : une assertion vide de mon test). **Trouvé en chemin** : la base PostgreSQL de test (`obpg`) ne redémarrait plus (« RWLayer … unexpectedly nil ») — recréée ; et j'ai vidé `Login.tsx` par une erreur de script, rétabli depuis le dernier commit avant de refaire la modification. **Reste** : pas de WebAuthn, pas de codes de secours, pas d'audit des gestes d'administration, pas de QR code ; la connexion d'annuaire avec MFA n'est éprouvée qu'en unitaire (pas contre OpenLDAP/Samba).

## Semantic Versioning (ADR-0063)

Demandé par Bony Kiss le 1ᵉʳ novembre 2026 : les jalons « v1.0 » et « v2.0 » deviennent **v0.0.1** et **v0.0.2** — 73 mentions renommées dans 37 fichiers (documentation, commentaires du code et des `proto`), **sauf** 3 dans les commentaires de migrations déjà appliquées (`001_init.sql` du Broker et de l'Audit Service : une migration ne change jamais, ADR-0030). **Livré** : `VERSION` (`0.0.1-dev`), `pkg/buildinfo` (stdlib : grammaire de semver.org, commit enregistré par Go), estampille `-X …buildinfo.Version=VERSION+<commit>` dans `make build`, le `Dockerfile` et la CI ; chaque service écrit sa version en première ligne de son journal, `openbastion-cli version` l'affiche ; `make version`, `make version-check [TAG=vX.Y.Z]` ; CI : job `version`, déclenchement sur les tags `v*` (tag = `v`+`VERSION`, sans pré-version), image de release estampillée de la release, `make scan-images` vérifie que l'image dit sa version. **Mesuré** : `0.0.1-dev+91e3a1ed269d` dans l'image ; les trois cas de tag ; un service et la CLI estampillés, un binaire sans estampille dit `dev` (`pkg/buildinfo` 3 tests, intégration +1). **Reste** : aucun tag n'est posé (geste du propriétaire) ; ni `CHANGELOG.md` ni release publiée ; SemVer 0.y.z ne promet aucune compatibilité.

## v0.0.1, troisième lot : les connexions à l'audit (ADR-0064)

Accepté par Bony Kiss le 1ᵉʳ novembre 2026 avec ses deux réponses (connexion fail-closed, refus écrits dans un budget). **Mesuré avant** (sur `3dfb1c2`) : rien dans la chaîne ; l'audit coupé, un jeton quand même. **Livré** : `application/audit.go` (port, `ErrAuditUnavailable`, refus au mieux dans `pkg/refusalbudget` par nom de connexion, nom borné et désarmé), `infrastructure/audit_client.go` ; `auth.login` / `auth.login_mfa` écrits avant le jeton (local, annuaire, OIDC) ; `auth.mfa_enrollment_code_issued`, `auth.mfa_enrolled`, `auth.mfa_reset` avant le geste, l'acteur étant l'identité du certificat de l'appelant ; `/auth/login` répond `503` quand l'audit manque ; l'Audit Service admet `authentication` ; `AUDIT_URL` dans les deux fichiers compose. **Après** : sur processus réels et un vrai Audit Service, mTLS compris (détail dans l'ADR). Authentication +4 tests unitaires, appelants de l'audit +2 cas, contrat +1 paire, intégration +1 scénario ; le harnais donne un récepteur d'audit de test aux Authentication Service démarrés sans `AUDIT_URL` (environ 30 scénarios qui ne parlent pas d'audit). **14 mutations, 14 tuées** (trois réécrites : elles ne compilaient pas). **Reste** : l'Audit Service est une dépendance de toute connexion ; refus au-delà du budget non écrits ; budget par processus.

## v0.0.1, quatrième lot : WebAuthn, seul second facteur des rôles stricts (ADR-0065)

Choisi par Bony Kiss le 1ᵉʳ novembre 2026 avec `go-webauthn` v0.18.2 (BSD-3 ; sept modules liés, MIT/BSD/Apache) et « second facteur + rôles stricts » ; ADR accepté le même jour. **Mesuré avant** (sur `f688964`) : un `platform-admin` « strict » se connecte avec son seul mot de passe. **Livré** : `WEBAUTHN_RP_ID`, `WEBAUTHN_ORIGINS`, `MFA_PHISHING_RESISTANT_ROLES` ; `application/webauthn.go` (port sans type de la bibliothèque ; facteurs offerts selon le rôle et ce que le compte détient ; TOTP refusé aux rôles stricts ; une clé dont le compteur recule refusée — la bibliothèque ne fait que le signaler) ; `infrastructure/webauthn_verifier.go` ; migration `004_webauthn.sql` ; routes `/auth/mfa/webauthn/verify` et `/auth/mfa/webauthn/enroll/confirm`, `factor` sur `/auth/mfa/enroll` ; la Gateway transmet la réponse du navigateur seulement si c'est un objet ; Admin UI : `shared/webauthn.ts` (sans dépendance) et l'écran du second facteur. **Après** : sur processus réels avec un authentificateur logiciel écrit dans le test (sa propre CBOR, ses propres signatures) — enrôlement, connexion, refus de ce qu'enverrait l'hameçonnage (autre origine, autre `rpId`), d'une fausse signature, d'une clé de personne, d'un compteur qui recule, d'un défi servi, de TOTP pour un rôle strict (détail dans l'ADR). Authentication +6 tests unitaires, appelants +3 cas, intégration +1 scénario, Admin UI +4. **15 mutations, 14 tuées** ; la quinzième (la borne de 5 clés) est sans effet observable. **Écart à l'ADR** : la clé de secours n'est pas livrée — un compte enrôlé reçoit un défi de vérification, jamais d'enrôlement (c'est ce qui protège d'un remplacement du second facteur) ; ajouter une clé demande un parcours à concevoir. **Reste** : attestation `none` ; vérification de l'utilisateur non exigée ; un rôle strict ne passe que par un navigateur.

## v0.0.1, cinquième lot : la clé de secours (ADR-0066)

Referme l'écart d'ADR-0065, avec les deux décisions de Bony Kiss du 1ᵉʳ novembre 2026 (la clé actuelle **et** un code d'administrateur ; la révocation par l'administrateur). **Mesuré avant** (sur `ce4c567`) : `404` pour l'ajout, la liste et la révocation. **Livré** : `AddWebAuthnKey` (signature fraîche d'une clé du compte sur le défi, code d'enrôlement de ce compte ; le défi devient un enregistrement par compare-échange en base, une fois) ; `WebAuthnKeys` et `RevokeWebAuthnKey` (audit avant, les autres clés restent) ; migration `005_webauthn_last_used.sql` ; routes `/auth/mfa/webauthn/keys/add` (Gateway, budget de connexion), `/auth/v1/mfa/keys` et `/auth/v1/mfa/revoke-key` (`admin-cli` seul) ; CLI `mfa keys`, `mfa revoke-key` ; Admin UI « Ajouter une clé de secours ». **Après** : sur processus réels avec l'authentificateur logiciel (détail dans l'ADR). Authentication +4 tests unitaires et +1 contrat de magasin (mémoire et PostgreSQL), appelants +5 cas, CLI +3 cas, intégration +2 sous-tests, Admin UI +1. **10 mutations, 10 tuées** (deux réécrites ou mieux visées). **Reste** : l'utilisateur ne révoque pas lui-même une clé ; liste et révocation par la CLI seulement.

## Prochains incréments qui lèveront cette limite

Dans un environnement de développement ou de CI avec accès réseau complet :

1. ~~`buf generate` sur `proto/` produira le code gRPC réel~~ — écarté par ADR-0050 (HTTP/JSON décidé, test de contrat) ; les fichiers `internal/interfaces/http.go` seront remplacés par des serveurs gRPC générés, sans toucher `internal/application`.
2. ~~Remplacer `LocalKMS` par un vrai client KMS/HSM externe~~ — fait pour Transit (ADR-0049) — `KMS_KEY_HEX` est une étape vers une clé stable, pas un KMS réel ; voir le commentaire de doc de `NewLocalKMS`. **Vérifié bloqué dans ce sandbox** (contrairement au pari qui a payé pour `github.com/golang-jwt/jwt/v5`) : `go get github.com/hashicorp/vault/api@v1.15.0` tire transitivement `golang.org/x/net` et `golang.org/x/time` — aucun `replace` GitHub n'existe pour eux (seuls `x/crypto` et `x/sys` en ont un) — et `go get github.com/aws/aws-sdk-go-v2/service/kms@v1.33.0` time-out de la même façon ; les deux ont été testés avec `GOPROXY=direct GOSUMDB=off`, 30s chacun, aucune sortie après le premier (`hashicorp/vault/api`) ou aucune sortie du tout (`aws-sdk-go-v2/service/kms`). Un `go get github.com/golang-jwt/jwt/v5` témoin, lancé juste après dans un module vierge, a réussi en quelques secondes — la cause est bien les dépendances transitives de ces deux SDK, pas une dégradation réseau générale du sandbox. Lever ce blocage demanderait soit un accès réseau complet, soit d'ajouter les mêmes `replace` GitHub que pour `x/crypto`/`x/sys` à `golang.org/x/net` et `golang.org/x/time` (non tenté : risque de miroir GitHub introuvable ou désynchronisé, pour un gain incertain tant que le SDK complet n'a pas pu être résolu une seule fois de bout en bout).
3. Toutes les bascules PostgreSQL de ce projet reposent maintenant sur le même patron, prouvé six fois (Vault, Authorization, Authentication, Session Broker, Audit — plus `audit-service` qui ajoute la contrainte propre au chaînage de hash). `idempotency_keys` et le partitionnement mensuel d'`audit_events` (`docs/architecture/data-architecture.md` §3) restent les seules parties du DDL documenté qui n'ont pas encore d'équivalent dans le code (`session_command_entries` a le sien depuis le Command Recorder) — aucune n'est bloquée par le sandbox, simplement pas encore faites.

## État des tests à la date de cet incrément

**Mesuré le 31 octobre 2026, après ADR-0049** (vérification complète, comptes `grep -c '^--- PASS'`) : `make build vet` vert ; unitaires 778 sans base, 838 avec, 0 échec ; `make test-postgres` 78 (dont le scénario contre un vrai OpenBao) ; intégration 51 sans base, 76 avec, 0 échec ; `-race` sur `pkg/transit`, le Vault et le Command Recorder : vert, aucune course ; Admin UI 25 tests, construction verte ; `gofmt -l` vide. Les paragraphes et le tableau ci-dessous datent des incréments précédents.

788 tests unitaires Go passés avec base (comptés `--- PASS` de premier niveau ; dont 59 conditionnés à `TEST_DATABASE_URL` — 14 pour le Vault, 5 pour Authorization, 6 pour Authentication, 19 pour Session Broker, 5 pour Audit, 10 pour le Command Recorder — qui se *skip*, pas échouent, sans elle : 729 passent et 59 sont ignorés sans base, 788 passent avec, 0 échec — mesuré après ADR-0044), plus 25 tests de l'Admin UI (Vitest, `make ui-test`), plus 72 tests d'intégration (dont 24 conditionnés à `TEST_DATABASE_URL` et 1 à `COMPOSE_TEST` : 47 passent et 25 sont ignorés sans base, 71 passent avec et le test Compose passe à part, `make test-compose`), `go vet` propre, `gofmt -l` vide sur les fichiers modifiés, `go test -race` propre — **pour ADR-0022 à ADR-0044, sur les modules touchés seulement** (ADR-0044 : Vault, Session Broker ; ADR-0043 : Vault, Authorization, Session Broker, Gateway, ssh-proxy ; ADR-0042 : Session Broker ; ADR-0039 à ADR-0041 : `pkg/proxycore`, ssh-proxy, Password Vault) (Command Recorder, Audit Service, Gateway ; puis Session Broker ; puis `pkg/refusalbudget`) et sur leurs tests d'intégration ; les 11 modules l'avaient été à ADR-0021. 65 tests PostgreSQL dédiés (`make test-postgres`), dont ceux de persistance inter-processus (Vault, Authorization, Authentication, Audit, Session Broker, Command Recorder), vérifiés avec une vraie base PostgreSQL 16 — pour cet incrément, dans un conteneur Docker du codespace (`settings.md` §7). Avant SFTP et SCP (ADR-0038) : 722 unitaires, 65 PostgreSQL, 66 d'intégration. Avant la rotation sur la cible (ADR-0037) : 710 unitaires, 64 PostgreSQL, 65 d'intégration. Avant l'Admin UI (ADR-0036) : 706 unitaires, 64 PostgreSQL, 65 d'intégration. Avant la connexion fédérée (ADR-0035) : 694 unitaires, 62 PostgreSQL, 64 d'intégration. Avant l'expiration écrite (ADR-0034) : 687 unitaires, 59 PostgreSQL, 63 d'intégration. Avant le déploiement Compose (ADR-0033) : 685 unitaires, 59 PostgreSQL, 62 d'intégration. Avant la rétention (ADR-0032) : 664 unitaires, 57 PostgreSQL, 61 d'intégration. Avant les migrations versionnées (ADR-0030) : 659 unitaires, 56 PostgreSQL, 53 d'intégration. Avant l'ancrage (ADR-0028) : 649 unitaires, 55 PostgreSQL, 52 d'intégration. Avant la chaîne à clé (ADR-0027) : 641 unitaires, 54 PostgreSQL, 51 d'intégration. Avant le hash canonique (ADR-0026) : 632 unitaires, 52 PostgreSQL, 50 d'intégration. Avant les bornes de l'Audit Service (ADR-0025) : 628 unitaires, 52 PostgreSQL, 49 d'intégration. Avant l'audit des refus de lecture d'un enregistrement (ADR-0024) : 621 unitaires, 52 PostgreSQL, 47 d'intégration. Avant l'audit de la liste (ADR-0023) : 616 unitaires, 52 PostgreSQL, 46 d'intégration. Avant l'audit des lectures d'enregistrement (ADR-0022) : 607 unitaires, 52 PostgreSQL, 45 d'intégration. Avant l'audit des lectures servies (ADR-0021) : 598 unitaires, 52 PostgreSQL, 44 d'intégration. Avant l'audit des refus de lecture (ADR-0020) : 573 unitaires, 52 PostgreSQL, 42 d'intégration. Avant la lecture contrôlée (ADR-0019) : 547 unitaires, 52 PostgreSQL, 41 d'intégration. Avant la terminaison réelle (ADR-0018) : 495 unitaires, 52 PostgreSQL, 40 d'intégration. Avant le contrôle de la terminaison (ADR-0017) : 473 unitaires, 52 PostgreSQL, 39 d'intégration ; avant le budget d'actions de session (ADR-0016) : 463 unitaires, 52 PostgreSQL, 37 d'intégration ; avant l'adresse du client derrière l'arête (ADR-0015) : 450 unitaires, 52 PostgreSQL, 33 d'intégration ; avant la limitation de débit par identité (ADR-0014) : 434 unitaires, 52 PostgreSQL, 29 d'intégration ; avant le plafond par demandeur (ADR-0013) : 405 unitaires, 49 PostgreSQL, 27 d'intégration ; avant la découverte des demandes (ADR-0012) : 360 unitaires, 46 PostgreSQL, 23 d'intégration ; avant la double validation : 326 unitaires, 42 PostgreSQL, 20 d'intégration ; avant l'incrément mTLS : 274 unitaires, 42 PostgreSQL, 17 d'intégration ; avant le break-glass : 234 unitaires, 40 PostgreSQL, 15 d'intégration ; avant « enregistrer ou refuser » : 193 unitaires, 39 PostgreSQL, 13 d'intégration. (Comptage : `grep -c '^--- PASS'` sur `go test -v`, tests de premier niveau seulement — les sous-tests ne comptent pas.)

Rappel d'ordre d'exécution (déjà documenté plus haut, mais je l'ai retrouvé en vérifiant ce lot) : lancer `make test` avec `TEST_DATABASE_URL` puis `make test-integration` **sans purge entre les deux** fait échouer `TestPostgresFlow_PolicySurvivesAuthorizationProcessRestart` sur un 403 — les tests unitaires PostgreSQL ont laissé des lignes dans `policies`, et le bootstrap de `platform-admin` ne s'exécute que sur un magasin vide. Ce n'est pas une régression : purger (`TRUNCATE policies, … RESTART IDENTITY CASCADE`) avant chaque suite, ou passer par `make test-postgres`, qui le fait.

**Particularité du test de redémarrage d'`audit-service`** : contrairement à `Count()`/`ForRoles()` ailleurs dans ce projet, `VerifyChain` relit la table `audit_events` **entière** depuis le tout premier événement — une seule ligne avec un hash non authentique (comme en écrivent délibérément les tests unitaires de `postgres_store_test.go`, qui exercent `Append` directement sans passer par le vrai calcul de hash) la casse **définitivement**, pas seulement le temps d'une assertion. `TestPostgresFlow_EventChainSurvivesAuditServiceProcessRestart` commence donc par un `TRUNCATE audit_events` explicite, pour rester déterministe quel que soit ce qui a tourné avant lui — un geste plus strict que le `TRUNCATE` déjà documenté pour les exécutions complètes, mais nécessaire spécifiquement ici.

**Un sixième problème réel trouvé pendant ce même incrément, dans le Makefile cette fois, pas dans le code applicatif.** `make test-postgres` enchaînait déjà les suites `*_store_test.go` (qui écrivent des lignes directement dans `policies`, entre autres) puis `test/integration` dans la même invocation. Dès que cinq services y écrivent au lieu de deux, `TestPostgresFlow_PolicySurvivesAuthorizationProcessRestart` échoue systématiquement sur un 403 : `BootstrapAdminPolicy` voit un magasin non vide (à cause des lignes que les tests `*_store_test.go` viennent d'écrire dans la même exécution) et refuse — par conception — de bootstraper `platform-admin`. Une purge unique en tête de cible ne suffit pas, puisque ce sont les tests qui tournent *après* elle, dans la même invocation, qui polluent. Corrigé en purgeant une seconde fois juste avant la ligne `test/integration` — `make test-postgres` est maintenant vraiment rejouable d'affilée, sans geste manuel, vérifié par deux exécutions consécutives.

```
pkg/mtls (+ pki, cmd/openbastion-pki)                         38 tests (28 + 8 + 2 : identité, réglages, rechargement, poignée de main réelle, garde, rotation, exécution ; PKI ; CLI)
pkg/proxycore                                                 89 tests (+24 ADR-0018 : registre des connexions et mémoire des révocations, `Serve` coupé / refusé / jamais démarré ; 65 avant : 29 avant ADR-0008 : Recording Tap — terminateurs, édition de ligne, échappements, prompts de secret ; +18 : tap exigeant, politique, admission, perte d'enregistrement ; +18 ADR-0009 : dérogation, admission-preuve, expiration)
cli/openbastion-cli                                            2 tests (ADR-0033 : onze demandes refusées avant le réseau — commande inconnue, URL, nom, rôles, mot de passe vide ou en argument, certificat absent —, aucun appel sans mTLS)
pkg/migrate                                                    5 tests (ADR-0030 : fichiers numérotés lus dans l'ordre et checksum, onze ensembles refusés — trou, doublon, nom, extension, vide —, un verrou par service, nom de service exigé, journal de ce qui est appliqué et de ce qui est inconnu ; le comportement contre PostgreSQL est dans `test/integration`)
pkg/refusalbudget                                             13 tests (le seau à jetons par identité des refus écrits dans l'audit, déplacé du Broker à ADR-0024 : rafale, débit, isolation par clé, balayage, horloge qui recule, défauts stricts ; partagé par le Broker et le Recorder)
pkg/webhook                                                    9 tests (ADR-0045 : URL vérifiée et jamais répétée, secret ≥ 32 octets, signature recalculée indépendamment, pas de redirection, délai, texte désarmé)
services/access/api-gateway/internal/application              19 tests (dont 1 ADR-0016 : défauts, bornes et unités du limiteur d'actions ; 8 ADR-0015 : en-tête jamais lu sans confiance, première adresse qui n'est pas un proxy, pair non déclaré, tout doute retombe sur le pair, clés normalisées, configuration acceptée, 23 formes douteuses refusées, défauts des limiteurs ; 7 ADR-0014 : unités sous leur nom, `Retry-After` vrai et arrondi au-dessus, épisode annoncé une fois, défauts stricts ; éviction : propriété contre une référence qui n'évince jamais, mémoire bornée, seau vidé jamais oublié avant d'être plein)
services/access/api-gateway/internal/interfaces                64 tests (dont 4 ADR-0036 : en-têtes de sécurité sur chaque réponse de `/ui/` et la page pour ses routes, rien hors du répertoire et lecture seule, répertoire refusé, rien sans `ADMIN_UI_DIR` ; dont 6 ADR-0019 : le Broker reçoit qui lit et avec quels rôles, pas le client ; rôles encodés ; sans jeton rien n'atteint le Broker ; ce que le Broker répond est relayé tel quel ; `502` sans adresse ; lecture hors budget ; 6 ADR-0017 : le Broker reçoit qui demande et avec quels rôles, pas le client ; sans jeton rien n'atteint le Broker ; `DELETE` dans le seau unique, `Retry-After` vrai, seau propre à l'utilisateur ; lecture et mauvaise méthode gratuites ; 9 ADR-0016 : rafale puis refus pour approve, reject et connect sans que le Broker voie les refusés, un seau pour les trois, distinct de celui de `POST /sessions` dans les deux sens, par utilisateur et non par adresse ni session, seules les trois routes sont comptées, `Retry-After` vrai, Gateway construit à la main strict, ligne de journal par épisode sans jeton, réponse du Broker relayée telle quelle ; 5 ADR-0015 : un seau par client derrière un proxy déclaré et un seul sans lui, rien ne se forge (pair non déclaré, gauche de l'adresse du proxy, lignes d'en-tête), budget de `POST /sessions` resté par utilisateur, `nil` ne fait pas oublier une déclaration ; 9 ADR-0014 : budget par utilisateur et non par adresse ni corps, compté avant la lecture du corps, le Broker jamais atteint par un refusé, `Retry-After` vrai, ligne de journal par épisode sans jeton, login et requêtes authentifiées disent la vérité ; 1 ADR-0013 : le 429 et son motif relayés tels quels ; 3 GET /sessions/{id}/recording ; 4 ADR-0012 : la liste porte l'identité du jeton et non celle du client, rôles encodés, aucun corps relayé ; 5 ADR-0011 : identité du jeton et non du corps, liste blanche des routes, 401 sans jeton)
services/access/authentication/internal/application            12 tests (dont 6 ADR-0035 : rôles de la table et compte `oidc:<sub>`, état pris une fois et expiré, aucun rôle refusé et rôles qui suivent les groupes, code refusé et jeton d'une autre tentative, désactivé sans configuration, table des rôles refusée)
services/access/authentication/internal/infrastructure          28 tests (dont 5 ADR-0035 du client OIDC : jetons RS256 et ES256 valides, vingt forgés ou mal adressés refusés, rotation et rythme des clés, PKCE et secret du client, fournisseur refusé ; dont 6 PostgreSQL TEST_DATABASE_URL, 4 clé de signature, 2 alg confusion JWT)
services/access/authorization/internal/application              12 tests (dont 6 RBAC/bootstrap)
services/access/authorization/internal/infrastructure            4 tests PostgreSQL (TEST_DATABASE_URL)
services/access/session-broker/internal/application            129 tests (dont 4 ADR-0034 : ce qui est passé son échéance expire et s'écrit comme une action du système, une fois ; audit coupé, les expirations attendent et s'écrivent au balayage suivant sans délai de grâce ; ce qu'un autre réplica a laissé, après le délai ; un service sans horloge donnée ; 13 tests du seau à jetons déplacés dans `pkg/refusalbudget` à ADR-0024 ; dont 5 ADR-0023 : un événement par demande de la page servie aux champs exacts, 25 listes = 25 événements, trois pages vides sans événement, rien de servi sans l'audit puis servi à son retour, rien d'écrit pour une liste non décidée ; 7 ADR-0021 : l'événement `session.read` au nom de qui a lu, écrit avant que la session soit servie, jamais sans lui ; requérant et décideur sans événement ni dépendance de l'audit ; un événement par lecture, sans budget ; 22 ADR-0020 : le seau — rafale, débit et unités, plafond même avant le balayage, isolation par identité, premier refus non écrit, valeurs non positives, mémoire bornée, seau non rempli gardé, horloge qui recule, concurrence — et le service — événement au nom de qui a demandé, rien pour ce qui n'est pas un refus, budget strict par défaut et réglable, refus identique budget épuisé, audit en panne, une ligne de journal par épisode, horloge du service ; 14 ADR-0019 : qui lit — demandeur, décideur, politique —, refus sans fuite, ordre, Authorization muette, base muette, une lecture n'écrit rien, requérant exact ; 7 ADR-0018 : ordre proxy puis enregistrement, marge, date, échec audité sous le nom de l'appelant, rejeu ; 12 ADR-0017 : terminaison par le demandeur ou une autorité, refus audité sous le nom de l'appelant, ordre session → appelant → état, fail-closed, course perdue ; 13 ADR-0013 : plafond par demandeur, libération, atomicité sous 40 goroutines, fail-closed, sans approbation ; 19 ADR-0012 : liste filtrée par l'autorité, fail-closed, une question par compte, bornes, notifications, identifiant de compte ; 10 break-glass : chaque verrou, audit fail-closed, extinction immédiate ; 19 double validation : auto-approbation, audit avant d'agir, horloge, règles du jour, propriété du connect)
services/access/session-broker/internal/infrastructure           62 tests (dont 7 ADR-0046 : le pool des instances du proxy — révocation demandée à toutes et confirmée par toutes, en parallèle, tickets à tour de rôle, repli, refus d'enregistrer, bornes ; recompté le 31 octobre 2026 ; notificateur break-glass sur pkg/webhook depuis ADR-0045, tests inchangés ; dont 3 ADR-0034 : contrat d'expiration mémoire et PostgreSQL — échéance stricte, plus proche d'abord, par lots, une fois, comparer-échanger perdu, à écrire jusqu'à la marque, délai — et huit balayeurs sur deux connexions, 300 sessions expirées une fois chacune ; dont 6 ADR-0018 du client HTTP de la révocation ; 6 ADR-0013 de plafond — contrat mémoire/PostgreSQL, course sur deux réplicas — et 6 de signature du webhook ; 6 `ListPending` — contrat mémoire et PostgreSQL, index partiel — et 10 du webhook ; 16 PostgreSQL TEST_DATABASE_URL, avec `break_glass`, la décision, le compare-and-swap concurrent et deux mises à niveau en place ; 2 magasin mémoire : compare-and-swap ; 2 client du proxy : 503 « recording unavailable » reconnu, pas un 409 ; `break_glass` transmis)
services/access/session-broker/internal/interfaces                35 tests (dont 2 ADR-0021 : l'événement sous le nom de l'appelant de la requête, `503` sans cause ni session ; 3 ADR-0020 : l'événement sous le nom de l'appelant de la requête, ce qui n'est pas un refus n'écrit rien, même réponse quel que soit le budget ; 6 ADR-0019 : l'appelant est la requête du Gateway et rien d'autre, codes, refus sans rien de la session, Authorization interrogée avec les rôles de la requête, `503` sans la cause, une lecture ne change rien ; 1 ADR-0018 : `503` sans la cause quand le proxy ne répond pas ; 4 ADR-0017 : le corps du Gateway et rien d'autre, codes, `503` sans la cause et cause dans le journal, Authorization interrogée avec les rôles du corps ; 3 ADR-0013 : 429 avec le plafond, autres refus restés 403, 503 sans la cause ; 6 ADR-0012 : liste, 400, 503 sans la cause, vide et non `null`, page bornée, `truncated` ; 503 pour un enregistrement indisponible, 409 pour le reste ; `breakGlass` : 403 avec la raison, 201 avec le drapeau ; 2 tables d'appelants ; 4 approbation : cycle complet, codes, 503 sans la cause, `connect` réservé au demandeur)
services/proxy/ssh-proxy/internal/infrastructure                 23 tests (+4 ADR-0018 : tickets d'une session et elle seule, concurrence ; AsyncRecorder, client du Command Recorder, SyncRecorder : classification des erreurs rejouables, Ready)
services/proxy/ssh-proxy/internal/interfaces                     15 tests (dont 9 ADR-0018 : route de révocation, 400/405, `503`, durée et plafond de la mémoire, `establish-session` refusé, et les règles d'appelants ; hook d'admission → 503 à EstablishSession ; `break_glass` porté jusqu'au ticket)
services/proxy/ssh-proxy/internal/sshcodec                       14 tests (dont 1 ADR-0018 : coupe pendant la poignée de main ; vrai protocole SSH, 3 participants ; enregistrement interactif avec prompt `sudo` ; 4 « enregistrer ou refuser » avec une cible qui rapporte chaque ligne reçue ; 6 break-glass et coupure à l'échéance)
services/vault/password-vault/internal/application               26 tests (dont 6 RBAC, 1 versionnement, 6 liste/désactivation de comptes, 2 lastRotatedAt, 1 bornage de pagination)
services/vault/password-vault/internal/infrastructure            14 tests (dont 8 PostgreSQL TEST_DATABASE_URL, 6 LocalKMS)
services/recording-audit/audit-service/internal/application       49 tests (dont 7 ADR-0045 : seul l'émetteur déclaré pousse une alerte, rien de ce que la chaîne a refusé ; dont 15 ADR-0032 : rien sans configuration, les mois plus vieux que la rétention partent et la chaîne restante se vérifie, rien ne part d'une chaîne qui ne se vérifie pas ni sans archive écrite, reprise après une panne avant la suppression et avant l'événement — une seule fois —, archive changée non suivie, début coupé trouvé avec ou sans archivage, point de contrôle modifié, retiré, déplacé ou forgé, ancre non archivée exigée, mois retenus gardés, clé non tenue nommée, chaîne réécrite sans clé avant toute ancre — en attente de suppression et après —, vecteur du MAC ; dont 5 ADR-0028 : une ancre par tête et rien pour une chaîne vide, l'ancre nomme ce que le processus a écrit et non ce que la base dit ensuite, la chaîne contre ses ancres, ancres illisibles sans verdict, vecteur du MAC d'ancre ; dont 7 ADR-0027 : clés, identifiant, fin de chaîne recalculée sans clé, rotation, émetteur, ligne sans clé, vecteur v3 ; dont 8 ADR-0026 : cinq frontières, format courant, chaîne héritée, versions, vecteurs figés, version inconnue sans hash, hash vide ; dont 2 ADR-0025 : bornes exactes acceptées, quinze formes refusées sans répéter la valeur ni toucher la chaîne ; dont 1 précision d'horodatage)
services/recording-audit/audit-service/internal/infrastructure    22 tests (dont 8 ADR-0045 : webhook d'alerte signé, renvois, abandon à 5, file bornée, URL jamais écrite ; 3 ADR-0032 du fichier d'archive : chaque champ, relu, privé, sans temporaire ; jamais écrasé ; chemins et noms refusés ; 2 ADR-0032 du fichier d'ancres : points de contrôle relus et ligne d'ancre inchangée au caractère près, lignes d'un autre genre refusées ; 1 ADR-0032 PostgreSQL : `DeleteThrough` exactement ou rien ; 4 ADR-0028 du fichier d'ancres : ajout et relecture dans l'ordre, fichier disparu illisible et non recréé, ligne qui n'est pas une ancre, chemins refusés ; 5 PostgreSQL TEST_DATABASE_URL, dont 1 ADR-0026 : `hash_version` relu tel qu'écrit)
services/recording-audit/audit-service/internal/interfaces        5 tests (dont 1 ADR-0028 : ancres illisibles → `503`, jamais `200` ; dont 1 ADR-0027 : l'émetteur est celui du certificat, pas du corps ; 1 d'appelants ; 2 ADR-0025 : codes et corps de chaque refus d'emit-event, erreur du store générique et journalisée)
services/recording-audit/command-recorder/internal/application   24 tests (dont 6 ADR-0024 : refus sous le nom de l'appelant, budget par identité, même refus écrit / supprimé / perdu, une ligne par épisode, lectures servies sans jeton dépensé, identifiant impossible ; dont 6 ADR-0022 : un événement par page aux champs exacts, page vide comprise, rien servi sans l'audit puis servi à son retour, pas de nom ⇒ refus sans rien interroger, un refus n'écrit pas de succès, une page que le store n'a pas lue n'est pas dans la trace ; ordre, lot tout ou rien, normalisation, pagination, RBAC fermé par défaut, refus identique qu'une session existe ou non, Ready)
services/recording-audit/command-recorder/internal/infrastructure 19 tests (dont 1 ADR-0022 : le client d'audit envoie l'événement champ pour champ et ne croit qu'un `200` ; chiffrement enveloppe ; contrat mémoire ; contrat PostgreSQL, lot atomique, visibilité inter-connexions et readiness : 10 TEST_DATABASE_URL)
services/recording-audit/command-recorder/internal/interfaces     6 tests (dont 2 d'appelants ; 1 ADR-0024 : `400` pour un identifiant impossible ; dont 2 ADR-0022 : la lecture sous le `callerId` du Gateway et `403` sans lui ; `503`/`500` au corps générique, cause au journal ; `/readyz` suit l'état du store, 503 sans exposer la cause ; `/healthz` ne suit que le processus)
test/integration                                                 74 tests (dont 1 ADR-0046 sur deux proxys SSH réels ; recompté le 31 octobre 2026 avec base ; dont 2 ADR-0045 sur processus réels ; dont 1 ADR-0035 sur processus réels et vraie PostgreSQL, fournisseur OIDC joué par le test : tout ou rien, budget de connexion, rôles de la table seulement, rejeu et état forgé refusés, rôles qui suivent les groupes en base, identité sans rôle refusée sans compte, pas de mot de passe, connexion à cheval sur un redémarrage ; dont 1 ADR-0034 sur processus réels et vraie PostgreSQL : bornes, une session inutilisée et une demande non décidée expirées en base, audit coupé puis rétabli — écrit une fois, sans acteur —, rien d'autre touché, deux Brokers sur 40 sessions ; dont 1 ADR-0033 sous COMPOSE_TEST : la pile docker-compose réelle, parcours du MVP sur les ports publiés, CLI, secrets absents des journaux, clés isolées, bases isolées, redémarrage ; dont 1 ADR-0032 sur processus réel et vraie PostgreSQL : configurations refusées, deux mois archivés au démarrage, chaîne restante vérifiée, début coupé et point de contrôle retiré trouvés ; dont 8 ADR-0030 : réplicas démarrés ensemble sur processus réels — 20 sur 20, base d'avant gardée et enregistrée, migration modifiée refusée, base en avance dite — et 7 de `pkg/migrate` sur vraie PostgreSQL ; dont 1 ADR-0028 sur processus réel et vraie PostgreSQL : réécriture entière au format v2 et fin coupée trahies par l'ancre, ancre modifiée, fichier disparu `503`, une ancre par tête, configuration fatale ; 1 ADR-0027 ; 1 ADR-0026 ; 1 ADR-0025 ; dont 2 ADR-0024 sur processus réels : refus sous le nom de qui a demandé, nom forgé écarté, budget de 3 sur onze refus, budget propre à chacun, lectures servies non comptées, refus identique l'audit tombé, `400` sans événement ; configuration fatale hors bornes et annonce vraie ; dont 1 ADR-0023 sur processus réels : chaque demande servie à l'approbateur est un événement sous son nom avant la réponse, nom forgé écarté, seulement la page servie, liste vide sans événement même l'audit tombé, `503` sans rien des demandes, puis servie et écrite à son retour, chaîne vérifiée ; 1 ADR-0022 sur processus réels : la lecture d'un enregistrement par Carol, un événement sous son nom avant la réponse, nom forgé écarté, dix-sept lectures dix-sept événements, refus sans événement, `503` sans les commandes avec l'audit tombé, puis servi et écrit à son retour, chaîne vérifiée ; 1 ADR-0021 sur processus réels : la lecture de Carol, un événement sous son nom avant la réponse, `503` avec l'audit en panne ; 2 ADR-0020 sur processus réels : refus audité sous le nom de qui a lu, requête forgée sans effet sur l'auteur, onze refus sur deux sessions = trois événements et onze `403`, budget propre à chaque identité, lectures servies et `404` sans événement, chaîne d'audit intacte ; configuration invalide, bornes et ligne de démarrage — **rouge avant** ; 1 ADR-0019 sur processus réels : le demandeur lit sans politique, un tiers et `nobody` reçoivent `403` sans rien apprendre, une requête forgée ne change rien, une politique sur le compte lit et sur un autre non, les politiques de terminaison et d'approbation ne lisent pas, inconnu `404`, sans jeton `401` — **rouge avant (4 affirmations sur 6)** ; plus quatre lectures forgées dans la table d'attaque mTLS ; 1 ADR-0018 sur processus réels : deux shells coupés, ticket mort, frappe sans effet, autre session intacte, session terminée non reconnectable, connect en vol, proxy arrêté puis relancé, corps invalides ; appels forgés vers `revoke-session` dans `mtls_flow_test.go` ; 1 ADR-0017 sur processus réels, huit sous-tests : refus sous le nom de l'appelant, corps forgé, approbateur sans politique de terminaison, autorité nommée dans l'audit, autre compte, demandeur sans politique, 404/409/401, refus jusqu'au budget ; 2 ADR-0016 sur processus réels : témoin sans budget (12 refus = 12 événements d'audit) puis budget de 3 (8 approbations, 3 événements), un seau pour les trois routes, budget propre à chaque utilisateur, lectures et `terminate` non ralentis, `Retry-After` vrai ; limites invalides et annonce du démarrage vraie ; 4 ADR-0015 sur processus réels : un seau par client derrière un proxy déclaré, personne ne choisit sa clé — dont un attaquant depuis 127.0.0.2 —, limites réglées qui s'appliquent, configuration douteuse et annonce vraie ; 4 ADR-0014 sur processus réels : budget d'un utilisateur sans droit, 60 par minute des requêtes authentifiées, login en rafale de 5 puis une par minute, limite invalide et annonce vraie ; 2 ADR-0013 sur processus réels : rafale d'un demandeur sur cinq processus avec signature vérifiée par un récepteur indépendant, plafond ou secret invalide ; 4 ADR-0012 sur processus réels : l'approbateur trouve la demande et le canal est prévenu, webhook refusant / bloquant / disparu, identifiant de compte refusé, URL inutilisable et annonce ; 3 mTLS sur huit processus réels : parcours complet + vingt-sept appels forgés + imposteur ; rotation d'un certificat et de l'autorité ; refus de démarrer ; dont 6 TEST_DATABASE_URL — redémarrage Vault, Authorization, Authentication, Audit, Session Broker, Command Recorder ; 2 « enregistrer ou refuser » sur huit processus réels ; 2 break-glass : huit processus réels + refus de démarrer sur une limite illisible ; 3 double validation : huit processus réels, refus de démarrer sur une valeur illisible, mode annoncé)
```

Compte vérifié par `grep -c "^--- PASS"` sur la sortie `go test -v`, pas estimé.

## v0.0.1, sixième lot : approbation des sessions ordinaires (ADR-0067)

Le compte peut exiger qu'une autre personne approuve une session ordinaire avec un ticket au format déclaré. Le réglage est audité par le Vault avant application ; le Broker attend une décision, applique la règle des quatre yeux et enregistre ticket, demande et décision avant tout effet. Le ticket est lié aux événements par le hash v4 de l'Audit Service (ADR-0068), avec détails bornés et migration additive ; les formats de hash antérieurs restent vérifiables. La Gateway borne aussi les changements du réglage par utilisateur. Les contrats REST, protobuf et les guides d'administration/configuration sont alignés.

**Vérifications mesurées dans ce sandbox.** `make build vet` vert sur tous les modules ; `make test` vert ; le scénario `TestApprovalFlow_AnotherPersonApprovesWithATicket_AcrossEightRealProcesses` passe sur huit vrais processus ; `make ui-test ui-build` passe, avec 40 tests Vitest et le build TypeScript/Vite ; le YAML OpenAPI parse. Les tests ciblés de l'Audit Service et du Session Broker passent aussi. **Pas de test PostgreSQL réel pour ce lot** : `TEST_DATABASE_URL` n'est pas défini ; l'aller-retour JSONB et l'application de la migration restent à vérifier avec la base dédiée.

## v0.0.1, septième lot : Video Recorder et API de replay (ADR-0070)

Le service Video Recorder, son flux d'ingestion gRPC mTLS, les métadonnées PostgreSQL et les objets S3 chiffrés sous Transit sont implémentés ; la Gateway expose le replay sous Authorization et audit préalable. Le producteur graphique RDP et le lecteur Admin UI restent à faire (ADR-0069 et décisions ultérieures).

**Mise à niveau Compose.** Une installation créée avant ADR-0070 n'a pas les nouveaux secrets vidéo dans son `.env`, que `init.sh` refuse à juste titre d'écraser. `init-recording.sh` crée maintenant un fichier supplémentaire `.env.recording` en mode `0600`, de façon additive et idempotente ; Compose accepte l'absence de ces variables tant que le profil recording n'est pas sélectionné. `video-recorder-db-init.sh`, exécuté uniquement par ce profil, crée le rôle et la base du Recorder dans un volume PostgreSQL existant. Il vérifie le propriétaire de la base, assigne le mot de passe déclaré à un rôle déjà existant, puis révoque les privilèges `PUBLIC`. Ce bootstrap reçoit brièvement le mot de passe superutilisateur PostgreSQL : le job est isolé sur le réseau interne, sans port publié, et la limite est notée dans `docs/security/known-limitations.md`. Le `.env` local existant n'a pas été lu ni modifié.

**Preuves mesurées.** `make build vet` vert sur tous les modules Go. Les tests ciblés mTLS, Gateway et Video Recorder comptent 156 lignes `--- PASS`, zéro échec. Les configurations Compose de production (profil vidéo activé et désactivé) et Base44 passent `docker compose config --quiet`. Les tests du script d'upgrade des secrets et du bootstrap PostgreSQL passent sur un volume Compose temporaire ; le contrôle confirme `video_recorder:video_recorder`. `make test-compose` passe : 9 scénarios de parcours MVP, plus les 2 tests d'upgrade, sur de vrais conteneurs ; la pile est arrêtée après le test et la règle temporaire de pare-feu retirée. `git diff --check` et `sh -n` sur les scripts modifiés passent. Les deux tests PostgreSQL du Video Recorder avaient également réussi avant cette reprise.

**Non vérifié.** `make vuln` a été tenté avec Go 1.27.3, puis avec la concurrence réduite ; `govulncheck` est tué par l'environnement (`signal: terminated`), même sur son premier module : aucun résultat de scan n'est établi. Un passage `-race` ciblé a réussi pour mTLS et Gateway, mais la compilation race du Video Recorder a été tuée pendant la compilation de `goccy/go-json`; elle n'est donc pas validée dans cette reprise. Le `make test-postgres` complet a échoué sur l'assertion préexistante `TestPostgresFlow_ReplicasStartingTogetherOnAFreshDatabase/.../a_database_from_before_versioned_migrations_keeps_its_data_and_is_recorded_as_version_1` (`schema_migrations_test.go:114`, « the upgrade is not said ») ; ce résultat n'a pas été comparé au commit précédent. Le démarrage Base44 avec le profil vidéo a échoué pendant l'extraction d'image (« no space left on device ») avant que la pile devienne saine. La suppression explicite des trois images OpenBastion de test non utilisées (`openbastion:base44-dev`, `openbastion-tools:dev`, `openbastion:dev`) a rendu environ 1,5 Go ; l'espace libre est ensuite passé de 2,0 à 3,2 Go (10 % au dernier relevé). Les volumes, l'image PostgreSQL active, les images de base préexistantes et les caches Docker non identifiés comme inutilisés ont été conservés.

**Limites restantes.** Aucun proxy RDP ni lecteur vidéo Admin UI ; aucun test de charge. Le compte S3 du Recorder dans le Compose possède `Admin` sur l'instance SeaweedFS dédiée pour créer le bucket. Les objets S3 orphelins ne sont pas purgés automatiquement. La validation runtime complète de Base44 et le scan `make vuln` restent à reprendre dans un environnement avec ressources suffisantes.

## v0.0.1, huitième lot : fondation de confiance RDP (ADR-0069/0071)

`pkg/rdp` contient la primitive Go qui parse une empreinte SHA-256 hexadécimale non vide, valide le DER du certificat feuille et compare son empreinte en temps constant. Le module est ajouté au workspace et aux portes build, vet et test. Les tests couvrent l'épingle correspondante, un certificat imposteur, une empreinte absente ou mal formée et un DER invalide ; une mutation locale de la comparaison a fait échouer les tests du certificat correspondant et de l'imposteur.

**Limite de cet incrément.** Il n'y a encore aucun binding cgo, aucune configuration de négociation NLA/TLS, aucun callback TLS du moteur RDP relié à cette vérification et aucun proxy RDP exploitable. L'examen préparatoire d'une bibliothèque native a montré que les API nécessaires au rôle de serveur n'étaient pas disponibles dans l'environnement testé ; l'intégration d'un moteur natif restait donc à valider. Les tests Go de la primitive ne prouvent ni l'ordre réel du callback TLS par rapport à CredSSP, ni la négociation sans repli, ni l'interopérabilité avec une cible.

**Vérifications mesurées pour cet incrément.** Les 8 tests de `pkg/rdp` passent sous `-race` ; `go vet` du module passe. `make build vet` et `make test` passent sur le workspace complet. Le rouge avant l'implémentation échouait à la compilation sur les fonctions et erreurs absentes. Pas encore de test natif cgo, d'intégration RDP, ni de mesure des garanties au niveau protocole.

**Extension préparatoire du callback TLS.** `VerifyPinnedCertificatePEM` accepte une chaîne PEM bornée à 1 Mio et 16 certificats, parse le DER de chaque certificat et compare le pin uniquement au premier certificat (la feuille du serveur cible). Les 11 tests passent sous `-race` ; une mutation qui vérifiait le dernier certificat de la chaîne est tuée par le test feuille/intermédiaire. Après cette extension, `make build vet` et `make test` passent à nouveau. Cette fonction n'est pas encore reliée à un moteur RDP.


## ADR-0071 — incrément 1 : contrat écran et pinning TLS explicite

**Livré dans la branche `rdp-vnc-proxy`** : `pkg/screenstream` définit le contrat binaire borné FRAME/HELLO/END et les événements d'entrée ; le module est inclus dans le workspace et les cibles build/test/vet. L'identité mTLS réservée est désormais `rdp-vnc-proxy`, autorisée par le Video Recorder pour l'ingestion et la readiness. `pkg/tlspin` reçoit les primitives d'empreinte SHA-256, la validation PEM bornée et une configuration TLS cible qui exige un pool de confiance explicite, le nom attendu et une correspondance du pin en plus de la validation standard. Le code utilisant `InsecureSkipVerify` n'est compilé que sous `-tags development`, conformément à l'autorisation limitée au développement ; il n'est pas disponible dans les builds de production.

**Vérifications mesurées dans le Codespace `codespaces-909fd6`** : `make build vet` et `make test` passent sur le workspace complet ; `go test -race -count=1 ./pkg/tlspin/... ./pkg/rdp/... ./pkg/screenstream/...` passe ; `go test -tags development -count=1 ./pkg/tlspin/...` passe ; `gofmt` et `git diff --check` sont propres. Mutation de sécurité : supprimer la vérification du pin fait échouer `TestServerConfigEnforcesStandardTLSAndPin/wrong_pin` ; fichier restauré et comparé octet par octet. Aucun moteur RDP/VNC ni relais WebSocket n'est livré par cet incrément.

**Contrainte de sécurité** : contrairement à la proposition initiale du §3 d'ADR-0071, la production n'utilise pas le pin comme unique ancre sans validation PKI. La chaîne et le nom sont validés par Go contre le `RootCAs` explicitement fourni, puis le pin de la feuille est vérifié. Les cibles auto-signées nécessitent une confiance explicitement configurée ; l'exception pin-only reste strictement développement.

## ADR-0071 — incrément 2 : cycle de vie du relais écran partagé

`pkg/proxycore.ServeScreen` réutilise le cycle de vie commun de `Listener.Serve` : enregistrement révocable avant admission, contrôle de disponibilité du Video Recorder avant de consommer le scope Vault à usage unique, purge du credential, audit et terminaison. Le break-glass est refusé pour les sessions graphiques. Les sessions RDP/VNC sont abstraites par `ScreenCodec`/`ScreenSession`; les frames sont validées et numérotées, enregistrées avant leur envoi au `ScreenSink`, et l'acquittement doit correspondre exactement au numéro de frame. Le recorder reçoit une copie indépendante des octets, de sorte qu'une mutation de son adaptateur ne puisse pas modifier l'image envoyée à l'opérateur. Le scellement du recording est tenté sur chaque sortie après l'ouverture de la session, y compris révocation et erreur, avec un contexte de nettoyage borné indépendant de l'annulation du relais.

**Tests ajoutés** : sept tests ciblés couvrent le chemin nominal, l'acquittement ambigu (aucune frame envoyée), le refus avant le fetch Vault quand le recorder est indisponible même si une admission antérieure est fournie, la séquence invalide, la révocation et l'échec du scellement. Une mutation qui retire le contrôle `ack == frame.Sequence` est tuée par `TestServeScreen_AmbiguousRecorderAcknowledgementNeverReachesOperator` ; le fichier a été restauré et comparé octet par octet.

**Vérifications mesurées dans le Codespace `codespaces-909fd6`** : `make build vet` et `make test` avec `TEST_DATABASE_URL` ont passé ; `make test-postgres` a passé, y compris `TestPostgresFlow` sur PostgreSQL 16 réel (169,755 s) ; `make test-integration` a passé (267,911 s, le scénario PostgreSQL conditionnel est ignoré puisque `TEST_DATABASE_URL` n'était pas exporté pour cette passe). Après les dernières modifications du relais, `go vet ./pkg/proxycore/... ./pkg/screenstream/...`, `go test ./pkg/proxycore/... ./pkg/screenstream/...`, `go test -race -count=1 ./pkg/proxycore/... ./pkg/screenstream/...` et `git diff --check` passent.

**Compose non validé** : `make test-compose` a été tenté sur la pile Compose réelle. Pendant la construction BuildKit des binaires Go, l'espace disque est tombé à 0 octet disponible (100 % utilisé). Le test a été interrompu à 419 s pour éviter de laisser le codespace sans espace ; aucun conteneur de la pile Compose n'avait démarré. Cette commande est donc **non concluante**, et non un test vert. Aucun cache ni image Docker n'a été purgé, pour ne pas supprimer d'artefacts hors du dépôt. Après l’arrêt du build, 626 Mio étaient libres sur le système de fichiers (98 % utilisé) ; la suite Compose doit être rejouée après récupération d'espace disque.

**Limites restantes** : aucun moteur RDP/VNC ne fournit encore `ScreenSession`; l'entrée clavier/souris n'est pas relayée, aucun code `END` stable n'est encore émis par `ServeScreen`, et le proxy réseau, la Gateway WebSocket et le lecteur Admin UI ne sont pas câblés. Aucun schéma PostgreSQL n'a été modifié dans cet incrément.


## ADR-0071 — sous-incrément VNC : client RFB et adaptateur ScreenCodec

`pkg/vnc` est ajouté comme module Go autonome au workspace et aux portes `build`, `vet` et `test`. Le client impose RFB 3.8, exige VeNCrypt 0.2 et choisit X509Plain avant X509Vnc ; il construit la configuration TLS via `pkg/tlspin.ServerConfig` (racines explicites, nom vérifié et empreinte SHA-256 de la feuille). Aucun mot de passe n'est envoyé avant la réussite du handshake TLS. Le chemin X509Vnc refuse un mot de passe de plus de huit octets avant le handshake TLS pour éviter toute troncature historique.

Le moteur lit l'initialisation RFB (dont `ClientInit`), impose un format pixel 32 bpp, demande Raw/CopyRect/DesktopSize/ExtendedDesktopSize/Cursor/LastRect, borne les rectangles et le framebuffer, convertit les mises à jour en PNG complètes et transmet les événements clavier/souris normalisés ; `RELEASE_ALL` relâche les touches et boutons suivis. Le presse-papiers reste fermé. Les frames ne sont pas abandonnées lorsque le consommateur ralentit : le backpressure bloque la lecture plutôt que de perdre des images destinées à l'enregistrement.

`services/proxy/rdp-vnc-proxy/internal/engine.VNCCodec` implémente désormais `proxycore.ScreenCodec`. Il exige un pool de racines explicite et les métadonnées Vault `TargetUser`, `TLSCertificateSHA256` et `TargetDomain`, puis construit le client VNC à partir du credential à usage unique. `proxycore.Credential` et `Fetched` transportent ces champs ; `Credential.Purge` les efface. Les clients Vault HTTP/gRPC et le stockage du Vault ne les alimentent pas encore : toute tentative sans ces valeurs échoue avant l'ouverture d'une connexion cible.

**Preuves ciblées** : le serveur RFB factice valide la négociation VeNCrypt/X509Plain, `ClientInit`, les credentials transmis dans TLS, le décodage du pixel vers PNG, les événements d'entrée et la fermeture TLS ; les tests refusent un pin erroné, les mécanismes d'authentification en clair et les mots de passe VNC tronqués. Les tests du module engine prouvent le refus avant dial si le pin ou les racines explicites manquent. `go test -race -count=1 -timeout=30s ./pkg/vnc/... ./pkg/proxycore/... ./services/proxy/rdp-vnc-proxy/...` et `go vet` ciblé passent.

**Ce que cela ne fait PAS** : `services/proxy/rdp-vnc-proxy` ne possède pas encore de serveur exécutable, de gestion des tickets, de client gRPC Video Recorder ni de WebSocket Gateway ; le Vault ne stocke ni ne délivre encore les métadonnées de confiance et le nom d'utilisateur requis. Aucun parcours VNC de bout en bout n'est disponible. Le moteur RDP reste à implémenter et n'est pas annoncé. La prochaine étape est le raccordement de ces métadonnées au modèle de compte, à la migration, aux contrats Vault et à son client proxy.

## ADR-0071 — incrément 3 : métadonnées TLS du Vault et épinglage via Gateway

Le modèle de compte, les magasins mémoire/PostgreSQL et la migration additive `008_screen_targets.sql` stockent désormais `tls_certificate_sha256` et `target_domain`. La contrainte SQL accepte uniquement les deux champs vides, ou les deux renseignés pour un compte VNC/RDP ; un compte SSH ne peut pas recevoir de pin TLS. Le Vault expose les métadonnées dans `GET /vault/v1/accounts/{id}` et `fetch-credential`, et `SetTLSPin` normalise le pin et le nom, exige le RBAC administrateur et écrit `vault.tls_pin_set` avant la modification. L'opération refuse les comptes SSH, tandis que `SetHostKey` refuse les comptes graphiques ; la rotation programmée reste indisponible pour VNC/RDP.

La Gateway expose `PUT /vault/accounts/{id}/tls-pin` en n'acceptant du corps que l'empreinte et le nom cible ; `actorId` et `actorRoles` sont injectés depuis le jeton vérifié. La réponse de refus `no_pinned_tls_pin` (409) est stable, le client Vault du Broker la mappe à `ErrAccountTLSNotPinned`, et l'API du Broker renvoie 409 sans répercuter de détails internes. Le client Vault du proxy SSH ignore les champs graphiques supplémentaires ; le client du proxy RDP/VNC sait maintenant les décoder.

**Vérifications mesurées dans `codespaces-909fd6`** : `make build vet` et `make test` passent sur tout le workspace ; les tests ciblés sous `-race` passent pour VNC, `proxycore`, Gateway, Session Broker, les proxies SSH/RDP-VNC et le Vault. `make test-postgres` a passé sur un PostgreSQL 16 jetable, incluant `TestPostgresFlow` (172,583 s). Après renommage vers le nom de migration ADR `008_screen_targets.sql`, `TestPostgresStore_SetTLSPin_RoundTripsGraphicalTargetIdentity` repasse sur une base PostgreSQL fraîche et confirme que les migrations 1 à 8 s'appliquent. `make test-integration` passe (279,533 s ; les cas explicitement PostgreSQL sont ignorés car `TEST_DATABASE_URL` est désactivé pour cette passe). Le YAML OpenAPI parse. Les mutations qui forgent `actorId` dans la Gateway et qui contournent l'audit de `SetTLSPin` sont tuées par leurs tests ; les deux sources ont été restaurées et comparées octet par octet. `git diff --check` passe.

**Limite de l'incrément** : aucun parcours RDP/VNC de bout en bout n'est activé. Le Session Broker sélectionne encore SSH uniquement ; le service `rdp-vnc-proxy` n'a pas encore de serveur exécutable, de gestion des tickets, de client Video Recorder ou de relais WebSocket Gateway. Le client VNC et `VNCCodec` sont des composants, pas encore un service connecté ; le moteur RDP reste à implémenter. `make test-compose` n'a pas été lancé localement, conformément à la consigne ; il reste couvert par GitHub Actions.


## ADR-0071 — incrément 4 : adaptateur gRPC du Video Recorder pour les sessions écran

`services/proxy/rdp-vnc-proxy/internal/infrastructure.VideoRecorderClient` implémente `proxycore.FrameRecorder` et `proxycore.ScreenRecorderGate`. Le constructeur vérifie le mode URL/TLS et épingle le pair gRPC à l’identité mTLS `video-recorder` ; `Ready` vérifie la readiness avant dépense du scope Vault. Chaque frame PNG est envoyée sur un flux bidirectionnel persistant par session et n’est considérée enregistrée qu’après un ACK de session et de séquence exacts. `Seal` envoie le marqueur terminal sur le même flux, attend l’ACK `Complete` et la fermeture propre. Les ACK tardifs ou ambigus ne permettent jamais de déclarer la vidéo complète ; les erreurs de séquence, les identifiants de session invalides et un enregistreur non prêt sont refusés. `Close` annule les flux ouverts et ferme la connexion gRPC.

Le module `services/proxy/rdp-vnc-proxy` déclare maintenant explicitement ses dépendances gRPC/protobuf et les remplacements locaux des modules du workspace, et fonctionne aussi hors `go.work`.

**Vérifications locales** : `GOWORK=off GOPROXY=off go test ./...` et `go vet ./...` du module proxy passent ; `make build vet` et `make test` passent sur le workspace ; `go test -race ./services/proxy/rdp-vnc-proxy/...` passe ; `git diff --check` passe. Les tests du client couvrent readiness, flux de frames, scellement terminal, ACK incorrect, saut de séquence, ID invalide et validation de l’URL/TLS. Aucun test Compose n’a été lancé localement.

**Limite** : l’adaptateur n’est pas encore instancié par `cmd/rdp-vnc-proxy` (qui reste à créer). Il manque encore le serveur de contrôle/tickets, le routage du Session Broker, le transport écran Gateway/WebSocket et l’UI opérateur. Cette étape est le raccordement de l’enregistreur, pas une session VNC/RDP de bout en bout.

## ADR-0071 — incrément 4 : runtime, routage du Broker et relais WebSocket Gateway

Le binaire `cmd/rdp-vnc-proxy` est maintenant compilable et démarre sous l'identité mTLS `rdp-vnc-proxy`. Il exige un fichier PEM de racines cibles explicite (`TARGET_TLS_ROOTS_FILE`), raccorde le Vault, l'Audit Service, le Video Recorder gRPC et `proxycore.ServeScreen`. Le contrôle HTTP expose l'émission et la révocation des tickets ainsi que l'attachement WebSocket. Les tickets proxy sont aléatoires, à usage unique, expirent à la date de session et sont supprimés lors d'une révocation ; RDP est refusé explicitement tant que son moteur n'existe pas. Les événements clavier/souris binaires sont bornés et validés avant d'atteindre le moteur, et le cycle de vie écran émet maintenant un message `END` à texte stable après le scellement.

Le Session Broker sélectionne un pool par protocole depuis la session stockée, et propage `protocol` à l'instance proxy. `vnc` va au pool `rdp-vnc-proxy`; `rdp` ne bascule jamais vers un autre moteur. La Gateway remplace le ticket VNC du corps par un cookie `HttpOnly; SameSite=Strict`, limité au chemin `/sessions/{id}/screen` et valable au plus 30 secondes. La route WebSocket n'accepte pas le bearer token ni le ticket en URL, vérifie l'origine par la politique WebSocket same-origin, consomme l'attachement une fois, n'autorise qu'un socket actif par session et limite à dix upgrades par utilisateur et par minute avant de relayer les messages binaires sous mTLS vers le proxy. Le ticket proxy et l'adresse interne ne sont pas renvoyés au navigateur.

**Vérifications ciblées de cet incrément** : tests unitaires du runtime, du ticket proxy, des règles d'appelants, du routage de protocoles, du registre de cookies à usage unique, du contrat de connexion VNC sans fuite du ticket, du relais d'entrée vers `ScreenSession`, et des messages END ; les modules Gateway, Session Broker, RDP/VNC proxy, Video Recorder, `pkg/proxycore` et PKI passent les tests Go ciblés. Le YAML Compose de production parse avec `docker compose config --quiet`. Le profil de déploiement `rdp-vnc` exige `SCREEN_TARGET_CA_FILE` (PEM explicite) et doit être activé avec le profil `recording`.

**Limites restantes** : aucun moteur RDP ; le client VNC et le contrat de relais sont unit-testés mais aucun parcours VNC de bout en bout avec une vraie cible et une vraie session de navigateur n'a été exécuté dans cet incrément. Le lecteur Admin UI n'est pas encore raccordé au chemin `attach`, et la configuration du profil Compose avec une autorité cible réelle reste à valider. Ne pas annoncer RDP comme disponible.

## ADR-0071 — incrément 5 : socle de transport RDP strict

`pkg/rdp/transport.go` ajoute `DialHybrid`, premier étage du client RDP : adresse `host:port` explicite, pool de racines et nom TLS explicites, empreinte SHA-256 de la feuille obligatoire, requête X.224 sans cookie utilisateur et demande exclusive de `PROTOCOL_HYBRID`. Toute sélection de `PROTOCOL_RDP`, TLS seul, HYBRID-EX ou toute réponse de négociation mal formée est refusée avant l'ouverture TLS. Le transport n'est retourné qu'après validation de la chaîne, du nom et du pin TLS. Cette API ne prend aucun credential : aucun secret ne peut donc être envoyé avant la fin de cette étape. CredSSP/NTLMv2, MCS/GCC, capacités, décodage d'affichage, entrée et branchement au runtime restent à faire ; aucune session RDP n'est exposée.

**Preuves locales** : tests contre un serveur X.224/TLS factice, vérification de la demande HYBRID exclusive, refus des protocoles dégradés avant tout ClientHello, refus d'un pin imposteur, validation des configurations incomplètes, rejet de paquets mal formés ; `go test -race ./pkg/rdp/...`, `make build vet test` et `git diff --check` passent. Un fuzzer `FuzzReadConnectionConfirm` couvre le parseur de confirmation.

**Incident de validation local, résolu** : une passe complète `make test-integration` a échoué uniquement lors des builds Docker OpenLDAP/Samba, le magasin de contenu signalant un digest de couche manquant alors que le système de fichiers était à 97 %. `docker builder prune --all --force` puis `docker image prune --force` ont récupéré environ 2,1 Gio ; aucun volume Docker n'a été supprimé. Les deux tests LDAP concernés ont ensuite passé lors d'une exécution ciblée. La suite d'intégration complète n'a pas été relancée localement ; GitHub Actions reste la validation complète de référence. `TEST_DATABASE_URL` n'est pas configuré localement, les tests PostgreSQL locaux sont donc ignorés ; le workflow CI possède un job PostgreSQL dédié. Aucun test Compose n'a été lancé localement.


## ADR-0071 — incrément 6 : codec DER CredSSP TSRequest

`pkg/rdp/credssp.go` ajoute un encodeur/décodeur Go pur pour `TSRequest` : version 2–6, liste de jetons `negoTokens`, `authInfo`, `pubKeyAuth`, `errorCode`, `clientNonce`. Les champs ASN.1 sont explicitement taggés, ordonnés, bornés en taille/compte, et encodés en DER canonique. Le parseur refuse BER à longueur indéfinie, longueur DER non canonique, champ inconnu/dupliqué/hors ordre, structure imbriquée incorrecte, version non supportée, payload trop grand et nonce d’une taille incorrecte. Les octets de jetons sont opaques : cette tranche n’implémente ni SPNEGO, ni NTLMv2, ni envoi de credential, ni authentification CredSSP. Le runtime RDP reste désactivé.

Tests : round-trip de tous les champs, vecteur DER initial figé, cas malformés et bornes ; `go test -race ./pkg/rdp/...`, fuzzing `FuzzParseTSRequest` pendant 10 s (~152 000 entrées) et `make build vet test` passent. `git diff --check` et `gofmt` sont aussi vérifiés. La suite d’intégration complète n’a pas été relancée sur cette tranche ; aucun code d’authentification réel n’est activé.


## ADR-0071 — incrément 7 : parseur SPNEGO strict

`pkg/rdp/spnego.go` parse les formes DER SPNEGO `InitialContextToken` / `NegTokenInit` et `NegTokenResp`. Les listes de mécanismes sont limitées à NTLM OID ; Kerberos et les OID inconnus sont refusés. Les champs sont uniques, ordonnés, bornés à 16 Kio et les OID doivent être canoniques DER. Les états `reject` et `request-mic` sont refusés, car aucune vérification de MIC n’existe. Les jetons NTLM et MIC sont conservés comme octets opaques et ne constituent jamais une preuve d’identité.

Les tests couvrent les deux structures, les champs opaques, le refus des mécanismes non pris en charge, les états de négociation refusés, les octets surnuméraires et la borne de taille ; un fuzzer couvre les deux parseurs. Ce composant n’est pas branché au transport CredSSP et ne met en œuvre ni NTLMv2, ni preuve cryptographique, ni transmission de credential. Le runtime RDP reste désactivé.

## ADR-0071 — incrément 8 : primitives NTLMv2 et validation AV_PAIR

`pkg/rdp/ntlmv2.go` ajoute les primitives cryptographiques NTLMv2, sans construire ni envoyer de message NTLMSSP : dérivation `NTOWFv2` (MD4 du mot de passe UTF-16LE, puis HMAC-MD5 de `Uppercase(username) + domain`), construction du blob client, `NTProofStr`, réponse LMv2 et `SessionBaseKey`. Le challenge client de 8 octets est produit par `crypto/rand`. `NTLMv2Response.Purge` efface les champs de réponse et de clé exposés ; les buffers intermédiaires manipulables sont effacés au terme du calcul.

`ParseNTLMv2AVPairs` valide les longueurs, les chaînes UTF-16LE, l'unicité des identifiants et le terminateur EOL final ; la taille est bornée à 16 Kio et 64 attributs. Les attributs inconnus restent opaques et sont conservés. `MsvAvTimestamp` est supporté : le FILETIME serveur est utilisé dans le blob NTLMv2 et entraîne `LMChallengeResponse = Z(24)`. `MsvAvTargetName` et `MsvAvChannelBindings` restent refusés jusqu'à leur liaison au pair TLS épinglé ; seul `MsvAvFlags.MIC_PRESENT` est accepté. NTLMv1 et LMv1 ne sont pas implémentés.

Le vecteur Microsoft MS-NLMP §4.2.4 vérifie `NTProofStr`, la réponse LMv2 et `SessionBaseKey`. `NTProofStr` est la preuve du client ; NTLMv2 n’expose pas de preuve serveur distincte dans cette couche. Tests négatifs sur AV_PAIR et identités, test de purge, génération aléatoire, et fuzzer `FuzzParseNTLMv2AVPairs`.

**Vérifications sous Go 1.27.3 (outil fixé par ADR-0052)** : `make build vet` et `make test` passent sur tout le workspace ; `go test -race ./pkg/rdp/...` passe ; fuzzing AV_PAIR 10 s (152 345 exécutions) passe ; `make vuln` passe sur les modules Go et les deux lockfiles npm (aucune vulnérabilité appelée ; `openpgp` demeure seulement signalé au niveau du module `x/crypto`, non importé) ; YAML parse, `gofmt` et `git diff --check` passent. Sept mutations de sécurité (unicité AV_PAIR, fail-closed MIC/timestamp/target-name/channel-binding, calcul du proof, challenge aléatoire, purge) sont toutes tuées et la source est restaurée octet par octet.

**Limite** : aucune authentification NTLMv2 n'est branchée au SPNEGO/CredSSP. Le code ne lit pas encore un `CHALLENGE_MESSAGE`, ne construit pas `AUTHENTICATE_MESSAGE`, ne valide pas de MIC, ne lie pas l'identité à la cible TLS et ne transmet aucun credential. RDP reste désactivé. `make test-compose` et les tests d'interopérabilité avec une cible Windows réelle ne sont pas exécutés dans cette tranche.

## 2026-11-03 — ADR-0071, incrément 9 : codecs NTLMSSP et MIC

`pkg/rdp/ntlmssp.go` ajoute les codecs du profil NTLMSSP strict :

- `MarshalNTLMSSPNegotiate` émet le profil Unicode/NTLM/AlwaysSign/ESS/TargetInfo, sans OEM, LM-key, NTLMv1, SIGN, SEAL, KEY_EXCH ni VERSION. Le champ Version fixe est nul ; les security buffers vides pointent sur l'offset 40.
- `ParseNTLMSSPChallenge` valide la signature/type, les flags réellement offerts, le champ Version nul, les security buffers, leurs bornes et leur non-chevauchement, l'alignement UTF-16LE, le challenge serveur non nul et la liste AV_PAIR bornée. Le header fixe est de 56 octets.
- `NTLMv2ServerTargetInfoForProof` conserve le TargetInfo serveur octet pour octet pour le NTProof ; `MsvAvFlags.MIC_PRESENT` est posé ensuite dans le blob AUTHENTICATE.
- `MarshalNTLMSSPAuthenticate` vérifie le NTProof, le blob et le TargetInfo attendu, lie le LMv2 au client challenge, sérialise LMv2 + NTLMv2, aligne les offsets UTF-16LE, laisse Version nul et calcule le MIC HMAC-MD5 sur NEGOTIATE + CHALLENGE + AUTHENTICATE (MIC nul pendant le calcul). `EncryptedRandomSessionKey` reste vide car KEY_EXCH n'est pas négocié.

Le timestamp serveur `MsvAvTimestamp` est maintenant supporté : son FILETIME remplace le timestamp local du blob et la réponse LM est `Z(24)` selon MS-NLMP. Les AV `MsvAvTargetName` et `MsvAvChannelBindings` restent refusés jusqu'à leur liaison cryptographique au pair TLS épinglé. La liaison TLS `pubKeyAuth`, le dialogue CredSSP, le chiffrement `authInfo`, MCS/GCC et l'affichage restent absents. Aucun credential n'est transmis et le runtime RDP reste désactivé.

Tests et contrôles réalisés :

- `GOTOOLCHAIN=go1.27.3 go test ./pkg/rdp/... -count=1` : OK.
- `GOTOOLCHAIN=go1.27.3 go test -race ./pkg/rdp/... -count=1` : OK.
- Fuzz `FuzzParseNTLMSSPChallenge` et `FuzzParseNTLMv2AVPairs`, 10 secondes chacun : OK.
- 11 mutations ciblant downgrade, buffers, Version, alignement Unicode, proof NTLMv2, LMv2, clé de session, MIC et MIC_PRESENT : toutes tuées.
- `make build vet test` : OK. `make vuln` : OK ; `govulncheck` ne détecte aucune vulnérabilité dans le code atteignable, mais signale des avis au niveau de modules requis non appelés ; `npm audit` retourne 0 vulnérabilité pour les deux workspaces UI.
- `make test-integration` sans `TEST_DATABASE_URL` : OK (`test/integration`, 203,652 s). Les scénarios PostgreSQL sont donc ignorés dans ce run.
- Le premier run d'intégration avait exposé un défaut du helper SSH de test : `Session.Shell()` peut renvoyer EOF après que le serveur a écrit le refus d'enregistrement. Le helper draine désormais stdout avant la requête shell et n'accepte EOF que si le message de refus attendu est reçu ; le test ciblé puis toute la suite d'intégration passent.
- Une tentative locale PostgreSQL avec une base fraîche non migrée a échoué avant les assertions (`audit_events` absent) ; ce conteneur n'est pas une base de test initialisée. La validation PostgreSQL dédiée reste confiée au job GitHub Actions PostgreSQL 16.
- Les tests Compose ne sont pas lancés localement, conformément à la consigne : ils restent dans GitHub Actions.

Références de protocole : MS-NLMP §§2.2.1.1–2.2.1.3 et §3.1.5.2.1. Les messages NTLMSSP ne sont pas encore branchés à SPNEGO/CredSSP ; aucune interopérabilité avec une cible Windows réelle n'est revendiquée.


## 2026-11-04 — ADR-0071, incrément 10 : timestamp serveur NTLMv2

- `ComputeNTLMv2Response` utilise les huit octets FILETIME de `MsvAvTimestamp` pour le blob NTLMv2, sans dépendre de l'horloge locale de l'appelant.
- La présence de cet AV impose `LMChallengeResponse = Z(24)` (24 octets nuls) ; le validateur AUTHENTICATE n'accepte cette forme que si le timestamp est réellement présent et refuse une LM response non nulle.
- Sans timestamp serveur, le LMv2 reste calculé et lié au client challenge.
- Tests ciblés couvrent le remplacement du timestamp local, le contenu du blob, le security buffer `AUTHENTICATE_MESSAGE` et le refus d'une LM response non nulle.
- `MsvAvTargetName` et `MsvAvChannelBindings` restent refusés jusqu'à leur construction depuis le pair TLS épinglé. `pubKeyAuth`, le dialogue CredSSP, `authInfo`, MCS/GCC, l'affichage et l'entrée ne sont pas implémentés.

- Validation complémentaire de l'incrément 10 : `make build vet test`, `make vuln`, `make proto-lint`, `go test -race ./pkg/rdp/... -count=1`, les fuzzers NTLMSSP/AV_PAIR (10 s chacun) et `make test-integration` sont verts. L'intégration multi-processus a duré 226,162 s ; les tests PostgreSQL ont été ignorés localement faute de `TEST_DATABASE_URL` (la CI PostgreSQL 16 dédiée reste la preuve de ce périmètre). `git diff --check` et `gofmt` sont propres. Les tests Compose restent exécutés dans GitHub Actions, pas localement.

- Revue de protocole : le TargetInfo serveur reste inchangé pendant le calcul de NTProof. La clarification de l'incrément 11 ajoute `MsvAvFlags.MIC_PRESENT` uniquement après ce calcul dans le blob AUTHENTICATE, conformément à MS-NLMP §3.1.5.1.2.

## 2026-11-04 — ADR-0071, incrément 11 : NTLMv2 target-name et channel binding

- `Transport.NTLMv2Bindings` revalide le pin SHA-256 mémorisé, dérive le SPN `TERMSRV/<TLS server name>` depuis le nom vérifié par le handshake (DNS strict, IP canonisée), et le CBT depuis le certificat présenté sur la même connexion TLS épinglée.
- `tls-server-end-point` suit RFC 5929 : hash lié à l'algorithme de signature du certificat, SHA-256 en repli pour MD5/SHA-1, refus des signatures sans hash unique ; sérialisation GSS/NTLM et MD5 selon MS-NLMP.
- `NTLMv2TargetInfoWithClientBindings` et `MarshalNTLMSSPAuthenticateWithBindings` posent `MsvAvFlags.MIC_PRESENT` et ajoutent les AV_PAIR client TargetName/ChannelBindings après calcul de NTProof sur le TargetInfo original du serveur. Le MIC est calculé sur l'AUTHENTICATE final.
- Tests ciblés couvrent certificat absent/handshake incomplet, changement de certificat, SPN invalide, préservation de la preuve sur le TargetInfo serveur et substitution du SPN/CBT.
- Aucun dialogue CredSSP, pubKeyAuth ou authInfo n'est activé ; aucun credential n'est transmis et RDP reste désactivé.
- Validation finale : `make build vet`, `make test`, `go test -race ./pkg/rdp/... -count=1`, `make proto-lint` et `GOTOOLCHAIN=go1.27.3 make vuln` sont verts. Le scan govulncheck avec Go 1.27.3 ne trouve aucune vulnérabilité atteignable ; `npm audit` est propre pour les deux packages UI.
- `make test-integration` passe en 216,000 s. Les tests PostgreSQL sont ignorés faute de `TEST_DATABASE_URL` ; les parcours multi-processus non PostgreSQL passent. Les tests Compose restent dans GitHub Actions et n'ont pas été exécutés localement.


## 2026-11-04 — ADR-0071, incrément 12 : CredSSP v5/v6 public-key binding

- `Transport.NewCredSSPPublicKeyBinding` exige un handshake TLS achevé et revalide le pin SHA-256 de la feuille avant d'utiliser la clé publique du pair.
- Extrait le contenu du BIT STRING `SubjectPublicKey` depuis le `SubjectPublicKeyInfo` X.509 ; ne hash jamais le certificat entier ni le SPKI entier.
- Génère un `clientNonce` de 32 octets avec `crypto/rand` et calcule les hashes directionnels SHA-256 `CredSSP Client-To-Server Binding Hash\0 || nonce || SubjectPublicKey` et `CredSSP Server-To-Client Binding Hash\0 || nonce || SubjectPublicKey`.
- `VerifyServerToClientHash` vérifie en temps constant le hash attendu après déchiffrement par le futur GSS_Wrap.
- **Ce n'est pas encore un `pubKeyAuth` transmissible** : la protection GSS_Wrap/NTLMSSP (signature, sealing et séquences), l'échange TSRequest, SPNEGO et `authInfo` ne sont pas implémentés. Aucun credential n'est transmis et RDP reste désactivé.
- Tests : hashes indépendants, nonce et direction, pin TLS absent/différent, handshake incomplet, SubjectPublicKeyInfo invalide, retour serveur altéré ou tronqué.
- Validation de l'incrément 12 : `make build vet test`, `go test -race ./pkg/rdp/... -count=1`, `make proto-lint`, `GOTOOLCHAIN=go1.27.3 make vuln`, `gofmt` et `git diff --check` passent. `govulncheck` ne trouve aucune vulnérabilité atteignable ; certains modules requis contiennent des avis non appelés. `npm audit` retourne zéro vulnérabilité pour les deux workspaces UI.
- `make test-integration` passe : 287,742 s de tests (299,22 s pour la commande complète). Les tests PostgreSQL sont ignorés faute de `TEST_DATABASE_URL` ; les tests Compose restent réservés à GitHub Actions et n'ont pas été lancés localement.


## 2026-11-04 — ADR-0071, incrément 13 : protection GSS_Wrap NTLMSSP

- Branche de travail : feat/rdp-ntlm-gss-wrap, créée depuis main après fusion de la PR #26.
- Ajout de pkg/rdp/ntlmssp_seal.go : contexte client NTLMSSP, clés de signature/scellement directionnelles, RC4 persistant par direction, HMAC-MD5 et séquences indépendantes.
- Le profil NEGOTIATE exige SIGN, SEAL, 128 bits et Extended Session Security ; KEY_EXCH reste non négocié, donc SessionBaseKey sert d'exported session key.
- Le contexte n'accepte qu'une réponse NTLMv2 calculée par ComputeNTLMv2Response et un CHALLENGE issu du parseur strict ; server challenge et TargetInfo doivent correspondre exactement au proof calculé. Les erreurs de signature, rejeux, désordres et messages mal formés empoisonnent la direction concernée.
- Vecteur de référence MS-NLMP GSS_WrapEx ajouté, avec variante sans KEY_EXCH ; tests de clés directionnelles, NUL terminal, aller/retour, altération, rejeu, désordre, downgrade des flags et fermeture.
- Aucun branchement à TSRequest.pubKeyAuth/authInfo n'est fait dans cet incrément ; pas de dialogue CredSSP/SPNEGO complet, aucun credential transmis et runtime RDP toujours désactivé.

Validation :
- make build vet test : PASS.
- go test ./pkg/rdp/... -count=1 : PASS.
- go test -race ./pkg/rdp/... -count=1 : PASS.
- make proto-lint : PASS.
- GOTOOLCHAIN=go1.27.3 make vuln : PASS ; aucune vulnérabilité atteignable détectée, quelques avis subsistent dans des modules requis mais non appelés ; npm audit : 0 vulnérabilité dans les deux workspaces UI.
- make test-integration : PASS (247.583 s). Les tests PostgreSQL sont ignorés lorsque TEST_DATABASE_URL n'est pas défini. Les tests Compose restent réservés à GitHub Actions.
- git diff --check : PASS.
- Tests de mutation : retirer la comparaison HMAC fait échouer le test d'altération ; retirer l'incrément de séquence fait échouer le test de compteur. Les mutations ont été restaurées, puis les tests et la race suite sont repassés.

Nettoyage de l'environnement :
- go clean -cache, nettoyage Conda/npm et purge BuildKit ont libéré les caches régénérables.
- docker builder prune --all --force a récupéré 750.8 MB ; aucun volume Docker n'a été supprimé.
- overlay : 94 % utilisés avant nettoyage, 84 % après le nettoyage Docker (4.8 GB disponibles). Le build et les tests ont ramené l'usage à environ 86 % (4.2 GB disponibles).


## 2026-11-04 — ADR-0071, incrément 14 : raccordement TSRequest pubKeyAuth

- `pkg/rdp/credssp_exchange.go` ajoute `NewCredSSPClientBindingRequest` : v5/v6 uniquement, dernier jeton SPNEGO fourni par l'appelant, hash client→serveur scellé via NTLMSSP GSS_Wrap, `pubKeyAuth` et `clientNonce` dans le même TSRequest. L'appel consomme une séquence sortante et la requête ne doit être envoyée qu'une fois.
- `VerifyCredSSPServerBindingResponse` n'accepte qu'une réponse TSRequest avec les champs `version` et `pubKeyAuth`, vérifie la version, déroule le flux serveur→client, valide la signature/la séquence GSS_Wrap et compare le hash attendu en temps constant. Toute erreur ferme le contexte.
- Tests couvrent l'aller-retour client/serveur, le dernier jeton, le nonce, l'absence du hash en clair, les champs supplémentaires, la version, le hash faux, la signature altérée et le rejeu.
- Limites : pas de transport TLS ni de machine d'état SPNEGO/CredSSP ; le dernier jeton est fourni par l'appelant. `authInfo`, MCS/GCC, affichage et entrée restent à faire. Aucun credential n'est transmis et RDP reste désactivé.

Validation de l'incrément 14 :
- `make build vet test` : PASS.
- `go test -race ./pkg/rdp/... -count=1` : PASS.
- `make proto-lint` : PASS.
- `GOTOOLCHAIN=go1.27.3 make vuln` : PASS ; aucune vulnérabilité atteignable, quelques avis dans des modules requis mais non appelés ; `npm audit` : zéro vulnérabilité dans les deux workspaces UI.
- `make test-integration` : PASS (222.858 s) ; PostgreSQL ignoré faute de `TEST_DATABASE_URL`. Les tests Compose restent réservés à GitHub Actions.
- `git diff --check` : PASS.


## 2026-11-04 — ADR-0071, incrément 15 : machine d'état CredSSP/SPNEGO sur TLS

- Branche : `feat/rdp-credssp-spnego-state-machine`, créée depuis `main` synchronisé sur le merge PR #28 (`30103b5`).
- `pkg/rdp/spnego_marshal.go` encode les jetons SPNEGO client `NegTokenInit` (NTLM uniquement + NTLMSSP NEGOTIATE) et `NegTokenResp` final (NTLMSSP AUTHENTICATE).
- `pkg/rdp/credssp_client.go` ajoute `Transport.EstablishCredSSP` : TSRequest initial, validation de la réponse SPNEGO `accept-incomplete`/NTLM, challenge NTLMSSP strict, preuve NTLMv2 + MIC, AV_PAIR TargetName/ChannelBindings issus du TLS épinglé, AUTHENTICATE + `pubKeyAuth` + nonce dans le dernier TSRequest, puis vérification de la réponse `pubKeyAuth` serveur.
- Négociation de version bornée au minimum entre version client et serveur, v5/v6 seulement. Lecture d'un TSRequest à la fois, longueur DER canonique et borne 64 Kio ; délai par défaut 10 s, annulation de contexte, fermeture du transport sur tout échec ou état incertain. Le contexte NTLMSSP est remis dans `CredSSPClientSession` et doit être fermé explicitement.
- Le test bout en bout TLS factice vérifie la preuve NTLMv2, le MIC du transcript, les AV_PAIR client et `MIC_PRESENT`, le binding client→serveur, le retour serveur scellé, l'absence du mot de passe en clair sur le fil, ainsi que la négociation descendante v6→v5. Tests dédiés couvrent les encodages SPNEGO, les longueurs DER et l'annulation avant émission.
- `authInfo`/`TSCredentials` n'est pas construit ni transmis ; le mot de passe sert seulement à calculer NTProof et n'est jamais sérialisé. Kerberos, `request-mic`/`mechListMIC`, CredSSP hors v5/v6 et Remote Guard restent refusés. Pas d'interopérabilité Windows réelle revendiquée ; MCS/GCC, capacités, affichage et entrée restent absents. Le runtime et la route RDP restent désactivés.

Vérifications ciblées pendant l'implémentation : `go test ./pkg/rdp/... -count=1` et `git diff --check` passent. Les résultats des gates complètes sont consignés ci-dessous.

Validation finale de l'incrément 15 :
- `go test ./pkg/rdp/... -count=1` : PASS (5,0 s).
- `make build vet test` : PASS sur tous les packages (56,32 s).
- `go test -race ./pkg/rdp/... -count=1` : PASS (22,25 s).
- `make proto-lint` (`buf lint` + `buf generate`) : PASS.
- `GOTOOLCHAIN=go1.27.3 make vuln` : PASS ; zéro vulnérabilité atteignable détectée. Des avis subsistent dans quelques modules requis mais non appelés ; `npm audit` retourne zéro vulnérabilité dans `web/admin-ui` et `web/openbastion-icons`.
- `make test-integration` : PASS (237,746 s pour `test/integration`). Les tests PostgreSQL sont ignorés faute de `TEST_DATABASE_URL`. Aucun test Compose n'a été lancé localement ; ils restent réservés à GitHub Actions.
- `gofmt -l` ne retourne aucun fichier ; `git diff --check` : PASS.
- Espace disque après les validations : 4,2 Go disponibles (87 % utilisés). Aucun nettoyage destructif n'a été nécessaire.


## 2026-11-04 — ADR-0071, incrément 16 : TSCredentials / authInfo

- `pkg/rdp/credssp_credentials.go` encode `TSCredentials` type 1 et `TSPasswordCreds` en DER, avec `domainName`, `userName` et `password` UTF-16LE. Domaine vide accepté ; username/password obligatoires ; UTF-8 invalide et tailles > 256/256/1024 octets (domain/username/password) refusés, alignées sur les bornes NTLMv2. Les buffers UTF-16LE et les assemblages DER temporaires sont effacés après copie.
- `Transport.EstablishCredSSP` envoie maintenant `authInfo` uniquement après validation du `pubKeyAuth` serveur. `authInfo` est le résultat de `NTLMSSPClientSecurityContext.WrapClientToServer(TSCredentials)` ; la signature GSS_Wrap précède le ciphertext. Le TSRequest final n'accepte/émet que `version` + `authInfo`.
- La séquence sortante GSS_Wrap reste continue : `pubKeyAuth` client utilise le compteur 0, `authInfo` utilise le compteur 1. Le contexte NTLMSSP est fermé immédiatement après l'envoi ; le TLS vérifié reste possédé par `CredSSPClientSession` jusqu'à `Close`.
- Envoi unique, pas de retry après erreur/écriture incertaine ; toute erreur après début de négociation ferme le transport. Le buffer Password fourni par l'appelant est emprunté en lecture seule et n'est pas effacé par la bibliothèque ; l'appelant doit le purger.
- Le faux serveur TLS vérifie l'authInfo réellement reçu : forme TSRequest stricte, absence de texte mot de passe UTF-8/UTF-16LE en clair, déchiffrement et vérification du type TSCredentials + des trois valeurs. Les tests unitaires couvrent Unicode BMP et hors BMP, domaine vide, champs invalides/surdimensionnés, champ authInfo exclusif et altération de signature avec empoisonnement de séquence. Le faux serveur TLS vérifie aussi qu’un hash `pubKeyAuth` serveur invalide entraîne la fermeture sans aucun octet `authInfo` envoyé.
- Limites : mot de passe seulement ; carte à puce et Remote Guard refusés. Aucune validation Windows/RDS réelle. Kerberos/SPNEGO MIC, MCS/GCC, capacités, affichage et entrée restent à faire. Le runtime et la route RDP restent désactivés.

Validation finale de l'incrément 16 :
- `make build vet test` : PASS sur tous les modules (38,35 s).
- `go test ./pkg/rdp/... -count=1` : PASS ; 76 tests de premier niveau mesurés avec `go test -v ./pkg/rdp/... -count=1 | grep -c '^--- PASS'`.
- `go test -race ./pkg/rdp/... -count=1` : PASS (6,10 s).
- `make proto-lint` (`buf lint` + `buf generate`) : PASS.
- `GOTOOLCHAIN=go1.27.3 make vuln` : PASS ; zéro vulnérabilité atteignable détectée. Certains modules requis contiennent des avis non appelés ; `npm audit` : zéro vulnérabilité dans `web/admin-ui` et `web/openbastion-icons`.
- `make test-integration` : PASS (252,780 s). Les tests PostgreSQL sont ignorés faute de `TEST_DATABASE_URL`. Aucun test Compose n'a été lancé localement ; ils restent réservés à GitHub Actions.
- Trois mutations de sécurité tuées sur trois : suppression de GSS_Wrap détectée par le faux serveur TLS ; acceptation de champs TSRequest inattendus détectée par le validateur strict ; omission de la vérification `pubKeyAuth` serveur détectée parce que le client délègue alors des credentials sur un binding invalide.
- `gofmt` ne retourne aucun fichier ; `git diff --check` : PASS.
- Espace disque après les validations : 4,2 Go disponibles (87 % utilisés).
- Rouge sur le commit précédent : non applicable directement, car les tests de cette tranche ciblent le nouveau contrat `authInfo` et les API de sérialisation/protection qui n'existaient pas avant l'incrément.


## 2026-11-04 — ADR-0071, incrément 17 : Basic Settings Exchange MCS/GCC

- Branche : `feat/rdp-mcs-gcc-connection`, créée depuis `main` après fusion de la PR #30.
- `pkg/rdp/mcs_gcc.go` encode le MCS Connect-Initial BER [APPLICATION 101] et le GCC Conference-Create-Request PER/T.124, avec `Duca`, DomainParameters, `CS_CORE` 32 bpp + `PROTOCOL_HYBRID` et `CS_SECURITY` avec une capacité 128 bits valide (champ standard ou extension de locale française). HYBRID reste obligatoire, donc ces capacités ne sont pas utilisées ; le serveur doit confirmer `SC_SECURITY` none/none. Aucun canal virtuel n'est demandé ; `CS_NET` est donc omis.
- `CredSSPClientSession.ConnectMCS` enchaîne après l'envoi réussi de `authInfo`, avec deadline, annulation, transition à usage unique et fermeture terminale en cas d'erreur. Le contexte est revalidé après acquisition du verrou et avant toute écriture ; un faux serveur TLS vérifie la fermeture terminale en cas d'annulation pendant la lecture de la réponse. Un faux serveur TLS vérifie aussi qu'aucun MCS n'est envoyé avant la délégation des credentials.
- Le parseur de réponse vérifie MCS Connect-Response [APPLICATION 102], la structure des DomainParameters BER (valeurs ignorées conformément au protocole), GCC Conference-Create-Response et `McDn`, puis `SC_CORE`, `SC_SECURITY` et `SC_NET`. Il accepte l'absence du champ optionnel `earlyCapabilityFlags`. Seul le profil HYBRID, chiffrement RDP standard désactivé, canal global 1003 et zéro canal virtuel est accepté. Les longueurs BER/PER, blocs inconnus/dupliqués et versions serveur sont bornés.
- Validation : `make build vet test proto-lint` PASS (Go 1.27.1) ; `go test ./pkg/rdp/... -count=1` PASS ; `go test -race ./pkg/rdp/... -count=1` PASS ; 88 tests RDP de premier niveau mesurés ; fuzz `FuzzParseMCSConnectResponse` PASS (63 234 exécutions en 5 s, 0 nouvelle entrée intéressante) ; `GOTOOLCHAIN=go1.27.3 make vuln` PASS, aucune vulnérabilité atteignable ; certains modules requis ont des avis non appelés ; `npm audit` zéro vulnérabilité dans les deux workspaces UI.
- `make test-integration` avec BuildKit a échoué sur deux extractions de couches Debian (`content digest ... not found`) dans les tests LDAP. `DOCKER_BUILDKIT=0 make test-integration` : PASS (252,405 s), y compris les deux parcours LDAP. PostgreSQL ignoré faute de `TEST_DATABASE_URL` ; tests Compose non lancés localement, réservés à GitHub Actions.
- Rouge mesuré sur `origin/main` (`8c8accf`) : les tests de l'incrément ne compilent pas avant l'ajout de l'API MCS/GCC. Quatre mutations tuées sur quatre : protocole, chiffrement RDP, canal virtuel et clé H.221.
- `gofmt` et `git diff --check` passent. Espace disque après validation : 3,5 Go disponibles (89 % utilisés), aucun nettoyage destructif.
- Limites : pas encore d'Erect Domain, Attach User, Channel Join, capacités, Client Info, affichage ni entrée ; aucune interopérabilité Windows/RDS réelle ; runtime et route RDP restent désactivés.


## 2026-11-04 — ADR-0071, incrément 18 : MCS Channel Connection

- `pkg/rdp/mcs_channel.go` encode Erect Domain Request, Attach User Request et Channel Join Request. Le premier est conforme au vecteur normatif `04 01 00 01 00` ; l'Attach User Confirm décode l'identifiant utilisateur PER avec son offset 1001. Les Channel Join Requests encodent l'initiateur de la même manière et les IDs de canal directement.
- `CredSSPClientSession.ConnectMCSChannels` s'exécute uniquement après `ConnectMCS`, rejoint dans l'ordre le canal utilisateur puis le canal I/O 1003, et exige pour chaque confirmation un résultat réussi et une correspondance stricte des trois identifiants. La session conserve l'ID utilisateur et l'état de connexion des canaux. Aucun canal statique n'est demandé ni accepté.
- Toute erreur, réponse mal formée, substitution de canal ou annulation après le début de l'échange ferme le TLS. L'opération est à usage unique, verrouillée et soumise à deadline/context.
- Tests : faux serveur TLS pour le parcours complet, rejet Attach User, mauvais Channel Join Confirm, annulation, séquence exacte, transitions à usage unique ; fuzzers sur Attach User Confirm et Channel Join Confirm.
- Rouge mesuré sur le commit précédent `4fb3546` dans un worktree détaché : les nouveaux tests échouent à compiler faute des API de l'incrément.
- Validation finale :
  - `make build vet test proto-lint` : PASS (42,4 s), compilation, `go vet`, tests de tous les modules et `buf lint`.
  - `go test ./pkg/rdp/... -count=1` : PASS ; 98 tests de premier niveau mesurés avec `go test -v ./pkg/rdp/... -count=1 | grep -c '^--- PASS'`.
  - `go test -race ./pkg/rdp/... -count=1` : PASS.
  - Fuzz `FuzzParseMCSAttachUserConfirm` : PASS, 39 466 exécutions en 3 s, 5 entrées intéressantes nouvelles ; `FuzzParseMCSChannelJoinConfirm` : PASS, 39 427 exécutions en 3 s, 5 entrées intéressantes nouvelles.
  - `GOTOOLCHAIN=go1.27.3 make vuln` : PASS ; aucune vulnérabilité atteignable dans les packages analysés, quelques avis restent dans des modules requis mais non appelés ; `npm audit` : zéro vulnérabilité dans `web/admin-ui` et `web/openbastion-icons`.
  - `DOCKER_BUILDKIT=0 make test-integration` : PASS (225,956 s). Les tests d'intégration à processus réels ont passé ; les scénarios PostgreSQL sont ignorés faute de `TEST_DATABASE_URL`. Aucun test Compose n'a été lancé localement : ils restent réservés à GitHub Actions.
  - Trois mutations de sécurité tuées sur trois : ignorer le résultat du Channel Join Confirm, accepter un canal confirmé substitué et ne pas fermer le transport sur réponse invalide font échouer les tests.
  - Rouge mesuré sur le commit précédent `4fb3546` dans un worktree détaché : les nouveaux tests échouent à compiler en l'absence des API Channel Connection.
  - `gofmt` ne retourne aucun fichier ; `git diff --check` : PASS.
  - Aucun test d'interopérabilité Windows/RDS réel n'a été exécuté ; le runtime et la route RDP restent désactivés.
- Limites : capacités, Client Info/licensing, affichage et entrée restent absents ; aucune interopérabilité Windows/RDS réelle ; runtime et route RDP toujours désactivés.


## 2026-11-04 — ADR-0071, incrément 19 : RDP Mandatory Capability Exchange

`pkg/rdp/mcs_capabilities.go` ajoute `CredSSPClientSession.ExchangeCapabilities`, appelable une seule fois après CredSSP, MCS Connect-Initial/Response et Channel Connection. Le client lit un MCS Send Data Indication sur le canal I/O 1003, exige l'initiateur serveur (1002), le PDU de segmentation complet et un Demand Active dont le Share Control Header, le Share ID, la source et toutes les longueurs sont cohérents. La phase Licensing précède normalement Demand Active ; elle n'est pas encore implémentée et le test injecte donc Demand Active directement après les Channel Joins.

Le parseur borne 32 Capability Sets, 2 Kio par bloc et le TPKT total ; il refuse les doublons, les longueurs invalides, les dimensions hors limites, tout profil autre que 32 bpp, l'absence des indicateurs Bitmap obligatoires, les flags d'entrée inconnus et l'absence des capacités General, Bitmap, Order, Pointer ou Input. Les champs que MS-RDPBCGR demande d'ignorer (padding, profondeurs bitmap legacy, caches pointer) restent ignorés. Les autres types sont conservés comme identifiants uniquement après validation de leur enveloppe ; leurs contenus ne sont pas interprétés ni activés.

Le Confirm Active utilise le Share ID serveur et l'identifiant de canal utilisateur attribué. Il annonce les cinq capacités minimales conformes : General, Bitmap 32 bpp sans négocier la réception de bitmaps compressés, avec rectangles multiples, Order niveau 1 mais sans ordre primaire, Pointer avec le flag Color Pointer obligatoire et sans cache, Input limité aux scancodes. Aucun fast-path, Unicode, événement souris étendu ou ordre primaire n'est annoncé. Le décodeur bitmap RAW 32 bpp est livré à l’incrément 23 ; les bitmaps compressés et les consommateurs pointer/input restent à implémenter avant l’activation du runtime. Le transport reste sous TLS HYBRID ; aucune sécurité RDP standard n'est activée. La transition est à usage unique, bornée par contexte/deadline et terminale en cas de réponse invalide ou d'écriture incertaine.

Le faux serveur TLS teste la séquence MCS Connect-Initial/Response, Erect Domain, Attach User, les deux Channel Joins, Demand Active et Confirm Active. Les tests couvrent les champs MCS substitués, les longueurs, les doublons, les capacités manquantes, les dimensions et les booléens. Un fuzzer couvre le parseur Demand Active.

**Limites restantes :** Licensing et Client Info ne sont pas implémentés ; aucune interopérabilité Windows/RDS n'est démontrée. Le décodage bitmap/ordres, l'entrée, le runtime et la route RDP restent désactivés. Les capacités client Order/Pointer/Input sont volontairement à zéro jusqu'à l'implémentation de leurs moteurs.

Validation finale de l'incrément 19 :
- `make build vet test proto-lint` : PASS (tous les modules, `go vet`, tests et `buf lint`).
- `go test ./pkg/rdp/... -count=1` : PASS ; 105 tests de premier niveau mesurés.
- `go test -race ./pkg/rdp/... -count=1` : PASS.
- Fuzz `FuzzParseRDPDemandActive` : 80 789 exécutions en 6 s, 2 entrées intéressantes nouvelles (7 au total).
- Six mutations de sécurité tuées sur six : doublon, fermeture terminale, limite de pixels, compression bitmap obligatoire, rectangles multiples obligatoires et SCANCODES obligatoire.
- Rouge sur le commit de base `456a1aff` dans un worktree détaché : échec de compilation des tests en l'absence de l'API nouvelle.
- `GOTOOLCHAIN=go1.27.3 make vuln` : aucune vulnérabilité atteignable dans les packages analysés ; quelques avis subsistent dans des modules requis mais non appelés. `npm audit` : zéro vulnérabilité dans Admin UI et openbastion-icons.
- `DOCKER_BUILDKIT=0 make test-integration` : PASS (217,088 s) ; scénarios PostgreSQL ignorés faute de `TEST_DATABASE_URL`. Aucun test Compose local, conformément à la consigne : GitHub Actions les exécute.
- `gofmt` et `git diff --check` : PASS. Pas de test Windows/RDS réel ; route/runtime RDP désactivés.


## 2026-11-04 — ADR-0071, incrément 20 : Client Info

Le package pkg/rdp/mcs_client_info.go construit le CLIENT_INFO_PDU après CredSSP et Channel Connection. Il utilise un MCS Send Data Request sur le canal global I/O 1003, avec le User Channel ID comme initiator, un Basic Security Header SEC_INFO_PKT et un TS_INFO_PACKET Unicode UTF-16LE. Les flags INFO_AUTOLOGON et INFO_FORCE_ENCRYPTED_CS_PDU sont activés. Le domaine, le nom d'utilisateur et le mot de passe ont un terminateur NUL obligatoire ; AlternateShell et WorkingDir restent vides.

Le mot de passe est transmis une seconde fois dans le champ Password du TS_INFO_PACKET, conformément à l'ouverture automatique d'une session RDP classique. Il a déjà été délégué dans authInfo CredSSP scellé ; les deux transmissions sont protégées par CredSSP/GSS_Wrap et TLS HYBRID. Le secret n'est ni conservé dans CredSSPClientSession, ni écrit dans les journaux ou l'audit. RDPClientInfo.Password est une tranche empruntée en lecture seule ; les buffers temporaires d'encodage sont effacés, et l'appelant doit effacer sa tranche après la transition. Les champs cb* excluent le terminateur et sont bornés à 510 octets UTF-16 (512 avec NUL). L'encodeur rejette UTF-8 invalide, NUL et caractères de contrôle pour l'identité ; les mots de passe peuvent contenir des contrôles non NUL. SendClientInfo est une transition unique, limitée au contexte/deadline et autorisée uniquement après CredSSP, MCS et les deux Channel Joins. Toute erreur de transport ou écriture incertaine ferme le TLS ; une entrée locale invalide laisse la session intacte. ExchangeCapabilities exige Client Info et licensingComplete=true. Aucun handler de Licensing ne peut encore positionner cet état en production ; après Client Info, la session reste bloquée sans consommer de PDU serveur. Les tests de capacités positionnent explicitement cet état de façon synthétique pour isoler le codec post-Licensing.

**Ce que cela ne fait PAS :** aucun PDU de Licensing n'est encore traité. Si un serveur envoie Server License Request ou Licensing Error Alert, aucun parseur ne le consomme encore. La session reste bloquée après Client Info ; ExchangeCapabilities refuse toute lecture tant que licensingComplete est faux. Le fixture du test de capacités simule un état post-Licensing, sans implémenter ni valider le protocole de licence. Aucun CAL n'est lu, stocké, émis ou renouvelé. Pas de validation Windows/RDS réelle, de finalisation, d'affichage, d'entrée ni d'activation de la route RDP.

Validation finale de l'incrément 20 :
- make build vet test proto-lint : PASS sur tous les modules Go, go vet, tests unitaires et buf lint.
- go test ./pkg/rdp/... -count=1 : PASS ; 112 tests de premier niveau mesurés.
- go test -race ./pkg/rdp/... -count=1 : PASS.
- Fuzz FuzzMarshalRDPClientInfo : 38 738 exécutions en 6 s, 31 entrées intéressantes nouvelles (34 au total).
- 17 mutations de sécurité tuées sur 17 : flags Unicode/auto-logon/TLS, SEC_INFO_PKT, longueurs cbDomain/cbPassword, contenu Password, canal MCS, initiator, séquencement, émission unique, identité/secret obligatoires, borne UTF-16, NUL, contrôles et UTF-8.
- Rouge mesuré sur le commit de base 97a5934 dans un worktree détaché : échec de compilation en l'absence des nouvelles API.
- GOTOOLCHAIN=go1.27.3 make vuln : aucune vulnérabilité atteignable dans les packages analysés ; quelques avis subsistent dans des modules requis mais non appelés. npm audit : zéro vulnérabilité dans Admin UI et openbastion-icons.
- DOCKER_BUILDKIT=0 make test-integration : PASS (291,076 s) ; scénarios PostgreSQL ignorés faute de TEST_DATABASE_URL. Aucun test Compose local, conformément à la consigne : GitHub Actions les exécute.
- gofmt, validation YAML par Ruby/Psych et git diff --check : PASS.
- Aucun test Windows/RDS réel ; Licensing, finalisation, affichage, entrée, runtime et route RDP restent à faire/désactivés.

## 2026-11-04 — ADR-0071, incrément 21 : Licensing Personal Terminal Server

Le client RDP ne saute plus l'étape Licensing. CredSSPClientSession.CompleteLicensing lit un SERVER_LICENSE_REQUEST sur le canal MCS global I/O, valide le MCS Send Data Indication, le canal serveur, le Security Header SEC_LICENSE_PKT, le préambule, ProductInfo, KeyExchangeList RSA, le certificat et les scopes. Il répond avec un CLIENT_NEW_LICENSE_REQUEST : ClientRandom aléatoire, premaster 48 octets chiffré RSA PKCS#1 v1.5, username ASCII imprimable et ClientName CS_CORE comme machine name. Le certificat RSA de Licensing peut être extrait d'une chaîne X.509 version 2 transportée dans le TLS authentifié ; si le BLOB est vide, la clé RSA du certificat TLS est utilisée. Clés inférieures à 1024 bits, certificats legacy propriétaires et clés non-RSA sont refusés.

Seul le ERROR_ALERT exact STATUS_VALID_CLIENT + ST_NO_TRANSITION + BB_ERROR_BLOB vide termine Licensing. PLATFORM_CHALLENGE, NEW_LICENSE, UPGRADE_LICENSE, toute erreur ou toute réponse inattendue ferment le TLS. licensingAttempted empêche les reprises ; licensingComplete n'est positionné qu'après validation de la réponse et restauration de la deadline. Le nom d'utilisateur est mémorisé pour le seul BLOB Licensing (jamais le mot de passe). Les buffers aléatoires, premaster, ciphertext et PDU temporaires sont effacés.

Le faux serveur TLS teste Client Info → Server License Request X.509 → New License Request (et déchiffre le premaster côté serveur) → STATUS_VALID_CLIENT → Demand Active/Confirm Active. Les parseurs ont des tests négatifs et des fuzzers dédiés. Le périmètre est volontairement Personal Terminal Server : aucun CAL, aucune émission/mise à niveau de licence ni Platform Challenge ; les noms d'utilisateur Licensing non ASCII et les certificats propriétaires legacy sont refusés. Aucun test Windows/RDS réel ; runtime et route RDP restent désactivés.


## 2026-11-04 — ADR-0071, incrément 22 : finalisation de la connexion RDP

`pkg/rdp/mcs_finalization.go` ajoute `CredSSPClientSession.FinalizeConnection`, accessible uniquement après CredSSP, MCS Channel Connection, Client Info, Licensing réellement validé et Demand Active/Confirm Active. Le client émet dans l’ordre strict les quatre PDU de finalisation : Synchronize (targetUser = canal serveur 1002), Control/Cooperate, Control/Request Control puis Font List vide (`FIRST|LAST`, entrée de 50 octets). Chaque message est encapsulé dans un MCS Send Data Request sur le canal global I/O 1003, avec l’identifiant utilisateur attribué et le Share ID reçu du serveur. Aucun en-tête de sécurité RDP standard n’est ajouté : le profil reste HYBRID/TLS, avec chiffrement RDP standard désactivé.

Le client attend et valide ensuite, dans l’ordre, Server Synchronize (targetUser = 0, comme recommandé par MS-RDPBCGR), Server Control/Cooperate, Server Control/Granted Control et Server Font Map. Le parseur vérifie TPKT/X.224, MCS Send Data Indication, initiateur serveur 1002, canal 1003, segmentation complète, Share Control/Data headers, Share ID, source, type de PDU, flux, longueurs et champs utiles. Le Font Map du profil minimal doit annoncer zéro entrée, `FIRST|LAST` et `entrySize=4`. Cooperate conserve grantId/controlId à zéro ; Granted Control doit retourner grantId=User Channel ID et controlId=canal serveur 1002. Le Server Synchronize accepte STREAM_UNDEFINED ou STREAM_LOW, le premier étant observé dans certaines implémentations. Une réponse inattendue, réordonnée, compressée, tronquée ou incohérente ferme TLS et rend la session terminale. `connectionFinalized` n’est posé qu’après validation des quatre réponses et restauration de la deadline.

Les échanges client→serveur sont envoyés en lot, dans l’ordre requis, avant la lecture des réponses : MS-RDPBCGR §1.3.1.1 précise que les PDU client de finalisation n’ont pas de dépendance sur les réponses serveur et peuvent être envoyés ensemble si leur ordre est respecté. Le serveur répond dans l’ordre Synchronize, Cooperate, Granted Control, Font Map ; Font Map clôt la séquence de connexion.

Tests : encodeurs des quatre PDU client, tests négatifs des en-têtes et champs serveur, faux serveur TLS vérifiant le lot client puis renvoyant les quatre réponses, contrôle des prérequis et de l’usage unique, fuzzer du parseur de finalisation. Aucun moteur graphique ou d’entrée n’est activé ; aucune route RDP n’est exposée.

**Limites restantes :** pas de magasin CAL ni de flux New/Upgrade License ou Platform Challenge ; certificats Licensing propriétaires legacy et noms Licensing non ASCII refusés ; pas d’interopérabilité Windows/RDS réelle. La finalisation protocolaire est exercée sur un faux serveur TLS, pas sur Windows/RDS. Le décodage bitmap compressé, les ordres graphiques, le pointeur, le clavier/la souris, le runtime RDP et sa route restent désactivés.

Références normatives : [MS-RDPBCGR §1.3.1.1 — Connection Sequence](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/023f1e69-cfe8-4ee6-9ee0-7e759fb4e4ee), [§2.2.1.14 — Client Synchronize](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/e0027486-f99a-4f0f-991c-eda3963521c2), [§2.2.1.16 — Client Request Control](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/4f94e123-970b-4242-8cf6-39820d8e3d35), [§2.2.1.19 — Server Synchronize](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/5186005a-36f5-4f5d-8c06-968f28e2d992), [§2.2.1.21 — Server Granted Control](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/ff7bae0e-cd13-4776-83b2-ef1f45e1fc41), [§2.2.1.18 — Client Font List](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/7067da0d-e318-4464-88e8-b11509cf0bd9), [§2.2.1.22 — Server Font Map](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/7ba6ba81-e4f4-46a7-9062-2d57a821be26).


Validation finale de l’incrément 22 :
- `make build vet test proto-lint` : PASS sur tous les modules, compilation, `go vet`, tests unitaires et `buf lint`.
- `go test -race ./pkg/rdp/... -count=1` : PASS.
- `FuzzParseRDPFinalizationResponse` : PASS, 65 410 exécutions en 5 s, 1 entrée intéressante nouvelle (12 au total).
- `DOCKER_BUILDKIT=0 make test-integration` : PASS (290,401 s) ; les tests de processus réels passent. Les scénarios PostgreSQL ont été ignorés faute de `TEST_DATABASE_URL`. Aucun test Compose n’a été lancé localement ; ils restent réservés à GitHub Actions.
- `GOTOOLCHAIN=go1.27.3 make vuln` : aucune vulnérabilité atteignable dans les packages analysés ; quelques avis restent dans des modules requis mais non appelés. `npm audit` : zéro vulnérabilité dans `web/admin-ui` et `web/openbastion-icons`.
- `git diff --check` : PASS. Aucun test d’interopérabilité Windows/RDS réel ; runtime et route RDP restent désactivés.


## 2026-11-04 — ADR-0071, incrément 23 : RDP Bitmap Update RAW 32 bpp

`pkg/rdp/mcs_bitmap.go` décode un MCS Send Data Indication complet sur le canal I/O global 1003, avec initiateur serveur 1002, puis valide le Share Data PDU `UPDATE` et le sous-type `UPDATE_BITMAP`. Le parseur contrôle TPKT/X.224, PER length, Share ID, source, stream, flags de compression et toutes les longueurs avant toute allocation. Il borne les rectangles à 64 et le cumul de pixels à 16 777 216 ; chaque rectangle doit être non vide, avoir des coordonnées inclusives cohérentes, rester dans le bureau négocié, être en 32 bpp non compressé et avoir exactement `width × height × 4` octets.

Les pixels TS_BITMAP_DATA bottom-up/BGRX sont convertis en RGBA top-down, alpha forcé à 255. Les données compressées (BITMAP_COMPRESSION et NO_BITMAP_COMPRESSION_HDR), les profondeurs non-32 bpp, les flags inconnus, les longueurs invalides et les données résiduelles sont refusés. Le Confirm Active n’annonce plus la capacité de réception de bitmaps compressés : aucun serveur conforme ne doit donc choisir un format que le client ne sait pas décoder. Le serveur peut néanmoins annoncer sa propre capacité de compression dans Demand Active ; cela ne vaut pas activation de la réception compressée côté client.

Tests : rectangle 2×2 avec vérification de l’inversion verticale et de la conversion BGRX→RGBA ; plusieurs rectangles ; cas négatifs sur TPKT, initiateur, canal, segmentation, Share Data Header, Share ID, stream, type d’update, compression, profondeur, nombre de rectangles, coordonnées, limites du bureau, tailles et données résiduelles ; fuzz du parseur. Le parseur traite un TPKT unique plafonné à 4096 octets ; le réassemblage MCS multi-segments et les grands rectangles restent à implémenter. Aucun ordre graphique, bitmap compressé, pointeur, clavier/souris ou runtime n’est activé ; ce parseur n’est pas encore raccordé à `CredSSPClientSession` ni à `proxycore.ScreenCodec`.

Références normatives : [MS-RDPBCGR §2.2.9.1.1.3.1.2 — Bitmap Update](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/cf8fed19-573e-4bc3-bd87-66d45d2a8af0), [§2.2.9.1.1.3.1.2.2 — Bitmap Data](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/84a3d4d2-5523-4e49-9a48-33952c559485), [§2.2.7.1.2 — Bitmap Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/76670547-e35c-4b95-a242-5729a21b83f6).

Validation de l’incrément 23 :
- `make build vet test proto-lint` : PASS sur tous les modules Go, `go vet`, tests unitaires et `buf lint`.
- `go test ./pkg/rdp/... -count=1` : PASS.
- `go test -race ./pkg/rdp/... -count=1` : PASS.
- `FuzzParseRDPBitmapUpdate` : PASS, 79 488 exécutions en 5 s, 13 entrées intéressantes nouvelles (15 au total).
- `DOCKER_BUILDKIT=0 make test-integration` : PASS (213,421 s) ; les tests de processus réels passent. Les scénarios PostgreSQL ont été ignorés faute de `TEST_DATABASE_URL`. Aucun test Compose local, conformément à la consigne : GitHub Actions les exécute.
- `GOTOOLCHAIN=go1.27.3 make vuln` : aucune vulnérabilité atteignable ; certains avis subsistent dans des modules requis mais non appelés. `npm audit` : zéro vulnérabilité dans `web/admin-ui` et `web/openbastion-icons`.
- `git diff --check` : PASS. Aucun test d’interopérabilité Windows/RDS réel ; le parseur n’est pas encore raccordé au runtime/ScreenCodec et la route RDP reste désactivée.


## 2026-11-04 — ADR-0071, incrément 24 : MCS Bitmap Receive Path borné

`readTPKTPacket` permet une limite TPKT propre à chaque chemin : le contrôle reste à 4 Kio et le lecteur bitmap est plafonné à 16 383 octets. Ce plafond entier est conservateur par rapport à la limite normative de 16 383 octets des MCS Send Data Request/Indication (MS-RDPBCGR §2.2). Il évite de relever globalement les limites de toutes les phases RDP.

`CredSSPClientSession.ReadBitmapUpdate` lit un seul Bitmap Update sur le TLS épinglé, après `FinalizeConnection` et `Demand Active` validés. Il applique deadline et cancellation, décode les pixels via le parseur RAW de l'incrément 23 et rend le transport terminal sur tout échec de lecture ou de protocole. Un TPKT de 63×63 pixels dépassant 4 Kio est testé sur faux serveur TLS ; le dépassement du plafond est refusé.

À l’incrément 24, seul un SDIN complet (`0x70`) par TPKT était accepté. Le réassemblage multi-segments est livré à l’incrément 25. Aucun bitmap compressé, ordre graphique, pointeur, entrée, adaptateur `proxycore.ScreenCodec`, runtime ou route RDP n’est activé ; aucune interopérabilité Windows/RDS réelle n’a été prouvée.

Validation de l’incrément 24 :
- `make build vet test proto-lint` : PASS sur tous les modules Go, compilation, `go vet`, tests unitaires et `buf lint`.
- `go test ./pkg/rdp/... -count=1` : PASS.
- `go test -race ./pkg/rdp/... -count=1` : PASS.
- `FuzzParseRDPBitmapUpdate` : PASS, 58 161 exécutions en 5 s, 1 entrée intéressante nouvelle (16 au total).
- `DOCKER_BUILDKIT=0 make test-integration` : PASS (210,248 s). Les tests PostgreSQL dépendant de `TEST_DATABASE_URL` ont été ignorés car la variable n’est pas définie. Aucun test Compose local, conformément à la consigne.
- `GOTOOLCHAIN=go1.27.3 make vuln` : aucune vulnérabilité atteignable ; quelques avis subsistent dans des modules requis mais non appelés.
- `npm audit --audit-level=low` : zéro vulnérabilité dans `web/admin-ui` et `web/openbastion-icons`.
- `git diff --check` : PASS. Aucun test d’interopérabilité Windows/RDS réel ; réassemblage MCS multi-segments, bitmaps compressés, adaptateur ScreenCodec, runtime et route RDP restent non implémentés/désactivés.


## 2026-11-04 — ADR-0071, incrément 25 : réassemblage MCS multi-segments des bitmaps

`ReadBitmapUpdate` accepte maintenant les MCS Send Data Indication segmentés sur le canal global I/O 1003. Chaque TPKT est toujours lu avec la limite stricte de 16 383 octets. Le lecteur valide séparément l’initiateur serveur, le canal, la priorité HIGH, les bits de padding réservés et le PER length de chaque fragment avant de toucher au buffer d’assemblage.

Le champ MCS `segmentation` est interprété comme un état de flux : `begin` seul ouvre un assemblage, zéro désigne un fragment intermédiaire, `end` seul clôt l’assemblage, et `begin|end` transporte un message complet non fragmenté. Les séquences sans `begin`, avec un second `begin`, avec un message complet au milieu ou avec des flags réservés sont rejetées. La session lit les fragments sous le même verrou, le même contexte et la même deadline ; une interruption, un dépassement ou une séquence invalide ferme le transport TLS et efface le buffer temporaire.

Les bornes sont explicites : cinq fragments au maximum, 16 383 octets par TPKT et 65 535 octets pour le Share Data PDU réassemblé (champ `totalLength` 16 bits). Ce lecteur mono-flux n’entrelace pas d’autres PDUs MCS et refuse l’extension T.125 `totalDataSize` V3 ; ces formes ne sont pas requises par le profil RDP pris en charge. L’assemblage est validé ensuite par le parseur Share Data/Bitmap existant ; aucune taille de bitmap n’est acceptée sur la seule base des fragments. Les pixels décodés restent indépendants du buffer réseau, lequel est effacé après traitement.

Tests : reconstitution d’un bitmap RAW 32 bpp de 120×120 pixels sur cinq fragments TLS ; validation des pixels après conversion BGRX→RGBA ; rejet d’une séquence répétant `begin` et fermeture terminale du transport. Les tests existants du chemin non fragmenté, des limites, des états et du fuzzer restent applicables.

Références normatives : [MS-RDPBCGR §2.2 — Message Syntax](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/b61e1c76-5d7c-4285-b61a-b69f85e4a0e2) (borne MCS Send Data à 16 383 octets) ; [MS-RDPBCGR — spécification complète](https://winprotocoldoc.z19.web.core.windows.net/MS-RDPBCGR/%5BMS-RDPBCGR%5D-220903.pdf), qui décrit les bits `begin` et `end` du champ MCS `Segmentation`.

**Limites restantes :** le parseur accepte uniquement les bitmaps RAW 32 bpp non compressés. Les ordres graphiques, les bitmaps compressés, le pointeur, le clavier/souris et l’adaptateur `proxycore.ScreenCodec` ne sont pas implémentés. Le runtime et la route RDP restent désactivés ; aucun test d’interopérabilité Windows/RDS réelle n’est revendiqué.

Validation de l’incrément 25 :
- `go test ./pkg/rdp/... -count=1` : PASS ; `go test -race ./pkg/rdp/... -count=1` : PASS.
- `make build vet test proto-lint` : PASS sur les packages Go, `go vet`, les tests et Buf lint.
- `FuzzParseRDPBitmapUpdate` : PASS, 64 507 exécutions en 5 s, 16 entrées intéressantes au total.
- `GOTOOLCHAIN=go1.27.3 make vuln` : aucune vulnérabilité atteignable détectée ; quelques avis subsistent dans des modules requis mais non appelés.
- `npm audit --audit-level=low` dans `web/admin-ui` et `web/openbastion-icons` : zéro vulnérabilité.
- `DOCKER_BUILDKIT=0 make test-integration` : PASS (218,635 s). Les scénarios PostgreSQL ont été ignorés faute de `TEST_DATABASE_URL`. Aucun test Compose local n’a été lancé.
- `git diff --check` : PASS. Aucun test d’interopérabilité Windows/RDS réel ; le runtime et la route RDP restent désactivés.


## 2026-11-04 — ADR-0071, incrément 26 : RDP framebuffer / ScreenStream

`pkg/rdp/RDPFramebuffer` applique les rectangles RGBA RAW du décodeur RDP dans un framebuffer complet à dimensions fixes (noir opaque à l’initialisation) et émet une trame PNG conforme au contrat `screenstream.Message`. Les rectangles partiels préservent les pixels précédents. Dimensions et pixels sont bornés ; chaque rectangle est validé avant mutation ; les zones précédentes sont restaurées si l'encodage ou la validation finale échoue. La séquence n'avance qu'après succès.

Cette brique est un adaptateur de format, pas encore un `proxycore.ScreenCodec` complet : elle ne réalise ni `Open`, ni lecture réseau, ni boucle `Frames`, ni entrée. Les bitmaps compressés, ordres graphiques, pointeur et clavier/souris restent non supportés. Les trames PNG supérieures à 4 Mio sont refusées conformément au contrat ScreenStream v1. Runtime et route RDP restent désactivés.

Validation de l’incrément 26 :
- `make build vet test proto-lint` : PASS sur l'ensemble des modules, `go vet`, tests et Buf lint.
- `go test ./pkg/rdp/... -count=1` : PASS, y compris la restauration du framebuffer après refus d'une PNG dépassant 4 Mio.
- `go test -race ./pkg/rdp/... -count=1` : PASS après les derniers changements.
- `FuzzParseRDPBitmapUpdate` : PASS, 60 275 exécutions en 5 s.
- `GOTOOLCHAIN=go1.27.3 make vuln` : aucune vulnérabilité atteignable détectée ; des avis subsistent dans quelques modules requis mais non appelés.
- `npm audit --audit-level=low` dans `web/admin-ui` et `web/openbastion-icons` : zéro vulnérabilité.
- `DOCKER_BUILDKIT=0 make test-integration` : PASS (203,567 s). Les tests PostgreSQL nécessitant `TEST_DATABASE_URL` sont ignorés car la variable n'est pas définie.
- `git diff --check` : PASS. `scripts/check-architecture-deps.sh` absent du dépôt ; aucun gate d'architecture de ce nom n'a donc été exécuté.
- Aucun test Compose local ni test d'interopérabilité Windows/RDS réel. Runtime et route RDP toujours désactivés.


## 2026-11-04 — ADR-0071, incrément 27 : RDP ScreenCodec et cycle des frames

`services/proxy/rdp-vnc-proxy/internal/engine.RDPCodec` relie le moteur RDP existant au contrat `proxycore.ScreenCodec`. L’ouverture exige un pool de racines explicite et les métadonnées Vault d’adresse, utilisateur, nom TLS et empreinte SHA-256. Le client déroule X.224/HYBRID + TLS épinglé, CredSSP NTLMv2 v6, MCS/GCC, Channel Connection, Client Info, Licensing, Capabilities et Finalization. La dimension du bureau retenue provient des capacités réellement négociées par le serveur, et non de la taille demandée au client.

La boucle de lecture récupère les `RDPBitmapUpdate`, les applique à `RDPFramebuffer` et publie les PNG complets sur `ScreenSession.Frames()`. L’annulation du contexte provoque la sortie de la lecture TLS ; `Close` ferme le transport et attend l’arrêt du lecteur. Le secret n’est pas copié dans un stockage persistant du codec : il est emprunté depuis `proxycore.Credential`, dont le cycle de vie assure la purge. Les erreurs de pin TLS et de négociation sont converties en codes `ScreenFailure` stables.

Tests : refus avant connexion lorsque les métadonnées TLS sont incomplètes ou que le pool de racines est absent ; mapping stable de l’erreur de pin ; boucle framebuffer avec un bureau simulé 2×1 (différent de la résolution demandée), vérification d’une trame ScreenStream valide, fermeture du client cible et fin sans erreur lors de l’annulation.

**Limites :** `Input` refuse explicitement les événements avec `screenstream.ErrUnsupported`. L’encodage RDP Input PDU et l’écriture concurrente sécurisée face à la lecture restent à faire ; bitmaps compressés et ordres graphiques restent refusés. Le `RDPCodec` n’est pas sélectionné par le binaire, le runtime et la route RDP restent désactivés. Le champ Vault `TargetDomain` est utilisé comme nom TLS cible ; le domaine AD distinct n’est pas transmis. Aucun test d’interopérabilité Windows/RDS réelle ni E2E avec le Video Recorder n’est revendiqué.

Validation de l’incrément 27 :
- `go test ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -race ./services/proxy/rdp-vnc-proxy/internal/engine ./pkg/rdp/... -count=1` : PASS.
- `make build vet test proto-lint` : PASS.
- `DOCKER_BUILDKIT=0 make test-integration` : PASS (249,495 s). Les tests PostgreSQL nécessitant `TEST_DATABASE_URL` sont ignorés ; aucun test Compose local.
- `GOTOOLCHAIN=go1.27.3 make vuln` : aucune vulnérabilité atteignable ; avis résiduels dans quelques modules requis mais non appelés.
- `npm audit --audit-level=low` dans Admin UI et icons : zéro vulnérabilité.
- `git diff --check` : PASS ; aucun test Windows/RDS réel ni E2E RDP/Video Recorder. Runtime et route RDP restent désactivés.


## 2026-11-04 — ADR-0071, incrément 28 : RDP Input PDU

Ajout de `pkg/rdp/mcs_input.go` : `CredSSPClientSession.SendInput` émet des `TS_INPUT_PDU` slow-path dans un Share Data PDU, encapsulé en MCS Send Data Request sur le canal I/O négocié. Types pris en charge : scan code Set-1 (DOWN/RELEASE, E0 extended), souris déplacement, boutons primaires gauche/milieu/droit et molette ±120 par cran. Le masque partagé ScreenStream/RFB (gauche, milieu, droit) est remappé aux flags RDP BUTTON1, BUTTON3, BUTTON2 ; les bits wheel-up/wheel-down sont aussi convertis en impulsions RDP sur front montant. Les lots sont limités à 128 événements. Les keysyms seuls, souris étendue et flags invalides sont refusés.

Le verrou de lecture et le verrou d’écriture TLS sont indépendants. `ReadBitmapUpdate` utilise `SetReadDeadline`, `SendInput` utilise `SetWriteDeadline`, et le verrou d’état n’est pas détenu pendant un read réseau bloquant. Un seul écrivain TLS est autorisé à la fois. Les erreurs/annulations d’écriture ferment le transport. L’adaptateur `RDPCodec.Input` suit les touches/boutons actifs et envoie leurs relâchements sur `InputReleaseAll` et à la fermeture avec un timeout de 2 secondes. L’état n’est mis à jour qu’après l’envoi réussi.

Tests : décodage structurel des PDU, scan codes normaux et étendus, key-up/down, boutons, molette, validation stricte, limites de lot, faux serveur TLS qui reçoit une entrée alors que la lecture bitmap est bloquée, tests engine de traduction et relâchement sur fermeture.

Limites : pas de keysyms/XKB, Unicode/fast-path, boutons souris étendus, synchronisation LED/clavier ou presse-papiers ; bitmaps compressés et ordres graphiques absents. Aucun test Windows/RDS réel. Runtime et route RDP restent désactivés.

Validation de l’incrément 28 :
- `go test ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` et `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `make build vet test proto-lint` : PASS.
- `FuzzMarshalRDPInput` : PASS, 62 618 exécutions en 5 s.
- `DOCKER_BUILDKIT=0 make test-integration` : PASS (284,562 s). PostgreSQL ignoré sans `TEST_DATABASE_URL` ; Compose ignoré sans `COMPOSE_TEST`.
- `GOTOOLCHAIN=go1.27.3 make vuln` : aucune vulnérabilité atteignable ; avis résiduels dans des modules requis mais non appelés.
- `npm audit --audit-level=low` Admin UI et icons : zéro vulnérabilité. `git diff --check` : PASS.
- Aucun test d’interopérabilité Windows/RDS réel ni E2E avec Video Recorder. Runtime et route RDP restent désactivés.


## 2026-11-05 — Incrément 29 : profil RDP6 ARGB à plans bruts

Le parseur `TS_BITMAP_DATA` accepte maintenant le flag `BITMAP_COMPRESSION` sur les rectangles 32 bpp. Le décodeur vérifie le `TS_CD_HEADER` (longueur exacte, `cbCompFirstRowSize=0`, scan width alignée sur 4 et taille décompressée cohérente), puis traite le `RDP6_BITMAP_STREAM` en format ARGB (`CLL=0`), sans subsampling ni RLE des plans. Les plans A (facultatif), R, G, B sont lus bottom-up puis normalisés en RGBA top-down ; sans alpha, celui-ci vaut 255. Un octet de padding final est accepté.

RLE des plans, AYCoCg, chroma subsampling, profondeurs autres que 32 bpp et toutes formes ambiguës restent refusés. Les bornes pixels/rectangles/TPKT/bitmapLength existantes sont conservées. Il s'agit d'un premier profil RDP6, pas de la prise en charge complète de la compression RDP. Le `bitmapCompressionFlag` du Confirm Active reste à zéro : cette capacité n'est pas négociée avec les serveurs tant que tous les profils nécessaires ne sont pas implémentés. Les ordres graphiques ne sont pas implémentés ; runtime et route RDP restent désactivés.

Tests ajoutés : décodage ARGB sans alpha, décodage avec alpha et padding, intégration Bitmap Update, cas négatifs du header et des modes non pris en charge, fuzzer `FuzzDecodeRDP6BitmapWithHeader`.


Validation de l’incrément 29 :
- `go test ./pkg/rdp/... -count=1` : PASS, y compris les lignes bottom-up du RDP6.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `make build vet test proto-lint` : PASS.
- `FuzzDecodeRDP6BitmapWithHeader` : PASS, 61 383 exécutions en 5 s.
- `DOCKER_BUILDKIT=0 make test-integration` : PASS (267,706 s). Les tests PostgreSQL nécessitant `TEST_DATABASE_URL` sont ignorés ; aucun test Compose local n’a été lancé.
- `GOTOOLCHAIN=go1.27.3 make vuln` : aucune vulnérabilité atteignable ; quelques avis demeurent dans des modules requis mais non appelés.
- `npm audit --audit-level=low` Admin UI et icons : zéro vulnérabilité. `git diff --check` : PASS.
- Aucun test Windows/RDS réel ni E2E RDP avec Video Recorder. Le `bitmapCompressionFlag` reste à zéro, runtime et route RDP désactivés.


## 2026-11-05 — Incrément 30 : RDP6 RLE des plans ARGB

Le bit RLE du FormatHeader est désormais accepté pour le seul profil ARGB CLL=0, sans chroma subsampling. Le décodeur traite indépendamment les plans alpha (facultatif), rouge, vert et bleu. Chaque plan est parcouru ligne par ligne avec des segments RAW/RUN ; le nibble haut du control byte indique le nombre de valeurs RAW et le nibble bas la longueur RUN. Les runs étendus 16+n et 32+n, les segments sans RAW (valeur de base zéro), ainsi que les deltas zig-zag signés des lignes suivantes sont gérés. Les valeurs reconstruites utilisent l'arithmétique octet modulo 256.

Les limites de sécurité restent strictes : segments bornés à la largeur de ligne, plan borné à width×height, longueur exacte du TS_CD_HEADER, consommation exacte de chaque plan et rejet des contrôles nuls, données tronquées, dépassements, segments vides et octets résiduels. Le padding optionnel reste limité au profil non RLE. Les plans sont recombinés en RGBA top-down. AYCoCg, chroma subsampling, perte de couleur et bits réservés restent refusés ; bitmapCompressionFlag reste à zéro dans Confirm Active.

Tests : vecteur normatif MS-RDPEGDI 3.1.9.2.3 (6×3), runs RAW/RUN et runs étendus, base zéro, deltas multi-lignes, quatre plans ARGB avec alpha et trois plans sans alpha, ordre bottom-up, entrées malformées, intégration Bitmap Update et fuzz dédié.

Validation :
- go test ./pkg/rdp/... -count=1 : PASS.
- go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1 : PASS.
- make build vet test proto-lint : PASS.
- FuzzDecodeRDP6RLEPlane : 63 458 exécutions en 5 s, PASS.
- Intégration processus réels : PASS (224,177 s). Les tests PostgreSQL sont ignorés faute de TEST_DATABASE_URL. Aucun test Compose local.
- GOTOOLCHAIN=go1.27.3 make vuln : aucune vulnérabilité atteignable ; npm audit : zéro vulnérabilité dans les deux workspaces UI.
- git diff --check : PASS. Le script scripts/check-architecture-deps.sh est absent du dépôt.

Aucune interopérabilité Windows/RDS réelle ; AYCoCg/subsampling, ordres graphiques, runtime et route RDP toujours désactivés.

Références : MS-RDPEGDI §2.2.2.5.1.2, §3.1.9.2 et §3.1.9.2.3.


## ADR-0071 — incrément 31 : Fast-Path Bitmap Update

Le lecteur RDP reconnaît désormais le framing Fast-Path directement sur TLS et le distingue du TPKT slow-path sans surconsommer le flux. Les longueurs à un ou deux octets sont validées avant allocation, avec un plafond conservateur de 16 383 octets. Le TPKT garde sa borne et son réassemblage MCS existants.

Le décodeur accepte un seul événement Fast-Path Bitmap Update non fragmenté et non compressé ; le corps bitmap réutilise le même parseur de rectangles RAW/RDP6 ARGB RAW/RLE que le slow-path. Un test TLS avec serveur factice traverse le lecteur de session complet. Le fuzzer Fast-Path couvre les entrées arbitraires.

La capacité FASTPATH_OUTPUT_SUPPORTED n'est pas annoncée au serveur. La fragmentation, la compression, les paquets contenant plusieurs événements, les ordres et événements pointeur Fast-Path restent refusés/non supportés. Aucune interopérabilité Windows/RDS réelle n'est revendiquée ; runtime et route RDP restent désactivés.


## 2026-11-05 — Incrément 32 : RDP6 AYCoCg avec CLL, sans subsampling

Le décodeur RDP6 traite désormais `CLL=1..7` comme le profil AYCoCg, conserve `CLL=0` pour ARGB et refuse toujours `CS=1`. Les plans sont interprétés comme A/Y/Co/Cg (alpha facultatif), avec Co/Cg signés et restauration par le niveau CLL avant la transformation inverse vers RGB. La transformation conserve l'alpha et borne les canaux RGB à 8 bits. Les modes RAW et RLE réutilisent les mêmes contrôles de longueur et de consommation exacte.

Tests ajoutés : AYCoCg CLL=1, chroma positive et négative, clamp de sortie, plan alpha absent, RLE AYCoCg et refus du chroma subsampling. Le `bitmapCompressionFlag` reste à zéro ; aucun test Windows/RDS réel, runtime ou route RDP activée.


Validation de l'incrément 32 :
- `go test ./pkg/rdp/... -count=1` : PASS.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `make build vet test proto-lint` : PASS sur tous les modules Go, `go vet`, tests unitaires et Buf lint.
- `FuzzDecodeRDP6BitmapWithHeader` : PASS, 65 038 exécutions en 5 s, avec seed AYCoCg.
- `GOTOOLCHAIN=go1.27.3 make vuln` : aucune vulnérabilité atteignable ; quelques avis subsistent dans des modules requis mais non appelés.
- `npm audit --audit-level=low` dans `web/admin-ui` et `web/openbastion-icons` : zéro vulnérabilité.
- `gofmt` et `git diff --check` : PASS. Aucun test Windows/RDS réel ; le `bitmapCompressionFlag` reste à zéro, runtime et route RDP restent désactivés.

## 2026-11-05 — Incrément 33 : RDP6 AYCoCg avec chroma subsampling

Le décodeur accepte désormais `CS=1` pour les profils AYCoCg (`CLL=1..7`). Les plans alpha et luma conservent la résolution bitmap ; les plans Co/Cg sont lus à `ceil(width/2) × ceil(height/2)`, en RAW ou RLE indépendant. La reconstruction réplique chaque échantillon chroma sur son bloc 2×2, en tronquant les blocs de bord pour les dimensions impaires. L'ordre bottom-up des plans est conservé jusqu'à la conversion RGBA top-down.

Le `TS_CD_HEADER.cbScanWidth` reste strictement vérifié et la largeur bitmap reste multiple de quatre, conformément à MS-RDPBCGR ; les hauteurs impaires sont prises en charge. `CS=1` avec `CLL=0` est refusé, comme tout bit réservé, plan tronqué, RLE hors dimensions, consommation inexacte ou octet résiduel ambigu. Les allocations restent bornées par les plafonds de pixels et `cbUncompressedSize`. Le `bitmapCompressionFlag` reste à zéro : le serveur n'est pas invité à émettre des profils compressés tant que les capacités RDP complètes et l'interopérabilité ne sont pas établies.

Tests : reconstruction RAW avec hauteur impaire et passage par Bitmap Update ; alpha pleine résolution ; RLE des plans Y/Co/Cg à leurs dimensions respectives ; rejet d'un plan chroma RLE tronqué et de `CS=1` en ARGB ; seeds RAW/RLE du fuzzer de conteneur.

Référence normative : [MS-RDPEGDI §3.1.9.1.3 — Chroma Subsampling and Super-Sampling](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/57507b94-41e6-41ff-a35e-c00211945ceb) et [§2.2.2.5.1 — RDP6_BITMAP_STREAM](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/9b422f69-8e05-4c6d-b6fb-fa02ef75a8f2).

Validation de l'incrément 33 :
- `make build vet test proto-lint` : PASS sur tous les modules Go, `go vet`, tests unitaires et Buf lint.
- `go test ./pkg/rdp/... -count=1` : PASS ; 167 résultats `--- PASS` mesurés.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `FuzzDecodeRDP6BitmapWithHeader` : PASS, 49 267 exécutions en 5 s.
- Contre-épreuves : 3 mutations tuées sur 3 (acceptation de CS avec CLL=0, index chroma horizontal sans facteur 2, décodage RLE des chromas à la résolution pleine) ; fichiers restaurés et `cmp` PASS.
- `.agents/settings/project.yaml` : parse YAML PASS ; `gofmt` et `git diff --check` : PASS.
- Aucun test Compose local, aucune interopérabilité Windows/RDS réelle ni E2E avec Video Recorder. Le `bitmapCompressionFlag` reste à zéro, le runtime et la route RDP restent désactivés.

## 2026-11-05 — Incrément 34 : premier ordre graphique RDP OpaqueRect

Le parseur slow-path `TS_UPDATE_ORDERS` prend en charge un profil primaire volontairement étroit : `TS_ENC_OPAQUERECT_ORDER` (0x0A). Il exige `TS_STANDARD`, un changement explicite vers OpaqueRect lorsque le type courant ne l'est pas, un unique octet `fieldFlags=0x7f` (les sept champs explicites), des coordonnées absolues signées 16 bits, une largeur et une hauteur strictement positives, et un rectangle entièrement inclus dans le bureau. Le triplet RGB est converti en pixels RGBA opaques et renvoyé sous forme de `RDPBitmapRectangle`, directement consommable par le framebuffer existant.

Le type d'ordre primaire courant est conservé entre les mises à jour TLS successives et n'est validé/commis qu'après le décodage complet de la mise à jour. Les comptes d'ordres sont bornés à 1 024 ; l'aire cumulée des rectangles ne dépasse pas `maxRDPDesktopArea`. Les PDU secondaires/alternatifs, autres types d'ordre, coordonnées delta, clipping bounds, champs omis, flux tronqués, comptes nuls/excessifs et octets résiduels sont refusés. Une mise à jour malformée ne retourne aucun rectangle et ne modifie pas l'état d'ordre. Le lecteur de session refuse également tout `TS_UPDATE_ORDERS` tant que le slot de capacité partagé n'a pas été négocié ; ce garde reste fermé dans le profil actuel.

**Ce que cela ne fait PAS :** aucun `PatBlt`, aucun autre ordre primaire, secondaire ou alternatif, aucun bounds/delta, aucun `TS_FP_UPDATE_ORDERS`, aucun état de champ omis. L'index de négociation `TS_NEG_PATBLT_INDEX` (0x01) représente à la fois PatBlt et OpaqueRect ; il reste donc entièrement à zéro dans Confirm Active. Ce parseur ne rend pas les ordres disponibles aux serveurs et ne justifie aucune activation du codec/runtime RDP. Les événements Fast-Path autres que Bitmap Update restent hors périmètre.

Tests : décodage de plusieurs OpaqueRect dans une mise à jour ; persistance du type entre deux PDU TLS ; rendu PNG via `RDPFramebuffer` ; rejet sur TLS des ordres non négociés ; rejets des drapeaux, ordres, champs, dimensions et données invalides ; fuzz du parseur ; état inchangé après erreur.

Références normatives : [MS-RDPBCGR §2.2.9.1.1.3.1 — Slow-Path Graphics Update](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/bd3c4df4-87b9-43dd-88cb-ce5b24698e19), [MS-RDPEGDI §2.2.2.1 — Orders Update](https://learn.microsoft.com/mt-mt/openspecs/windows_protocols/ms-rdpegdi/ef7c27f5-0977-46fe-a50e-f9a51d6ab90b), [MS-RDPEGDI §2.2.2.2.1.1.2 — Primary Drawing Order](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272) et [MS-RDPEGDI — PatBlt et slot de négociation partagé](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/bd4bf5e7-b988-45f9-8201-3b22cc9aeeb8).

Validation de l'incrément 34 :
- `go test ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 174 résultats `--- PASS` mesurés.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `FuzzParseRDPOrdersUpdate` : PASS, 48 233 exécutions en 5 s.
- Contre-épreuves : 6 mutations compilantes tuées sur 6 (bornes bureau, drapeaux de contrôle, masque des champs, type initial, persistance du type entre PDU, garde de négociation) ; restauration et `cmp` PASS pour chaque fichier.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; le slot de négociation reste désactivé et le runtime/route RDP restent désactivés.


## 2026-11-05 — ADR-0071, incrément 35 : PatBlt slow-path

Le décodeur des ordres slow-path prend en charge `PatBlt` uniquement pour le ROP `PATCOPY` (`0xF0`) et une brosse non mise en cache `BS_SOLID` (`0x00`). Le masque de champs est exactement `0x027f` (quatre coordonnées absolues, ROP, `BackColor`, `ForeColor`, `BrushStyle`) ; la couleur du rectangle provient de `ForeColor`. Le type primaire initial implicite PatBlt et les changements de type restent conservés entre PDU TLS. Le rendu est réutilisé par `RDPFramebuffer`.

Les ROP autres que PATCOPY, brushes null/hachées/pattern/cachées, coordonnées delta, bounds, champs omis, brush hatch/extra, autres ordres primaires/secondaires/alternatifs et Fast-Path Orders restent refusés. Le slot de négociation PatBlt/OpaqueRect reste désactivé : les profils stricts ne représentent pas encore le support complet que cette capacité annoncerait. Runtime et route RDP restent désactivés ; aucune interopérabilité Windows/RDS réelle n'est revendiquée.

Références : [MS-RDPEGDI PatBlt](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/bd4bf5e7-b988-45f9-8201-3b22cc9aeeb8), [Coord Field](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/870b982c-9abe-40cb-99d0-2c3f0cc5fb74), [Primary Drawing Order](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272), [Order Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/9f409c29-480c-4751-9665-510b8ffff294).

Validation de l’incrément 35 :
- Test rouge avant implémentation : `TestParseRDPOrdersUpdateDecodesSolidPatBlt` échoue sur le commit précédent (`ErrMCSConnection`), puis passe après ajout du décodeur.
- `GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, compilation, `go vet`, tests unitaires et Buf lint.
- `go test ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 178 résultats `--- PASS` mesurés.
- `FuzzParseRDPOrdersUpdate` : PASS, 49 161 exécutions en 5 s.
- Contre-épreuves : 5 mutations compilantes tuées sur 5 (ROP, style de brosse, masque de champs, bornes du rectangle, garde de négociation) ; tous les fichiers restaurés octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; le slot de négociation reste désactivé et le runtime/route RDP restent désactivés.


## 2026-11-05 — ADR-0071, incrément 36 : DstBlt slow-path

Ajout du profil DstBlt strict : `orderType=0x00`, masque de champs `0x1f`, quatre coordonnées absolues signées 16 bits et ROP explicite. Seuls BLACKNESS (`0x00`) et WHITENESS (`0xff`) sont convertis en rectangles RGBA opaques. Les ROP destination-dépendants restent refusés à ce stade.

Le type initial reste PatBlt, DstBlt doit être sélectionné explicitement par TS_TYPE_CHANGE. La session conserve les familles d'ordres rencontrées et refuse le flux si `dstBltEnabled` (index 0) ou `patBltOpaqueRectEnabled` (index partagé 1) n'est pas vrai, même si les ordres primaires sont globalement activés. Confirm Active ne déclare toujours aucun ordre ; DstBlt index 0 et PatBlt/OpaqueRect index 1 restent désactivés. Le runtime/route RDP restent désactivés.

Références : [MS-RDPEGDI DstBlt](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/87ea30df-59d6-438e-a735-83f0225fbf91), [Primary Drawing Order](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272), [ROP3 Operation Index](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/a9a85075-e796-45eb-b84a-f399324a1109).

Validation de l’incrément 36 :
- Test rouge avant implémentation : le décodeur refuse initialement DstBlt ; BLACKNESS/WHITENESS passent après ajout du profil strict.
- `GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, compilation, `go vet`, tests unitaires et Buf lint.
- `go test ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 181 résultats `--- PASS` mesurés.
- `FuzzParseRDPOrdersUpdate` : PASS, 50 276 exécutions en 5 s.
- Contre-épreuves : 7 mutations compilantes tuées sur 7 (ROP, masque, bornes, négociation DstBlt, négociation PatBlt/OpaqueRect, garde globale, type initial) ; tous les fichiers restaurés octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; les capacités DstBlt et PatBlt/OpaqueRect restent non annoncées, runtime/route RDP désactivés.


## 2026-11-05 — ADR-0071, incrément 37 : DstBlt DSTINVERT stateful

DSTINVERT (`0x55`) est désormais accepté comme opération destination-only typée sans buffer RGBA de remplacement. `RDPFramebuffer.Apply` inverse RGB dans la zone existante et préserve l'alpha ; les pixels précédents sont sauvegardés pour rollback en cas d'échec d'encodage PNG. Les ROP source/pattern dépendants et les autres ROP non implémentés restent refusés. Le garde de négociation DstBlt index 0 reste obligatoire ; Confirm Active, runtime et route RDP restent désactivés.

Test de bout en bout du framebuffer : PATCOPY peint une zone, DSTINVERT inverse les pixels et le PNG confirme les valeurs RGB inversées et alpha 255. Le fuzzer reçoit aussi un seed DSTINVERT.

Références : [MS-RDPEGDI DstBlt](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/87ea30df-59d6-438e-a735-83f0225fbf91), [ROP3 Operation Index](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/a9a85075-e796-45eb-b84a-f399324a1109).

Validation de l’incrément 37 :
- Test rouge avant implémentation : le parseur rejette DSTINVERT et le framebuffer refuse l'opération sans pixels de remplacement ; les tests passent après ajout du chemin stateful.
- `GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, compilation, `go vet`, tests unitaires et Buf lint.
- `go test ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 186 résultats `--- PASS` mesurés.
- `FuzzParseRDPOrdersUpdate` : PASS, 48 183 exécutions en 5 s.
- Contre-épreuves : 7 mutations compilantes tuées sur 7 (mode DSTINVERT, canaux rouge/bleu, payload de remplacement, opération inconnue, rollback PNG, limite cumulative de pixels) ; tous les fichiers restaurés octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; aucune capacité graphique n'est annoncée, runtime/route RDP désactivés.


## 2026-11-05 — ADR-0071, incrément 38 : PatBlt PATINVERT

PatBlt accepte désormais `PATINVERT` (`0x5a`) avec `BS_SOLID`. Le motif `ForeColor` est transmis sous forme de pixels RGBA bornés, puis le framebuffer applique un XOR sur les canaux RGB en préservant alpha. Le payload motif doit correspondre exactement à la surface du rectangle. Les autres ROP et brushes restent refusés ; le slot PatBlt/OpaqueRect reste non annoncé et la route/runtime RDP reste désactivée.

Référence : [MS-RDPEGDI ROP3 Operation Index — PATINVERT](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/a9a85075-e796-45eb-b84a-f399324a1109).

Validation de l'incrément 38 :
- Test rouge avant implémentation : PATINVERT est rejeté par le parseur ; le test framebuffer échoue avant le chemin XOR.
- `GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, compilation, `go vet`, tests unitaires et Buf lint.
- `go test ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 189 résultats `--- PASS` mesurés.
- `FuzzParseRDPOrdersUpdate` : PASS, 52 474 exécutions en 5 s.
- Contre-épreuves : 8 mutations compilantes tuées sur 8 (mode PATINVERT, XOR rouge/vert/bleu, alpha, longueur exacte du motif, BS_SOLID, ROP non supporté) ; tous les fichiers restaurés octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; le slot PatBlt/OpaqueRect reste non annoncé, runtime/route RDP désactivés.


## 2026-11-05 — ADR-0071, incrément 39 : PatBlt PATAND/PATOR

PatBlt accepte désormais `PATAND` (`0xA0`, D AND P) et `PATOR` (`0xFA`, D OR P) avec `BS_SOLID`. Le motif `ForeColor` est borné et validé avant mutation ; le framebuffer applique AND/OR sur RGB et préserve alpha. Les autres ROP, brushes et profils restent refusés. Le slot PatBlt/OpaqueRect n'est toujours pas annoncé et le runtime/route RDP restent désactivés.

Référence : [MS-RDPEGDI ROP3 Operation Index](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/a9a85075-e796-45eb-b84a-f399324a1109).

Validation de l'incrément 39 :
- Test rouge avant implémentation : les tests de décodage et de rendu PATAND/PATOR échouent sur le commit précédent (`ErrMCSConnection`), puis passent après ajout des deux ROP.
- `GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, compilation, `go vet`, tests unitaires et Buf lint.
- `go test ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 193 résultats `--- PASS` mesurés.
- `FuzzParseRDPOrdersUpdate` : PASS, 51 468 exécutions en 5 s.
- Contre-épreuves : 8 mutations compilantes tuées sur 8 (mapping PATAND/PATOR, opérateurs AND/OR, préservation alpha, longueur exacte du motif, BS_SOLID, refus des ROP non supportés) ; tous les fichiers restaurés octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; le slot PatBlt/OpaqueRect reste non annoncé, runtime/route RDP désactivés.


## 2026-11-05 — ADR-0071, incrément 40 : PatBlt NOTPATCOPY

PatBlt accepte désormais `NOTPATCOPY` (`0x0F`, `Pn`) avec `BS_SOLID`. Le parseur inverse les trois canaux de `ForeColor`, puis réutilise le remplacement RGBA opaque ; le résultat ne dépend donc pas des pixels précédents. Les autres ROP et brushes restent refusés ; le slot PatBlt/OpaqueRect reste non annoncé et runtime/route RDP désactivés.

Référence : [MS-RDPEGDI ROP3 Operation Index](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/a9a85075-e796-45eb-b84a-f399324a1109).

Validation de l'incrément 40 :
- Test rouge avant implémentation : les tests de décodage et de rendu NOTPATCOPY échouent sur le commit précédent (`ErrMCSConnection`), puis passent après ajout du ROP.
- `GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, compilation, `go vet`, tests unitaires et Buf lint.
- `go test ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 195 résultats `--- PASS` mesurés.
- `FuzzParseRDPOrdersUpdate` : PASS, 50 994 exécutions en 5 s.
- Contre-épreuves : 8 mutations compilantes tuées sur 8 (remplacement indépendant de la destination, inversion des trois canaux, index ROP, BS_SOLID, refus des ROP non supportés) ; tous les fichiers restaurés octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; le slot PatBlt/OpaqueRect reste non annoncé, runtime/route RDP désactivés.


## 2026-11-05 — ADR-0071, incrément 41 : ScrBlt SRCCOPY

Le sous-ensemble ScrBlt accepte `SRCCOPY` (`0xCC`) avec sept champs explicites. Source et destination doivent être entièrement dans le bureau ; les autres ROP, coordonnées delta, clipping et champs omis sont refusés. Le framebuffer copie une photographie de la source avant l'écriture pour préserver le comportement des rectangles chevauchants, avec rollback de destination en cas d'échec PNG. Le lecteur de session exige l'index de négociation ScrBlt 2 ; Confirm Active ne l'annonce toujours pas, et runtime/route RDP restent désactivés.

Références : [MS-RDPEGDI ScrBlt](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/a4e322b0-cd64-4dfc-8e1a-f24dc0edc99d) et [Primary Drawing Order](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272).

Validation de l'incrément 41 :
- Test rouge avant implémentation : le parseur rejette ScrBlt ; le test passe après ajout du profil SRCCOPY.
- `GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, compilation, `go vet`, tests unitaires et Buf lint.
- `go test ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 199 résultats `--- PASS` mesurés.
- `FuzzParseRDPOrdersUpdate` : PASS, 50 319 exécutions en 5 s.
- Contre-épreuves : 10 mutations compilantes tuées sur 10 (ROP SRCCOPY, limites source/destination, field mask, origine de copie, payload, état et garde de négociation) ; tous les fichiers restaurés octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; l'index ScrBlt 2 reste non annoncé, runtime/route RDP désactivés.

## 2026-11-05 — ADR-0071, incrément 42 : MultiDstBlt

`pkg/rdp/mcs_bitmap.go` décode maintenant le profil primaire MultiDstBlt destination-only : `fieldFlags=0x7F`, coordonnées d'ordre explicites, 1 à 45 rectangles dans un `VARIABLE2_FIELD` de longueur bornée et ROP limité à BLACKNESS, WHITENESS ou DSTINVERT. Seuls les rectangles de la liste delta sont rendus. Les deltas `left`/`top` s'accumulent ; `width`/`height` sont des dimensions absolues, répétées lorsque leur zero-bit est positionné. Les entiers signés empaquetés 7/15 bits sont contrôlés, et chaque rectangle passe par les bornes de bureau et les budgets communs de framebuffer.

Le slot de négociation 15 est indépendant et contrôlé par `ReadBitmapUpdate`, mais reste désactivé en production : Confirm Active n'annonce aucun ordre graphique. Le runtime et la route RDP restent désactivés. Aucun test Compose local ni interopérabilité Windows/RDS réelle n'est revendiqué.

Validation de l'incrément 42 :
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS (génération Buf, build, vet de tous les modules, tests unitaires complets et `buf lint`).
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 206 tests `--- PASS`.
- `FuzzParseRDPOrdersUpdate` : PASS, 103 750 exécutions en 5 s (4 workers).
- Contre-épreuves : 12 mutations compilantes tuées sur 12 (accumulation width/height, rectangle de tête, signes 7/15 bits, whitelist ROP, dimensions nulles, payload résiduel, zeroBits inutilisés, limite 45 rectangles, garde de négociation et field mask) ; sources restaurées octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; l'index MultiDstBlt 15 reste non annoncé, runtime/route RDP désactivés.


## ADR-0071, incrément 43 — MultiOpaqueRect

`MultiOpaqueRect` (`orderType=0x12`) accepte un profil strict à neuf champs : coordonnées absolues, RGB opaque et 1 à 45 rectangles delta bornés. Seule la liste delta est peinte ; le rectangle de tête n'est pas rendu. L'index de négociation 18 est vérifié indépendamment et n'est pas annoncé. Les champs omis, les deltas de coordonnées, les listes invalides et les rectangles hors bureau restent refusés. Runtime/route RDP désactivés ; aucune interopérabilité Windows/RDS réelle revendiquée.

Validation de l’incrément 43 :
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS (génération Buf, build, vet de tous les modules, tests unitaires complets et `buf lint`).
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 210 tests `--- PASS`.
- `FuzzParseRDPOrdersUpdate` : PASS, 76 670 exécutions en 5 s (4 workers).
- Contre-épreuves : 7 mutations compilantes tuées sur 7 (mapping RGB, liste delta seule, masque neuf champs, état de l'ordre, garde index 18, limite 46 rectangles et coordonnées négatives) ; source restaurée octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; l'index MultiOpaqueRect 18 reste non annoncé, runtime/route RDP désactivés.


## ADR-0071, incrément 44 — MultiPatBlt

`MultiPatBlt` (`orderType=0x10`) accepte un profil strict à quatorze champs explicites. Brosse `BS_SOLID` uniquement, origine nulle, hatch et sept octets BrushExtra nuls ; ROP restreint à PATCOPY/PATINVERT/PATAND/PATOR/NOTPATCOPY. Les rectangles rendus proviennent exclusivement de la liste delta bornée (1 à 45). L'index de négociation 16 est vérifié indépendamment et n'est pas annoncé. Runtime/route RDP désactivés ; aucune interopérabilité Windows/RDS réelle revendiquée.

Validation de l’incrément 44 :
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS (génération Buf, build, vet de tous les modules, tests unitaires complets et `buf lint`).
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 214 tests `--- PASS`.
- `FuzzParseRDPOrdersUpdate` : PASS, 94 425 exécutions en 5 s (4 workers).
- Contre-épreuves : 10 mutations compilantes tuées sur 10 (mapping ForeColor, whitelist ROP, field mask, origine/style/BrushExtra, rectangles delta, état, garde index 16 et limite 46 rectangles) ; source restaurée octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; l'index MultiPatBlt 16 reste non annoncé, runtime/route RDP désactivés.


## ADR-0071, incrément 45 — MultiScrBlt

`MultiScrBlt` (`orderType=0x11`) accepte les neuf champs explicites et le seul ROP `SRCCOPY`. Les rectangles delta déterminent les destinations ; les origines sources sont calculées relativement à l'ancre de l'ordre. Les bornes source et destination sont strictes, sans clipping. L'index de négociation 17 est vérifié indépendamment et n'est pas annoncé. Runtime/route RDP désactivés ; aucune interopérabilité Windows/RDS réelle revendiquée.

Validation de l’incrément 45 :
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS (génération Buf, build, vet de tous les modules, tests unitaires complets et `buf lint`).
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 217 tests `--- PASS`.
- `FuzzParseRDPOrdersUpdate` : PASS, 116 071 exécutions en 5 s (4 workers).
- Contre-épreuves : 9 mutations compilantes tuées sur 9 (field mask, SRCCOPY, calcul d'offset source, bornes source/destination, liste delta seule, état, garde index 17 et limite 46 rectangles) ; source restaurée octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; l'index MultiScrBlt 17 reste non annoncé, runtime/route RDP désactivés.


## ADR-0071, incrément 46 — LineTo

`LineTo` (`orderType=0x09`) accepte dix champs explicites, `BackMode=TRANSPARENT`, `R2_COPYPEN`, plume solide d'un pixel et coordonnées absolues. Le tracé Bresenham GDI (endpoint exclu) est borné au bureau et à 32 768 points. L'index de négociation 8 est vérifié indépendamment et n'est pas annoncé. Runtime/route RDP désactivés ; aucune interopérabilité Windows/RDS réelle revendiquée.

Validation de l’incrément 46 :
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS (génération Buf, build, vet de tous les modules, tests unitaires complets et `buf lint`).
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 221 tests principaux `--- PASS` (669 succès en comptant les sous-tests et seeds).
- `FuzzParseRDPOrdersUpdate` : PASS, 112 213 exécutions en 5 s (4 workers).
- Contre-épreuves : 11 mutations compilantes tuées sur 11 (masque, BackMode, ROP2, style/largeur de plume, BackColor, bornes, Bresenham, état, garde index 8 et rendu framebuffer) ; sources restaurées octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; l'index LineTo 8 reste non annoncé, runtime/route RDP désactivés.


## ADR-0071, incrément 47 — Polyline

Polyline (orderType=0x16) accepte sept champs explicites, R2_COPYPEN et une entrée de cache de brosse nulle. DELTA_PTS_FIELD décode deux deltas signés par point depuis l'ancre précédente. Profil borné à 34 points et 148 octets au total pour CodedDeltaList (octet cbData inclus, 147 octets de données maximum), rasterisation Bresenham GDI avec endpoint exclu. L'index de négociation 22 est vérifié indépendamment et n'est pas annoncé. Runtime/route RDP désactivés ; aucune interopérabilité Windows/RDS réelle revendiquée.

Validation de l'incrément 47 :
- Test rouge sur `a257183` : le profil Polyline est refusé (`ErrMCSConnection`), puis accepté après implémentation.
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 226 tests principaux `--- PASS`.
- `FuzzParseRDPOrdersUpdate` : PASS, 60 208 exécutions en 5 s (4 workers).
- Contre-épreuves : 7 mutations compilantes tuées sur 7 (bits de zéro, plafond de points, ROP2, cache, field mask, négociation et couleur de plume).
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; index 22 non annoncé, runtime/route RDP désactivés.


## 2026-11-05 — ADR-0071, incrément 48 : PolygonSC

Le parseur slow-path accepte PolygonSC (`orderType=0x14`) avec les sept champs explicites, coordonnées absolues signées 16 bits, `R2_COPYPEN`, `FillMode=ALTERNATE`, BrushColor RGB et `DELTA_PTS_FIELD`. Le profil local borne à 34 deltas/147 octets de données (148 avec `cbData`), sans clipping. Le rasteriseur pair/impair convertit les intersections aux centres des pixels en spans horizontaux ; le framebuffer garde l'ordre des opérations et restaure les spans en cas d'échec PNG. `cbData` délimite exactement la liste de deltas, y compris lorsque plusieurs ordres primaires partagent le même PDU ; le découpage Polyline est corrigé de la même façon. L'index de négociation 20 est indépendant et non annoncé ; runtime/route RDP désactivés.

Référence normative : [MS-RDPEGDI §2.2.2.2.1.1.2.16 — PolygonSC](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/22e1117f-d40d-41df-9709-59389ac1f8dc), [Delta-Encoded Points](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/6c7b2a52-103c-4a7d-a2a9-997416d4a475).

Validation de l'incrément 48 :
- Test rouge sur `8c9efa7` : le profil PolygonSC est refusé (`ErrMCSConnection`) avant implémentation, puis accepté après.
- `make build vet test proto-lint` : PASS ; `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- 237 tests RDP principaux `--- PASS` ; fuzz `FuzzParseRDPOrdersUpdate` : 209 241 exécutions en 5 s (4 workers).
- Contre-épreuves : 12 mutations compilantes tuées sur 12, incluant FillMode, ROP2, points, masque, zero-bits, négociation, couleur, arrondi et frontières/slicing `cbData` pour Polyline et PolygonSC.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose local ni interopérabilité Windows/RDS réelle ; index 20 non annoncé, runtime/route RDP désactivés.


## 2026-11-05 — ADR-0071, incrément 49 : EllipseSC

Le parseur slow-path accepte EllipseSC (`orderType=0x19`) avec les sept champs explicites : coordonnées absolues signées 16 bits, rectangle inclusif, `R2_COPYPEN`, `FillMode=ALTERNATE` et couleur RGB. Le profil rejette NOFILLL/WINDING, les coordonnées négatives/inversées et les rectangles hors bureau. Le rasteriseur entier produit des spans aux centres des pixels ; le framebuffer applique les spans dans l’ordre et restaure les pixels si le PNG dépasse sa limite. La parité pixel-à-pixel avec GDI reste à vérifier par interopérabilité Windows/RDS. L’index de négociation 25 est indépendant et non annoncé ; runtime/route RDP désactivés.

Référence normative : [MS-RDPEGDI §2.2.2.2.1.1.2.19 — EllipseSC](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/5146fab3-c43f-44d7-b541-04666a80e33b), [Coord Field](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/870b982c-9abe-40cb-99d0-2c3f0cc5fb74) et [Fill Mode](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/06dc7074-71cd-41cf-9028-964877875dfc).

Validation de l'incrément 49 :
- Test rouge sur `f8a073c` : EllipseSC est refusé (`ErrMCSConnection`) avant implémentation, puis accepté après.
- `make build vet test proto-lint` : PASS ; `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- 246 tests RDP principaux `--- PASS` ; fuzz `FuzzParseRDPOrdersUpdate` : 179 553 exécutions en 5 s (4 workers).
- Contre-épreuves : 12 mutations compilantes tuées sur 12, incluant ROP2, FillMode, masque, bornes inclusives, centre/racine entière, négociation, couleur, état, consommation des champs et rollback PNG.
- `gofmt` et `git diff --check` : PASS. Pas de test Compose local ni d'interopérabilité Windows/RDS ; parité GDI pixel-à-pixel non vérifiée. Index 25 non annoncé, runtime/route RDP désactivés.


## 2026-11-05 — ADR-0071, incrément 50 : R2_NOT

PolygonSC et EllipseSC acceptent `R2_NOT` (`0x06`, `Dn`) en plus de `R2_COPYPEN` (`0x0d`). Le framebuffer inverse les trois canaux RGB de destination et conserve l’alpha opaque ; la couleur de brosse reste exigée dans le flux mais ignorée pour `R2_NOT`. Les autres ROP2 sont rejetés. Index 20/25 non annoncés, runtime/route RDP désactivés.

Référence : [MS-RDPEGDI — ROP2_OPERATION](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/34e554e4-2e7c-4f1f-a8a6-e7b319bf6fe1).

Validation de l'incrément 50 :
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, génération Buf, compilation, `go vet`, tests unitaires complets et `buf lint`.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test -v ./pkg/rdp/... -count=1` : 250 tests principaux `--- PASS`.
- `FuzzParseRDPOrdersUpdate` : PASS, 102 090 exécutions en 5 s (4 workers).
- Contre-épreuves : 2 mutations compilantes tuées sur 2 : suppression de l'inversion RGB (les deux rendus échouent) et rejet de `R2_NOT` dans les parseurs PolygonSC/EllipseSC (les deux tests de décodage échouent) ; sources restaurées et comparées octet pour octet.
- `gofmt` et `git diff --check` : PASS. Le contrôle d'architecture historique `scripts/check-architecture-deps.sh` n'existe pas dans ce dépôt. Aucun test Compose ni interopérabilité Windows/RDS réelle ; index 20/25 non annoncés et runtime/route RDP désactivés.


## 2026-11-05 — ADR-0071, incrément 51 : R2_XORPEN

PolygonSC et EllipseSC acceptent `R2_XORPEN` (`0x07`, `DPx`) en plus de `R2_COPYPEN` et `R2_NOT`. Le framebuffer applique le XOR bit à bit entre RGB de destination et couleur de plume/brosse, en conservant l’alpha opaque. Les autres ROP2 restent refusés. Les index 20/25 restent indépendants et non annoncés ; runtime/route RDP désactivés.

Référence normative : [MS-RDPEGDI — ROP2_OPERATION](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/34e554e4-2e7c-4f1f-a8a6-e7b319bf6fe1).

Validation de l'incrément 51 :
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, génération Buf, compilation, `go vet`, tests unitaires complets et `buf lint`.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test ./pkg/rdp -run '^$' -fuzz '^FuzzParseRDPOrdersUpdate$' -fuzztime=5s -parallel=4` : PASS, 69 393 exécutions.
- `go test -v ./pkg/rdp/... -count=1` : 252 tests principaux `--- PASS`.
- Contre-épreuves : 2 mutations compilantes tuées sur 2 (XOR remplacé par OR dans le framebuffer ; `R2_XORPEN` retiré des parseurs PolygonSC/EllipseSC), les deux formes échouent pour chaque mutation ; sources restaurées octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose ni interopérabilité Windows/RDS réelle ; index 20/25 non annoncés et runtime/route RDP désactivés.


## ADR-0071, incrément 52 — R2_NOT pour LineTo

Le profil LineTo (`orderType=0x09`, négociation index 8) accepte `R2_NOT` (`0x06`, fonction `Dn`) en plus de `R2_COPYPEN` (`0x0d`). Le framebuffer réutilise le moteur ROP2 commun : les trois composantes RGB de destination sont inversées, l’alpha interne reste opaque et la couleur de plume demeure requise dans l’ordre mais n’est pas consommée par `R2_NOT`. Les autres ROP2 restent refusés ; les coordonnées absolues, la plume solide d’un pixel, le fond transparent, les bornes et la sémantique Bresenham GDI restent inchangés. L’index 8 reste non annoncé ; runtime et route RDP désactivés.

Référence normative : [MS-RDPEGDI §2.2.2.2.1.1.1.6 — ROP2_OPERATION](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/34e554e4-2e7c-4f1f-a8a6-e7b319bf6fe1), qui définit `R2_NOT` (`0x06`) comme `Dn`.

Validation de l'incrément 52 :
- Test rouge sur le profil précédent : le parseur refuse `R2_NOT` pour LineTo et le test de rendu ne compile pas avant l'ajout du champ ROP2 ; les tests ciblés passent après implémentation.
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, génération Buf, compilation, `go vet`, tests unitaires complets et `buf lint`.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test ./pkg/rdp -run '^$' -fuzz '^FuzzParseRDPOrdersUpdate$' -fuzztime=5s -parallel=4` : PASS, 87 432 exécutions.
- `go test -v ./pkg/rdp/... -count=1` : 254 tests principaux `--- PASS`.
- Contre-épreuves : 2 mutations compilantes tuées sur 2 (désactivation de l'inversion RGB et rejet de `R2_NOT` dans le parseur LineTo) ; fichiers restaurés octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose ni interopérabilité Windows/RDS réelle ; index LineTo 8 non annoncé, runtime/route RDP désactivés.


## ADR-0071, incrément 53 — R2_NOT pour Polyline

Le profil Polyline (`orderType=0x16`, négociation index 22) accepte `R2_NOT` (`0x06`, fonction `Dn`) en plus de `R2_COPYPEN` (`0x0d`). Le ROP2 est conservé sur chaque segment produit par le décodage de `DELTA_PTS_FIELD`, puis transmis au moteur ROP2 commun du framebuffer. Chaque pixel des segments inverse les trois composantes RGB de destination ; l’alpha interne reste opaque et la couleur de plume demeure requise sur le fil mais n’est pas consommée par `R2_NOT`. Les autres ROP2, les coordonnées hors bureau, les points/deltas hors limites, les champs omis et les données résiduelles restent refusés. L’index 22 reste non annoncé ; runtime et route RDP désactivés.

Référence normative : [MS-RDPEGDI §2.2.2.2.1.1.1.6 — ROP2_OPERATION](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/34e554e4-2e7c-4f1f-a8a6-e7b319bf6fe1), qui définit `R2_NOT` (`0x06`) comme `Dn`.

Validation de l'incrément 53 :
- Test rouge sur le profil précédent : le parseur refuse `R2_NOT` sur Polyline ; les tests de décodage et de rendu de deux segments passent après implémentation.
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, génération Buf, compilation, `go vet`, tests unitaires complets et `buf lint`.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test ./pkg/rdp -run '^$' -fuzz '^FuzzParseRDPOrdersUpdate$' -fuzztime=5s -parallel=4` : PASS, 74 501 exécutions.
- `go test -v ./pkg/rdp/... -count=1` : 256 tests principaux `--- PASS`.
- Contre-épreuves : 2 mutations compilantes tuées sur 2 (désactivation de l’inversion RGB dans le renderer partagé et rejet de `R2_NOT` dans le parseur Polyline) ; fichiers restaurés octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose ni interopérabilité Windows/RDS réelle ; index Polyline 22 non annoncé, runtime/route RDP désactivés.


## ADR-0071, incrément 54 — R2_XORPEN pour LineTo

Le profil LineTo (`orderType=0x09`, négociation index 8) accepte `R2_XORPEN` (`0x07`, fonction `DPx`) en plus de `R2_COPYPEN` (`0x0d`) et `R2_NOT` (`0x06`). Le framebuffer réutilise `applyRDPROP2` : pour chaque pixel du segment Bresenham, les trois composantes RGB de destination sont combinées par XOR avec la couleur de plume ; l’alpha interne reste opaque. La couleur reste requise dans l’ordre, les autres ROP2 restent refusés, et les bornes, le fond transparent, la plume solide d’un pixel ainsi que l’endpoint exclu restent inchangés. L’index 8 reste non annoncé ; runtime et route RDP désactivés.

Référence normative : [MS-RDPEGDI §2.2.2.2.1.1.1.6 — ROP2_OPERATION](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/34e554e4-2e7c-4f1f-a8a6-e7b319bf6fe1), qui définit `R2_XORPEN` (`0x07`) comme `DPx`.

Validation de l'incrément 54 :
- Test rouge sur le profil précédent : le parseur refuse `R2_XORPEN` pour LineTo ; les tests de décodage et de rendu passent après implémentation.
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, génération Buf, compilation, `go vet`, tests unitaires complets et `buf lint`.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test ./pkg/rdp -run '^$' -fuzz '^FuzzParseRDPOrdersUpdate$' -fuzztime=5s -parallel=4` : PASS, 112 969 exécutions.
- `go test -v ./pkg/rdp/... -count=1` : 258 tests principaux `--- PASS`.
- Contre-épreuves : 2 mutations compilantes tuées sur 2 (XOR remplacé par OR dans le renderer commun et rejet de `R2_XORPEN` dans le parseur LineTo) ; fichiers restaurés octet pour octet.
- `gofmt` et `git diff --check` : PASS. Aucun test Compose ni interopérabilité Windows/RDS réelle ; index LineTo 8 non annoncé, runtime/route RDP désactivés.

## ADR-0071, incrément 55 — R2_XORPEN pour Polyline

Le profil Polyline (`orderType=0x16`, négociation index 22) accepte désormais `R2_XORPEN` (`0x07`, fonction `DPx`) en plus de `R2_COPYPEN` (`0x0d`) et `R2_NOT` (`0x06`). Le ROP2 est propagé sans perte à chacun des segments issus de `DELTA_PTS_FIELD` ; le framebuffer réutilise `applyRDPROP2` et combine par XOR les trois composantes RGB de destination avec la couleur de plume, tout en conservant l'alpha opaque. Les autres ROP2, les coordonnées et deltas hors limites, les champs omis, les données résiduelles et les profils de brosse non canoniques restent refusés. L'index 22 demeure non annoncé ; runtime et route RDP restent désactivés.

Référence normative : [MS-RDPEGDI §2.2.2.2.1.1.1.6 — ROP2_OPERATION](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/34e554e4-2e7c-4f1f-a8a6-e7b319bf6fe1), qui définit `R2_XORPEN` (`0x07`) comme `DPx`.

Validation de l'incrément 55 :
- Test rouge sur le profil précédent : le parseur refuse `R2_XORPEN` sur Polyline ; les tests de décodage et de rendu des deux segments échouent avant implémentation puis passent après.
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, génération Buf, compilation, `go vet`, tests unitaires complets et `buf lint`.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- `go test ./pkg/rdp -run '^$' -fuzz '^FuzzParseRDPOrdersUpdate$' -fuzztime=5s -parallel=4` : PASS, 74 400 exécutions après ajout d'une seed R2_XORPEN.
- Tests de décodage, rendu framebuffer et lecture TLS slow-path : PASS ; le test TLS vérifie aussi la propagation du ROP2 et conserve la garde de négociation indépendante.
- Contre-épreuves : 2 mutations compilantes tuées sur 2 (XOR remplacé par OR dans le framebuffer ; retrait de R2_XORPEN de la whitelist Polyline).
- `gofmt` et `git diff --check` : PASS. Aucun test Windows/RDS réel ni E2E avec une cible RDP ; index Polyline 22 non annoncé, runtime/route RDP désactivés.


## ADR-0071 — incrément 56 : R2_BLACK / R2_WHITE

Ajout des opérations ROP2 constantes `R2_BLACK` (`0x01`, RGB zéro) et `R2_WHITE` (`0x10`, RGB à 255) aux profils vectoriels déjà implémentés : `LineTo`, `Polyline`, `PolygonSC` et `EllipseSC`. Le rendu passe par le moteur commun `applyRDPROP2`; la couleur de plume/brosse reste exigée par le protocole mais n'influence pas ces deux opérations. Une whitelist unique est utilisée à la fois par les quatre parseurs et par la validation du framebuffer, afin d'éviter qu'un ordre accepté ne soit rejeté plus tard (ou inversement).

Tests pixel-à-pixel couvrant les huit couples primitive/ROP2, pixels non peints inchangés, alpha opaque, parsing strict et lecture TLS slow-path (LineTo BLACK puis Polyline WHITE avec propagation sur les deux segments). Les huit combinaisons ont également une seed du fuzzer `FuzzParseRDPOrdersUpdate`. Les autres ROP2 restent refusés.

Aucun slot de négociation n'est activé : index 8 (LineTo), 20 (PolygonSC), 22 (Polyline) et 25 (EllipseSC) restent non annoncés ; runtime/route RDP désactivés. Aucune interopérabilité Windows/RDS réelle revendiquée.


## ADR-0071, incrément 57 : R2_NOTXORPEN pour les primitives vectorielles

Les profils `LineTo` (index 8), `Polyline` (index 22), `PolygonSC` (index 20) et `EllipseSC` (index 25) acceptent `R2_NOTXORPEN` (`0x0a`, fonction `DPxn`) en plus des opérations déjà prises en charge. Le moteur `applyRDPROP2` calcule chaque composante RGB comme le complément du XOR entre la destination et la plume/brosse (`^(D ^ P)`) ; l’alpha interne reste opaque. La couleur filaire demeure obligatoire et validée. La whitelist commune maintient l’alignement des quatre parseurs et du framebuffer ; les autres valeurs ROP2 restent refusées.

Les coordonnées, champs, limites de points/deltas, règles de rasterisation, rollback PNG et gardes de négociation restent inchangés. Les index 8, 20, 22 et 25 restent non annoncés dans Confirm Active ; runtime et route RDP restent désactivés.

Référence normative : [MS-RDPEGDI §2.2.2.2.1.1.1.6 — ROP2_OPERATION](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/34e554e4-2e7c-4f1f-a8a6-e7b319bf6fe1), qui définit `R2_NOTXORPEN` (`0x0a`) comme `DPxn` (complément de `D XOR P`).

Validation de l'incrément 57 :
- Tests de parsing et rendu PNG pixel-à-pixel pour les quatre primitives ; la couleur de plume/brosse est distincte de la destination afin de vérifier le complément du XOR et non un résultat constant : PASS.
- Seeds du fuzzer `FuzzParseRDPOrdersUpdate` ajoutées pour les quatre ordres ; fuzzing ciblé : PASS, 61 186 exécutions en 5 s (4 workers).
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, génération Buf, compilation, `go vet`, tests unitaires complets et `buf lint`.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- Contre-épreuves : 2 mutations compilantes tuées sur 2 (complément XOR remplacé par XOR seul dans le renderer ; retrait de `R2_NOTXORPEN` de la whitelist commune).
- `gofmt` et `git diff --check` : PASS. Les autres ROP2 restent refusés ; aucun champ ni slot de négociation supplémentaire n'est activé.
- Interopérabilité Windows/RDS réelle non revendiquée ; runtime et route RDP désactivés.


## ADR-0071, incrément 58 : R2_NOP pour les primitives vectorielles

Les profils `LineTo` (index 8), `Polyline` (index 22), `PolygonSC` (index 20) et `EllipseSC` (index 25) acceptent `R2_NOP` (`0x0b`, fonction `D`) en plus des opérations déjà prises en charge. `applyRDPROP2` laisse les trois composantes RGB de destination inchangées ; l’alpha interne reste opaque. La couleur filaire demeure obligatoire et validée, même si cette opération ne l’utilise pas. La whitelist commune conserve le refus de toute autre valeur ROP2 non implémentée.

Le décodage des champs, les limites de coordonnées/points/deltas, la rasterisation, le rollback PNG et les gardes de négociation restent inchangés. Les index 8, 20, 22 et 25 restent non annoncés dans Confirm Active ; runtime et route RDP restent désactivés.

Référence normative : [MS-RDPEGDI §2.2.2.2.1.1.1.6 — ROP2_OPERATION](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/34e554e4-2e7c-4f1f-a8a6-e7b319bf6fe1), qui définit `R2_NOP` (`0x0b`) comme `D` (la destination inchangée).

Validation de l’incrément 58 :
- Tests de parsing et rendu PNG pixel-à-pixel pour les quatre primitives ; les pixels peints conservent exactement leur RGB initial malgré une couleur de plume/brosse distincte : PASS.
- Lecture TLS slow-path : `LineTo/R2_NOP` accepté et ROP2 conservé dans l’ordre décodé : PASS.
- Seeds du fuzzer `FuzzParseRDPOrdersUpdate` ajoutées pour les quatre ordres ; fuzzing ciblé : PASS, 78 502 exécutions en 5 s (4 workers).
- `PATH=/tmp/openbastion-tools:$PATH GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : PASS sur tous les modules Go, génération Buf, compilation, `go vet`, tests unitaires complets et `buf lint`.
- `go test -race ./pkg/rdp/... ./services/proxy/rdp-vnc-proxy/... -count=1` : PASS.
- Contre-épreuves : 2 mutations compilantes tuées sur 2 (R2_NOP rendu comme COPYPEN ; retrait de R2_NOP de la whitelist commune).
- `gofmt` et `git diff --check` : PASS. Les autres ROP2 restent refusés ; aucun slot de négociation n’est activé.
- Interopérabilité Windows/RDS réelle non revendiquée ; runtime et route RDP désactivés.


## ADR-0071, incrément 59 : R2_NOTCOPYPEN

Ajout de `R2_NOTCOPYPEN` (`0x04`, fonction `Pn`) à la whitelist ROP2 partagée des quatre primitives vectorielles (`LineTo`, `Polyline`, `PolygonSC`, `EllipseSC`). Le framebuffer écrit `~P` sur les trois canaux RGB et conserve un alpha opaque ; le résultat est indépendant de la destination. Les tests vérifient les quatre profils, les pixels peints et non peints, les seeds de fuzzing ainsi que le passage TLS slow-path de LineTo. Les autres valeurs ROP2 restent refusées. Validation complète : `make build vet test proto-lint`, tests ciblés `-race`, fuzzing 72 403 exécutions en 5 s et 2/2 mutations compilantes tuées.

Les indices de négociation 8, 20, 22 et 25 ne sont toujours pas annoncés ; aucun runtime ni route RDP n’est activé. Pas d’interopérabilité Windows/RDS réelle revendiquée.

## ADR-0071, incrément 60 : R2_MASKPENNOT

Ajout de R2_MASKPENNOT (0x05, fonction PDna) à la whitelist ROP2 partagée des quatre primitives vectorielles (LineTo, Polyline, PolygonSC, EllipseSC). **Correction apportée à l’incrément 64 :** le framebuffer doit calculer P AND NOT D sur les trois canaux RGB (et non D AND NOT P, erreur de l’implémentation initiale) ; les attentes pixel-à-pixel sont corrigées, et R2_MASKNOTPEN (0x03, DPna) porte désormais D AND NOT P. Voir la section ADR-0071, incrément 64.

Les indices de négociation 8, 20, 22 et 25 ne sont toujours pas annoncés ; aucun runtime ni route RDP n’est activé. Pas d’interopérabilité Windows/RDS réelle revendiquée.


## ADR-0071, incrément 61 : R2_MASKPEN

Ajout de `R2_MASKPEN` (`0x09`, fonction `DPa`) à la whitelist ROP2 partagée des quatre primitives vectorielles. Le framebuffer calcule `D AND P` sur les trois canaux RGB et garde un alpha opaque. Tests pixel-à-pixel et transport TLS slow-path : PASS ; fuzzing 68 339 exécutions en 5 s ; build/vet/tests/proto-lint, tests ciblés `-race`, et 2/2 mutations tuées : PASS. Les slots de négociation restent non annoncés ; aucun runtime ni route RDP n’est activé.


## ADR-0071, incrément 62 : R2_NOTMERGEPEN

Ajout de `R2_NOTMERGEPEN` (`0x02`, fonction `DPon`) à la whitelist ROP2 partagée des quatre primitives vectorielles. Le framebuffer calcule `NOT (D OR P)` sur les trois canaux RGB et garde un alpha opaque. Tests pixel-à-pixel et TLS slow-path : PASS ; fuzzing 82 067 exécutions en 5 s ; build, vet, tests, proto-lint et race ciblé : PASS. Les slots de négociation restent non annoncés ; aucun runtime ni route RDP n’est activé.


## ADR-0071, incrément 63 : R2_MERGENOTPEN

Ajout de `R2_MERGENOTPEN` (`0x0C`, fonction `DPno`) à la whitelist ROP2 partagée des quatre primitives vectorielles. Le framebuffer calcule `D OR NOT P` sur les trois canaux RGB et garde un alpha opaque. Tests pixel-à-pixel et TLS slow-path : PASS. Validation : `make build vet test proto-lint` PASS ; race ciblé PASS ; fuzzing 61 978 exécutions en 5 s ; 261 tests RDP de premier niveau PASS ; 2/2 mutations compilantes tuées. Les slots de négociation restent non annoncés ; aucun runtime ni route RDP n’est activé ; aucune interopérabilité Windows/RDS réelle revendiquée.


## ADR-0071, incrément 64 : R2_MASKNOTPEN et correction normative

Ajout de `R2_MASKNOTPEN` (`0x03`, `DPna`) sur les quatre primitives vectorielles : `D AND NOT P`. Correction de l'incrément 60 : `R2_MASKPENNOT` (`0x05`, `PDna`) est `P AND NOT D`, et non `D AND NOT P`. Le framebuffer et les tests pixel-à-pixel sont alignés sur la table normative Microsoft ; avec D=`12 34 56` et P=`21 43 65`, les résultats sont respectivement `12 34 12` et `21 43 21`. TLS slow-path `LineTo` et seeds de fuzzing pour les quatre ordres couvrent le nouveau code. Slots de négociation non annoncés ; runtime et route RDP désactivés. Validation : `make build vet test proto-lint` PASS ; race ciblé PASS ; fuzzing 60 630 exécutions en 5 s ; 261 tests RDP de premier niveau PASS ; 3/3 mutations compilantes tuées ; `gofmt` et `git diff --check` PASS.


## 2026-11-06 — ADR-0072 accepté, incrément 1 : socle buildinfo et commande version

Le propriétaire a explicitement accepté ADR-0072, y compris Cobra pour les douze exécutables de production. Le statut de l'ADR est passé à `Accepté`. Le premier incrément ajoute à `pkg/buildinfo` une représentation structurée des quatre champs (version estampillée, version Go, révision VCS sur sept caractères hexadécimaux ou `unknown`, OS/architecture) et un formateur détaillé ; `buildinfo.String()` reste inchangé pour préserver les journaux existants. Nouveau module `pkg/command` : commande Cobra `version [--short]`, sortie injectée, validation `NoArgs`, erreurs d'écriture propagées, aucune lecture des métadonnées avant exécution. Le module est inscrit dans `go.work` et les cibles build/vet/test du Makefile.

Tests unitaires et `-race` ciblés sur `pkg/buildinfo` et `pkg/command` : PASS. Le contrôle global `make build vet test proto-lint` a passé avant l'ajout de `pkg/command` aux listes du Makefile ; il est relancé avec le module inclus. Aucun binaire de production n'a encore migré ; CLI opérateur, PKI et services restent à traiter dans les incréments suivants.


## 2026-11-06 — ADR-0072, incrément 2 : CLI opérateur Cobra

`cli/openbastion-cli` utilise maintenant un arbre Cobra : `user create`, `audit verify-chain`, `mfa enrollment-code`, `mfa reset`, `mfa keys`, `mfa revoke-key` et `version`. La commande `version` réutilise `pkg/command.NewVersionCommand()` et fournit `--short`. Les handlers HTTP/mTLS restent séparés de l'interface de commande ; les vérifications de présence des paramètres et les routes existantes sont conservées. Compatibilité maintenue pour les options longues historiques à un tiret (`-authn`, `-username`, etc.) par normalisation avant le parseur Cobra ; les options à deux tirets sont également acceptées. Aucun mot de passe n'est ajouté à l'interface de flags : `user create` le lit exclusivement sur stdin. Les erreurs de commande inconnue gardent l'usage historique.

Tests CLI ajoutés pour le rendu version détaillé/court, l'aide, la compatibilité des options à un tiret, le refus des arguments positionnels et l'impossibilité de passer un mot de passe en option. Validation mesurée : `make build vet test proto-lint` PASS sur tous les modules et `buf lint` ; `go test -race -count=1 ./cli/openbastion-cli/...` PASS ; `gofmt -l` vide sur les trois fichiers Go modifiés ; `git diff --check` PASS. La suite complète inclut les tests unitaires de tous les modules Go, mais aucun test d’intégration PostgreSQL ni test Compose n’a été lancé (ce changement ne touche ni schéma, ni processus de service, ni déploiement).


## 2026-11-06 — correction CI : contrôle de version des images après ADR-0072

Le job `Images — Trivy (HIGH, CRITICAL)` de la PR #62 ne révélait pas une vulnérabilité de l'image runtime : `make scan-images` échouait avant d'appeler Trivy sur cette image. Son contrôle de cohérence exécutait `openbastion-cli version` et comparait toute la sortie à `BUILD_VERSION`. Depuis ADR-0072, `version` produit volontairement le diagnostic détaillé multi-lignes ; le contrat scriptable est `version --short`. Le contrôle Docker utilise désormais cette forme courte. Le scan PostgreSQL avait déjà franchi son étape Trivy ; le scan runtime restait à exécuter après correction.


## 2026-11-06 — correction du test d’intégration de version après ADR-0072

Le job `integration on real processes, without a database` de la PR #62 échouait dans `TestVersion_AStampedBinarySaysItsVersion_TheCLIWhenAsked_AServiceFirst` : ce test historique attendait que `openbastion-cli version` ne renvoie que la chaîne de version. Depuis l’ADR-0072, cette commande expose les métadonnées détaillées du binaire ; `version --short` est l’interface stable destinée aux scripts. Le test vérifie maintenant explicitement les deux contrats : la sortie détaillée contient la version estampillée, et `version --short` renvoie exactement la version. Le binaire non estampillé est également vérifié via `version --short` (`dev`). Aucun scénario n’est supprimé ni ignoré. Validation de cette correction à compléter avant livraison.

## 2026-11-06 — ADR-0072, incrément 3 : commande racine commune des services

`pkg/command.NewServiceCommand` fournit maintenant la racine Cobra des exécutables de service : sans argument, elle appelle le démarrage existant ; `version` réutilise la commande commune et s'exécute sans appeler ce démarrage ; les arguments positionnels inconnus sont refusés. Le helper n'initialise aucun service et n'accède à aucun secret. Tests dédiés : démarrage racine appelé une fois, `version --short` ne déclenche pas le callback et produit uniquement la version, arguments inattendus refusés.

Validation mesurée : `make build vet test proto-lint` PASS ; `go test -race -count=1 ./pkg/command/...` PASS ; `git diff --check` PASS. Une exécution intermédiaire de la suite complète a rencontré un test concurrent flaky du Session Broker (`TestWebhook_AFailureIsALogLine_NeverTheURL_AndNeverAnEffect`, serveur de test ayant répondu 500 au lieu de refuser la connexion) ; le test isolé puis la suite complète relancée ont réussi sans modification du code concerné.

## 2026-11-06 — ADR-0072, incrément 4 : commandes Cobra des services d'accès

Les exécutables `api-gateway`, `authentication`, `authorization` et `session-broker` utilisent la racine Cobra commune. Leur fonction de démarrage historique reste intacte et est appelée uniquement sans sous-commande ; `version` et `version --short` terminent avant mTLS, stockage, OIDC, Transit ou écoute réseau. Les quatre modules déclarent `pkg/command` en dépendance locale, sans ajouter de dépendance externe propre à ces services.

Validation : `make build vet` PASS ; tests ciblés des quatre modules PASS ; smoke tests `go run … version --short` PASS avec `INTERNAL_TLS=invalid` et `PORT=not-a-port`, démontrant que le chemin version n'initialise pas le service ; `git diff --check` PASS. Le démarrage réel sans argument reste couvert par les tests d'intégration/Compose existants ; aucun secret ni comportement mTLS n'est modifié.

## 2026-11-06 — ADR-0072, incrément 5 : commandes Cobra des proxys

Les exécutables `ssh-proxy` et `rdp-vnc-proxy` adoptent la racine Cobra commune. Le démarrage existant (tickets, mTLS, validation des cibles, enregistrement et cycle de vie des connexions) reste dans sa fonction dédiée et n'est appelé que par la racine sans sous-commande. `version` s'arrête avant toute initialisation du proxy.

Validation : `make build vet` PASS ; tests ciblés des deux modules PASS ; smoke tests version courte PASS avec une configuration TLS/port volontairement invalide ; `git diff --check` PASS. Le protocole SSH/VNC et les invariants d'enregistrement ne changent pas.

## 2026-11-06 — ADR-0072, incrément 6 : commandes Cobra des enregistreurs

Les exécutables `audit-service`, `command-recorder` et `video-recorder` utilisent la racine Cobra commune. Le démarrage sans argument conserve ses initialisations d'audit, de stockage, de chiffrement, de Transit et de transport ; `version` ne les déclenche pas et ne lit aucun secret.

Validation : `make build vet` PASS ; tests ciblés des trois modules PASS ; smoke tests version courte PASS avec mTLS, port et DSN invalides ; `git diff --check` PASS. Aucun chemin d'écriture/lecture d'enregistrement ni aucune politique fail-closed n'est modifié.

## 2026-11-06 — ADR-0072, incrément 7 : commande Cobra du Password Vault

Le binaire `password-vault` adopte la racine Cobra commune. Le chemin `version` termine avant mTLS, connexion PostgreSQL, configuration KMS/Transit, rotation ou lancement des tâches de ré-enveloppement ; le démarrage sans argument conserve le cycle de vie existant.

Validation : `make build vet` PASS ; tests du module Vault PASS ; smoke test version courte PASS avec mTLS, port, DSN et clé KMS invalides ; `git diff --check` PASS. Aucun secret n'est lu ou exposé par la commande de version.


## 2026-11-06 — ADR-0072, incrément 8 : PKI Cobra et contrat de fumée des douze binaires

L'outil `openbastion-pki` migre `init`, `issue` et `all` vers Cobra et réutilise `pkg/command.NewVersionCommand()`. Les options historiques à tiret simple (`-dir`, `-trust-domain`, `-ttl`, `-service`, `-dns`, `-ip`) restent acceptées ; la forme à double tiret fonctionne également. Les durées par défaut, l'initialisation idempotente de `all`, les SAN DNS/IP et le format des certificats restent inchangés. Pour préserver l'invariant `pkg/mtls` stdlib-only, l'exécutable PKI est désormais un module Go imbriqué et indépendant (`pkg/mtls/cmd/openbastion-pki`) : Cobra n'entre pas dans le module de la bibliothèque mTLS.

Un test d'intégration construit les douze exécutables depuis leurs vrais packages avec un même estampillage, puis vérifie pour chacun les quatre champs détaillés et la sortie `version --short` exacte. Les binaires sont exécutés avec des valeurs volontairement invalides pour TLS, ports, DSN et clés : le succès prouve que le chemin `version` ne lance ni service ni accès au coffre. Le test cible a réussi pour les douze exécutables (12/12).

Validation de cet incrément : `go test -race` ciblé sur le module PKI ; tests PKI existants (init, issue, all, renouvellement, refus) ; smoke test des douze binaires ; `make build vet` ; `git diff --check`. Les tests d'intégration de démarrage réel sans argument et la suite globale restent à rejouer dans les gates finales.

## 2026-11-06 — correction PKI : préserver les valeurs commençant par un tiret

~~La normalisation des options historiques à un tiret est désormais sensible au contexte : après une option reconnue qui attend une valeur, le jeton suivant est conservé tel quel, même s'il commence par `-` ; les formes `-option=valeur` et `--option=valeur` restent intactes ; le séparateur `--` termine la normalisation. Les options inconnues restent à la charge de Cobra/pflag. Le test de régression reproduit `init -dir -ttl` et vérifie la création de l'autorité dans le répertoire littéral `-ttl`. Les cas mixtes ancien/nouveau, valeur à tiret, égalité et fin d'options sont couverts. Le test échoue avec l'ancienne normalisation et la contre-épreuve a tué la mutation (restauration vérifiée par `cmp`).~~ **Remplacé par la migration explicite vers les options Cobra ci-dessous**.

## 2026-11-06 — PKI : suppression de la compatibilité Legacy des options

À la demande du propriétaire, `openbastion-pki` n'accepte désormais que les options longues Cobra/pflag à double tiret : `--dir`, `--trust-domain`, `--ttl`, `--service`, `--dns` et `--ip`. La normalisation Legacy a été supprimée du code de production et des helpers de tests ; les appels du Makefile, du job Compose et de la documentation ont été migrés. Les tests de commande vérifient le refus des anciennes formes à un tiret, y compris via le vrai processus `go run`, et conservent le cas où une valeur de `--dir` commence par `-` (`--dir -ttl`). Les commandes, valeurs par défaut, durées, SAN et certificats produits ne changent pas. Validation locale complète à consigner après exécution des gates.

## 2026-11-06 — ADR-0071, incrément 65 : interopérabilité VNC réelle (TigerVNC 1.13.1)

Première confrontation du client `pkg/vnc` à un vrai serveur : **il n'avait jamais pu ouvrir une session réelle**. Le serveur factice encodait les mêmes croyances que le client. Défauts mesurés contre TigerVNC (`TestRealTarget`, rouge avant) puis corrigés :

- L'accusé VeNCrypt après le choix du sous-type vaut **1** pour « accepté », pas 0 : le client refusait tout serveur conforme. Le faux serveur et les deux tests qui l'utilisaient envoyaient 0, valeur fausse corrigée ; 0 est désormais prouvé comme un refus (aucun TLS, aucune authentification).
- TigerVNC répond à chaque demande complète par `ExtendedDesktopSize` seul ; le client redemandait une mise à jour complète : **boucle sans fin, aucune image**. Seul un vrai changement de taille réinitialise la trame et redemande en entier ; la raison 2 (autre client) est acceptée, la raison 1 (réponse à une demande jamais émise) refusée.

Défauts repérés à la lecture et corrigés avec le même test rouge/mutation : un `ServerCutText` de plus de 4 Kio (copie sur la cible) coupait la session, il est lu et jeté jusqu'à 16 Mio ; `RELEASE_ALL` déplaçait le pointeur en (0,0), il relâche sur place ; la table de touches d'ADR-0071 §6 n'existait pas (`validKeysym`), et 64 touches enfoncées au plus. `Config.FrameInterval` espace les demandes de mise à jour (la cible coalesce, rien n'est perdu) ; son branchement au service est à l'incrément suivant.

**Prouvé** : `TestRealTarget` passe contre TigerVNC 1.13.1 réel en `X509Plain` (mot de passe de 22 octets vérifié par PAM) et en `X509Vnc` : image PNG, clavier, souris, molette, `RELEASE_ALL`, mauvais mot de passe `ErrAuthentication`, mauvais pin `ErrTLSVerification`. 14/14 mutations tuées. La cible est `test/integration/testdata/vnc/target.sh`, sans Docker.

**Limites** : RealVNC non testé (il annonce RFB 5.0, refusé par ADR-0071 §5) ; l'Admin UI et la chaîne de bout en bout ne sont pas couvertes par cet incrément.

**Environnement constaté** : le disque de swap de la VM WSL (`sdc`) a disparu ; les pages de tmpfs parties en swap sont illisibles (EIO sur `/run/docker.pid`, SIGBUS de containerd), Docker reste indisponible jusqu'à un `wsl --shutdown` côté Windows. Le `go` du snap expire (snapd en échec) : `/snap/go/current/bin/go` avec `GOROOT=/snap/go/current` fonctionne.

## 2026-11-06 — ADR-0071, incrément 66 : garanties du relais écran annoncées mais absentes

L'ADR les promettait, le code ne les tenait pas. Mesuré par lecture du dépôt (aucune occurrence), puis implémenté avec test rouge et mutation :

- `session.tls_certificate_mismatch` (§3) est écrit quand la cible ne présente pas le certificat épinglé, en plus de `session.terminate`.
- Budget d'entrée (§6) : `SCREEN_INPUT_RATE_PER_SECOND=200`, `SCREEN_INPUT_BURST=400`. Au-delà, un simple déplacement est coalescé ; une touche, un bouton, une molette ou `RELEASE_ALL` ferme la session avec `input_invalid`.
- Une seule image en attente d'affichage, remplacée par la plus récente (§11) : avant, un navigateur qui ne lisait plus bloquait l'enregistrement **et** l'entrée. `END` suit la dernière frame ; un navigateur figé ne retarde pas la fin de plus de 500 ms. Le navigateur doit donc accepter des trous de séquence, strictement croissante (§6 ne dit pas mieux).
- Un recorder qui ne répond pas à une frame en 10 s (`Listener.ScreenAckTimeout`) vaut `session.recording_lost` (table des attaques de l'ADR) ; avant, la session attendait son échéance sans rien montrer ni enregistrer.
- `SCREEN_FRAME_INTERVAL_MS=50` (borné à [16, 250]) et `VNC_CONNECT_TIMEOUT_SECONDS=10` (borné à [1, 120]) sont branchés ; valeur hors bornes fatale au démarrage.
- `SCREEN_ALLOWED_ORIGINS` côté Gateway (§10) : vide, seule l'origine de la Gateway passe ; une autre origine reçoit 403 **sans consommer le cookie**. `*` et un élément vide sont fatals.

**Prouvé** : `pkg/proxycore`, Gateway, proxys RDP/VNC et SSH verts sous `-race` ; tests SSH inchangés ; 14/14 mutations tuées.

## 2026-11-06 — ADR-0071, incrément 67 : VNC de bout en bout, de l'Admin UI à la cible réelle

Critères de sortie de l'incrément 1 d'ADR-0071 (VNC) franchis, sauf les limites ci-dessous.

**Admin UI** (`web/admin-ui/src/pages/screen/`) : lecteur d'écran sur canvas, contrat `openbastion.screen.v1` décodé strictement, `createImageBitmap` sans `<img>` donc sans relâcher la CSP, table de touches, coordonnées bornées à la trame, `RELEASE_ALL` à la perte du focus, déplacements coalescés par image d'animation, aucune reconnexion automatique (l'attache est à usage unique), socket ouvert seulement sur la même origine. Comptes VNC : enregistrement sans clé d'hôte ni rotation, `PUT /vault/accounts/{id}/tls-pin`. Sessions : protocole choisi, bouton « Ouvrir l'écran » sur une session VNC active. `Api.connectScreen` est le seul appel en `credentials: same-origin` : un navigateur ignore `Set-Cookie` sous `omit`, et aucun test à faux `fetch` ne l'aurait vu. Le relais Vite passe `ws: true` sous `BASE44_PREVIEW_MODE=1`.

**Défauts que seule la chaîne réelle a révélés, corrigés avec leur preuve** :

- À la révocation, le WebSocket se fermait **sans `END`** : dans `coder/websocket`, annuler le contexte d'une lecture ferme la connexion. L'entrée lit désormais sous un contexte qui survit au relais, et l'image en cours d'envoi aussi.
- Le handler du proxy posait l'échéance sur le contexte parent : à l'expiration, **`session.expire`, `session.terminate` et la purge s'exécutaient sur un contexte mort**, et `END` disait `target_unreachable`. L'échéance est appliquée au seul relais.
- Une révocation pendant l'attente d'un acquittement abandonnait une frame déjà partie : le marqueur terminal devenait ambigu, `END` disait `recording_lost`. La cible est coupée aussitôt (ADR-0018), l'acquittement dispose de 2 s de sursis, l'enregistrement reste complet.
- Fermer la cible ferme le flux d'images ; le relais pouvait y voir une fin normale et dire `session_ended` au lieu de `session_revoked`. `Close` de la cible est unique et attendu par le relais.
- Le canvas vide de 300×150 s'affichait avant la première image (`display: block` annule `hidden`) : vu seulement dans Chromium.

**Prouvé** :

- `TestScreenFlow_VNC…` (`test/integration/screen_flow_test.go`), huit services sous mTLS, vrai Video Recorder sur PostgreSQL : cookie sans ticket ni adresse de proxy, cookie rejoué ou d'une autre session refusé, clavier reçu par la cible, révocation et expiration qui coupent la cible et disent pourquoi à l'opérateur, image affichée **identique à l'octet** à l'image rejouée par un auditeur, enregistrement scellé, objet stocké jamais en clair, imposteur au certificat valide mais non épinglé sans aucun secret reçu et `session.tls_certificate_mismatch` à l'audit, compte sans pin refusé, protocole choisi par le client refusé, recorder arrêté refusé avant tout contact avec la cible.
- Le même parcours contre **TigerVNC 1.13.1 réel** en `X509Plain`, sauf le clavier et la coupure, que ce serveur ne peut pas témoigner (coupure prouvée depuis, incrément 68).
- Parcours opérateur dans **Chromium réel** (1.65 de playwright-core, hors dépôt) contre TigerVNC réel, via l'Admin UI servie par la Gateway : connexion, demande de session, canvas 800×600, cookie `HttpOnly`/`Secure`/`SameSite=Strict` illisible par script, touche reçue par la cible (cible factice), « La session a été révoquée. ». Vérification manuelle ponctuelle : ce test n'est pas dans le dépôt, Playwright n'y étant pas une dépendance.
- 8/8 mutations de ce lot tuées, dont deux par le flux d'intégration.

**Limites** :

- Le service `rdp-vnc-proxy` n'est **pas** branché dans `deploy/base44/docker-compose.yml`, et `SCREEN_ALLOWED_ORIGINS` n'y est pas posé. La prévisualisation Base44 n'ouvre donc pas encore d'écran. (`make test-compose` : voir l'incrément 68.)
- Pas de lecteur vidéo dans l'Admin UI : le replay passe par `GET /sessions/{id}/recording/video/segments/{n}`.
- Le lecteur n'envoie pas de scancode : suffisant pour VNC (keysym), à ajouter avant d'exposer RDP.
- Les clavier AZERTY/QWERTY réels ne sont pas vérifiés de bout en bout (seul le keysym est transmis) ; une touche morte est ignorée.
- `TestScreenFlow` se saute sans `TEST_DATABASE_URL`.
- Les icônes de `web/openbastion-icons` injectent des balises `<style>` que la CSP bloque (9 violations sur ce parcours, sources `src/icons/*`) : antérieur à ce lot, sans effet de sécurité, les animations d'icônes ne jouent pas.
- RDP reste non exposé : ordres restants, cache de glyphes et validation Windows réelle manquent.

## 2026-11-06 — ADR-0071, incrément 68 : les refus VNC de bout en bout, et la pile Compose

Le flux de l'incrément 67 était vert, mais ne couvrait qu'un refus sur ceux que le critère de sortie exige « avec le code attendu ». Écrits, les scénarios ont échoué sur processus réels.

**Défauts corrigés, rouge mesuré** :

- Cible sans VeNCrypt ou sans X.509 : `codec_unsupported`, désormais `tls_required`. RFB 3.3 : `codec_unsupported`, désormais `protocol_version_unsupported`. Secret de plus de 8 octets en `X509Vnc` : `pin_missing`, désormais `codec_unsupported`. Rectangle hors bornes et encodage non demandé en cours de session : `target_unreachable`, désormais `codec_unsupported` (`vncScreenSession`). Une cible qui refuse d'elle-même avant négociation (`ErrTargetRefused`) dit `target_unreachable`.
- `deploy/docker-compose` : le profil `recording` ne démarrait pas sur une installation neuve (`chmod: /config/s3.json: Operation not permitted`). `seaweedfs-config.sh` remplace le fichier et pose le mode avant le propriétaire : `CHOWN` reste sa seule capacité.
- `TestCompose_TheMVPJourney…` échouait : sa liste d'identités ignorait `rdp-vnc-proxy`, que `pki.sh` émet depuis ADR-0071. La liste est complétée, l'assertion reste exacte.
- `TestClientAddress_TheLimitsAreAdjustable` et `TestSessionRate_…` dépendaient d'un port fermé qui refuse aussitôt. Ici il ne répond pas, chaque requête durait 30 s et le limiteur se rechargeait. Ils ont un amont qui répond (`answeringUpstream`), assertions inchangées : 154,9 s en échec, puis 6,1 s.
- `coder/websocket` est marqué direct dans `test/integration/go.mod`, le test l'important.

**Prouvé** (commandes lancées dans cette session) :

- `TestScreenFlow_VNC…` : vert en 77,5 s avec TigerVNC 1.13.1 `X509Plain` ; parcours réel et refus d'un mauvais mot de passe verts aussi en `X509Vnc`. Sept refus nouveaux, et ce que la cible a reçu est demandé à la cible. Aucun secret de cible dans la sortie des dix services. Coupure de la cible réelle prouvée par un relais TCP témoin.
- `TestCompose_AVNCSession…` : vraies images et vrai SeaweedFS, profils `recording` et `rdp-vnc`. Image identique à l'octet au replay, enregistrement scellé, clavier reçu, révocation qui coupe la cible, chaîne d'audit vérifiée, proxy et stockage non publiés, recorder arrêté : `503` sans contact avec la cible, aucun secret dans les journaux, job `seaweedfs-config` rejouable.
- `go test ./test/integration/` sans base : 63 tests passés, 31 sautés, 0 échec en 398,7 s. `TestCompose` : 4/4 en 142,9 s. `make build vet test` : 47 paquets verts. `-race` vert sur `pkg/vnc`, `pkg/proxycore`, le proxy, la Gateway et le Broker. `make ui-test` : 77 tests. 8/8 mutations tuées.

**Limites** :

- `make test-integration` dépasse ici sa limite de 300 s (398,7 s sans échec) : limite du Makefile laissée telle quelle.
- `make test-postgres` et les suites Go avec base n'ont pas été rejouées : `psql` est absent de l'hôte. Seul `TestScreenFlow` a tourné sur PostgreSQL. `buf` est absent aussi : contrats déjà générés, `make -o proto-gen`.
- Un mot de passe refusé par la cible se dit `target_unreachable` : §12 n'a pas de code pour ce cas, et l'opérateur peut chercher une panne réseau.
- Le test Compose utilise une clé locale pour le recorder, pas Transit. `up --wait` réussit alors qu'un recorder sans clé redémarre en boucle (constaté) : les sessions refusent, mais rien ne le signale à l'installation.
- Le clavier sur un vrai TigerVNC n'a pas de témoin : aucun client X n'y affiche ce qui est tapé.
- `deploy/base44` n'a toujours pas `rdp-vnc-proxy`.

## 2026-11-06 — ADR-0071, incrément 69 : la prévisualisation Base44 ouvre un écran

`deploy/base44` reçoit `vnc-target` (TigerVNC réel, VeNCrypt/X.509, `cat` dans un terminal), `rdp-vnc-proxy` et le compte `acc_demo_vnc`. `seaweedfs-config` revient à la seule capacité `CHOWN`, alignée sur `deploy/docker-compose` depuis l'incrément 68.

**Défaut corrigé, rouge mesuré** : le seed se disait terminé dès que le compte existait et ignorait les statuts HTTP. Un épinglage faux restait en place, le seed annonçait un succès, et toute session finissait en `pin_mismatch`. « Terminé » veut désormais dire que le compte épingle le certificat de cette cible ; une étape refusée arrête le seed, 409 valant « déjà là ».

**Prouvé** (commandes lancées dans cette session, `TestBase44Preview` sur la pile réelle) :

- Installation neuve (`down -v`, puis `up -d --wait`) : tous les services sains, `acc_demo` et `acc_demo_vnc` listés à travers le port 3000, 2 sous-tests verts.
- Avec `BASE44_PUBLIC_HOST_SUFFIX=sandbox.example.test` : 3 sous-tests verts. Sans la variable, `SCREEN_ALLOWED_ORIGINS` est vide.
- Le clavier a un témoin : l'écran de TigerVNC change seulement si la touche arrive au terminal.
- Aucune occurrence de `demo-vnc`, de son encodage base64 ni du mot de passe opérateur dans les journaux de la pile.
- 4/4 contre-épreuves : seed sur un `PUT` refusé (`exit=1`), Vite sans `ws` (3 sous-tests rouges), origines élargies à `*example*` (2 rouges), cible sans terminal (clavier rouge). Retour au vert vérifié ensuite.
- Le test se saute sans `BASE44_PREVIEW_URL`.

**Limites** :

- Parcours exercé par le protocole, pas dans un vrai navigateur : aucun navigateur ni Playwright ici. Le lecteur d'écran de l'Admin UI n'a pas été rejoué contre cette pile.
- `TestBase44Preview` n'est pas en CI et ne démarre pas la pile. Le suffixe public est simulé par l'en-tête `Origin`, pas par le vrai domaine du bac à sable.
- La relecture de l'enregistrement n'est pas éprouvée sur cette pile ; elle l'est sur `deploy/docker-compose` (incrément 68).
- Le proxy lit sa racine de confiance au démarrage : si les volumes de `vnc-target` sont recréés seuls, le seed répare l'épinglage, mais `rdp-vnc-proxy` doit être redémarré.
- La cible a un mot de passe et une clé de développement, et son image n'est pas analysée par Trivy, comme les autres images Base44.
- Le premier `build` a échoué une fois sur une coupure réseau vers `proxy.golang.org` (`connection reset`) ; la nouvelle tentative a réussi.

## 2026-11-06 — Base44 : une vraie session SSH sur `acc_demo`, et la pile survit à un redémarrage

Signalé par le propriétaire : `403 — no policy matches` en ouvrant une session sur `acc_demo`. Le refus était exact : aucune politique, cible fictive (`10.0.4.12`), clé privée jetée, port 2222 non publié. Une politique seule aurait seulement déplacé l'échec.

**Corrigé** : `demo-ssh-target` (cible du dépôt, rien n'est exécuté) rejoint la pile ; `acc_demo` y pointe avec sa clé d'hôte épinglée et sa politique ; `127.0.0.1:2222` est publié.

**Défaut trouvé en reprenant la pile, rouge observé** : `authentication` n'avait pas `SKIP_DEMO_SEED` (ADR-0033). Tout redémarrage du service sur une base existante échouait sur le doublon `demo-dba` (`seed: username already exists`), en boucle. Ce compte, au mot de passe connu, existait aussi dans la prévisualisation. Mon incrément 69 ne l'avait pas vu : il n'avait redémarré que le seed.

**Prouvé** (projet Compose isolé `obtest`, volumes du propriétaire conservés) :

- Installation neuve : `TestBase44Preview`, SSH et écran verts. Puis `down` et `up --wait` sur les mêmes volumes : sains, seed sans écriture, de nouveau verts.
- Ticket rejoué refusé. Client OpenSSH réel : `whoami` donne `out:whoami`.
- 3/3 contre-épreuves : clé d'hôte fausse (`nothing was sent to it`, réparée ensuite par le seed), Command Recorder arrêté (`connect` 503), cible arrêtée.
- Aucune occurrence de `demo-ssh-preview`, de son encodage base64 ni de `demo-password` dans les journaux.
- Installation existante : `authentication` repart, l'écran VNC reste vert, `acc_demo` garde `10.0.4.12:22` et le `403`, et le seed le dit.

**Limites** :

- L'API ne déplace pas un compte : une installation existante garde l'ancien `acc_demo` jusqu'à `down -v`. Le `demo-dba` déjà créé y reste aussi.
- L'Admin UI n'a pas de bouton de connexion SSH : elle crée la session, le ticket s'obtient par l'API.
- L'opérateur de démonstration lit `403` sur `/sessions/{id}/recording`, faute du rôle : la relecture de la commande n'est pas vérifiée sur cette pile. Elle l'est dans `TestCompose`.
- La clé d'hôte du seed dépend de `DEMO_TARGET_PASSWORD` : les changer ensemble, sinon la session est refusée.

## 2026-11-06 — ADR-0071, incrément 70 : CredSSP contre un vrai serveur RDP

Reprise d'ADR-0071 par ce qui manquait le plus : `pkg/rdp` n'avait jamais parlé à un vrai serveur. Contre FreeRDP 3.15, cinq défauts ou manques, tous invisibles sur les faux serveurs (détail et amendement dans l'ADR) : drapeaux de `RDP_NEG_RSP` refusés, preuve NTLMv2 calculée avant l'ajout des AV_PAIR, `VERSION` non négocié, `KEY_EXCH` absent, `request-mic` refusé. Le faux serveur du test unitaire reproduisait l'erreur de la preuve ; il recalcule désormais depuis ce qu'il reçoit.

**Prouvé** (dans cette session) : `make test-rdp-interop`, 3 sous-tests verts, dont mauvais mot de passe et pin d'imposteur. `go test -race ./pkg/rdp` vert. 9/9 mutations tuées, dont 5 rejouées contre le vrai serveur. FreeRDP 2.11 a été écarté : il attend du NTLM nu, hors de SPNEGO.

**Limites** : pas de Windows. Le passage de la séquence à 1 après le MIC est mesuré sur FreeRDP, non normatif. Un serveur qui demande le MIC et compte autrement fermera la session : refus, pas contournement. `make test-rdp-interop` n'est pas en CI. La connexion échoue ensuite à la réponse MCS/GCC. RDP reste non exposé.

## 2026-11-06 — ADR-0071, incrément 71 : un écran RDP réel, sans route opérateur

`RDPCodec.Open` aboutit contre FreeRDP 3.15, avec image et entrée. Onze défauts corrigés, tous invisibles sur les faux serveurs (table dans l'ADR). Le décodeur RDP6 des incréments 29 à 33 lisait les bits du format à l'envers et remettait à zéro les runs. Les tests et les gabarits encodaient les mêmes erreurs : ils sont réalignés, et `pkg/rdp/realserver_bytes_test.go` ajoute des octets capturés.

**Deux leçons mesurées.** Un premier test « l'image a changé » passait sans que le clavier ait rien fait : l'écran arrive par tranches. Le test attend désormais un écran stable, et limite la différence aux lignes du terminal. Et c'est en regardant la capture qu'on a vu les bandes de pixels faux, qu'un test d'image non vide acceptait.

**Prouvé** (dans cette session) : `make test-rdp-interop` vert, écran blanc et noir aux bons endroits, touches visibles dans `xterm` (`cat`) ; 10/10 passages stables après correction de l'instabilité (forme longue des longueurs Fast-Path) ; `go test -race ./pkg/rdp` et le service verts ; `make build vet` sans erreur ; fuzz Fast-Path 20 s sans panique ; 15/15 mutations tuées. Le harnais de mutation signalait à tort « vert » sur une mutation qui ne compile pas : corrigé, puis rejoué sur les 4 concernées.

**Bogue amont vérifié dans le code source** : `freerdp_bitmap_planar_delta_encode_plane`, FreeRDP 3.15, `BYTE s2c` et test `s2c >= 0` toujours vrai. D'où la bande grise sur les transitions fortes, et sans doute les glyphes pâteux. Notre décodeur n'est pas déformé ; il garde l'arithmétique modulo 256 où FreeRDP sature : **à trancher sur Windows**.

**Limites** : aucune cible Windows, et rien ne prouve que les assouplissements y suffisent ; texte lisible non prouvé ; `Deactivate All` ferme la session (la cible de test a été alignée sur 1280×800 pour cela) ; pas de fragments Fast-Path ; aucun ordre graphique annoncé, donc les décodeurs d'ordres restent sans contact réel ; pointeur non dessiné ; enregistrement RDP non éprouvé ; pas de scancode côté Admin UI ; `make test-rdp-interop` hors CI. RDP reste non exposé.

## 2026-11-06 — Porte Trivy : CVE-2026-78661 dans `golang.org/x/net`

Le job `Images — Trivy` échouait sur `75bb7ff` et `b9aa958`, sans changement de `go.mod` depuis le dernier commit vert (`b487094`). La CVE (publiée le 27 octobre, HIGH) est un déni de service de `x/net/html`, signalé par module dans `api-gateway`, `rdp-vnc-proxy` et `video-recorder`, en v0.60.0.

**Montée, pas d'exception** : `x/net` passe à v0.62.0 dans les quatre modules qui le déclarent (`proto`, `api-gateway`, `rdp-vnc-proxy`, `video-recorder`). `x/sys`, `x/text`, `x/crypto` et la directive `go 1.26.0` suivent parce que `x/net` 0.62 les exige. `.trivyignore.yaml` n'est pas touché. `go work sync` a été essayé et annulé : il réordonnait `go.work` et touchait d'autres modules.

**Prouvé** (dans cette session, Trivy 0.76.1 vérifié contre l'empreinte de la CI) : rouge reproduit sur l'image de `b9aa958`, un seul constat ; `make scan-images` vert, base PostgreSQL comprise ; `make build vet` sans erreur ; tests des trois services verts ; `go mod tidy` ne change aucun `go.mod`.

**Non établi** : `go list -deps` montre qu'aucun des trois services ne lie `x/net/html`, donc le code vulnérable ne semble pas embarqué ; `govulncheck` n'a pas été lancé pour le confirmer. Que la base de Trivy ait intégré la CVE entre les deux CI est une déduction, le journal du job n'étant pas lisible ici.

## 2026-11-06 — ADR-0071 reste en cours : validation Windows à réaliser

À la demande du propriétaire, ADR-0071 reste marqué en cours, le temps qu'il mette en place une machine Windows. La décision reste `Accepté`, le vocabulaire des statuts étant fermé : « mise en œuvre en cours » est écrit à côté, dans l'ADR et dans l'index. Ce que la validation doit établir est en tête de l'ADR. Il faudra alors l'adresse, un compte de test jetable et le certificat de la cible, qui n'entrent jamais dans le dépôt.

## 2026-11-06 — ADR-0074 : notifications au format Slack et Teams

ADR accepté par le propriétaire le même jour, sans nouveau service. `ALERT_NOTIFY_FORMAT` et `BREAKGLASS_NOTIFY_FORMAT` valent `generic`, `slack` ou `teams`. Slack et Teams ne reçoivent que la phrase déjà assainie. La documentation qui présentait Teams comme récepteur du corps générique est corrigée : Microsoft indique avoir retiré ses connecteurs en mai 2026.

**Prouvé** (dans cette session, sur récepteurs de test) : voir l'ADR ; 11/11 mutations tuées ; `-race` vert ; parcours d'approbation, de quotas et d'alertes verts.

**Non prouvé** : aucun vrai Slack ni Teams n'a été essayé. La carte adaptative vient de la documentation de Microsoft, et le rendu de la phrase reste à regarder. `TestRealChannel` attend `NOTIFY_INTEROP_SLACK_URL` et `NOTIFY_INTEROP_TEAMS_URL`. Le premier critère de sortie de la v0.0.1 reste ouvert jusque-là ; le ticket n'est toujours pas vérifié dans un ITSM.

## 2026-11-07 — ADR-0074 : premier essai contre un vrai flux Teams

Essai du propriétaire sur sa machine, le mien n'a porté que sur la lecture des résultats. Un flux réservé répond `401` à `TestRealChannel` : son URL n'a ni `sp`, ni `sv`, ni `sig`, et le même flux accepte un appel portant un jeton `az` de son compte. Avec un flux réglé sur « Anyone », `TestRealChannel` passe en 0,76 s. La cause n'était donc pas le client. La documentation exige maintenant ce réglage et le dépannage nomme ce `401`.

Le `202` ne prouvait pas la livraison : le canal restait vide, car l'action du modèle publiait son texte d'exemple. Corrigé par le propriétaire : boucle « For each » sur `triggerOutputs()?['body']?['attachments']`, puis « Publier une carte » sur `item()?['content']`. Modèle écrit dans `docs/administration/notifications.md`.

**Prouvé** : un vrai canal Teams affiche le corps `teams` d'OpenBastion : « OpenBastion: test message of ADR-0074, nothing to do. A neutralized mention reads: ??here? ». `SafeText` neutralise bien la mention.

Puis `TestRealChannel_TheAuditServicePushesTheVaultsAlertToTeams_Signed` (`test/integration`, ignoré sans `NOTIFY_INTEROP_TEAMS_URL`) : un vrai Audit Service sous mTLS pousse le `vault.rotation_overdue` écrit avec le certificat du Vault, signé, au format `teams`. Passe en 9,7 s ; le propriétaire voit l'alerte dans le canal (événement `evt_1794045768743151989_1`). Contre-épreuve : contre un récepteur mort, le test échoue sur « not delivered ». L'URL passe par l'environnement du processus, jamais par un argument, et le test refuse un journal qui la contient.

Puis `TestRealChannel_TheBrokerTellsTeamsOfABreakGlassRequest_AndOfItsApproval` : vraie Gateway, Broker, Authentication, Authorization et Audit Service, Vault simulé (`playVaultAccounts`). `sre-oncall` demande 10 min avec une justification, `lead-bob` approuve ; le Broker, signé (`BREAKGLASS_NOTIFY_SECRET`), au format `teams`. Passe en 17 s ; le propriétaire voit les deux cartes de `session_261936f7df634def`, la seconde « APPROVED by user_78dc8ce312e0d7e6 », et la justification dans aucune. Contre-épreuve : contre un récepteur mort, échec sur « not delivered ». Le test d'alerte passe du port 18793, déjà pris par `breakglass_discovery_test.go`, à 18860.

**Non prouvé** : l'alerte née d'une vraie rotation en échec (`rotation_alert_flow_test.go` le prouve contre un récepteur de test)  ; une demande d'accès avec ticket vers Teams ; le ticket dans un ITSM.

**Slack réel** (même jour) : le premier essai répond `302`, car l'URL fournie était un lien Workflow Builder (`slack.com/shortcuts/…`) et non un webhook ; rien n'est publié, et la redirection n'est pas suivie, comme prévu. Avec un webhook entrant (`hooks.slack.com/services/…`), `TestRealChannel` passe en 0,46 s, et le propriétaire voit la phrase, `??here?` compris, sans notification. Dépannage : la ligne du `302` est ajoutée. **Non prouvé** : un message de service réel vers Slack ; une demande d'accès avec ticket vers l'un ou l'autre canal. Le premier critère de sortie de la v0.0.1 reste ouvert.

**Limite** : un tenant qui interdit « Anyone » ne peut pas utiliser ce canal. OAuth (client credentials) demanderait son propre ADR.

## 2026-11-07 — ADR-0074 : services réels vers vrais Teams et Slack, demande avec ticket

`test/integration/notify_real_channel_test.go` tourne pour chaque URL fournie (`NOTIFY_INTEROP_TEAMS_URL`, `NOTIFY_INTEROP_SLACK_URL`) ; sans aucune, ses deux tests sont ignorés. Le scénario du Broker passe sur un vrai Vault (`gatewaySetApproval` le demande). `sre-oncall` demande un break-glass avec justification, puis un accès avec le ticket `CHG0074001` ; `lead-bob`, qui détient `breakglass-approve` et `session-approve` sur ces deux comptes, approuve chacun. Ports : Audit 18860 et 18859, Broker 1887x et 1888x.

**Prouvé** (59 s, 4 sous-tests verts) : les cinq messages s'affichent dans les deux canaux, d'après le propriétaire. Contre-épreuve : avec deux récepteurs morts, les 4 sous-tests échouent sur « not delivered », chaque scénario allant jusqu'au bout. Aucun journal ne porte une URL ni le secret. **Premier critère de sortie de la v0.0.1 atteint** : roadmap mise à jour, ticket vérifié dans son format (ADR-0067). Choix renversable : je l'ai marqué atteint à la place du propriétaire.

**Non prouvé** : l'alerte d'une vraie rotation en échec vers un vrai canal ; qu'aucun des messages affichés ne contienne la justification a été demandé au propriétaire, qui a confirmé l'affichage des cinq messages sans le redire pour cet essai (il l'avait confirmé pour le break-glass seul).

## 2026-11-07 — ADR-0076 : plusieurs fournisseurs d'identité à la fois

ADR accepté par le propriétaire le même jour (« J'accepte ADR-0076 tel quel, avec Dex pour la preuve »). `IDENTITY_PROVIDERS_FILE` déclare plusieurs émetteurs OIDC et annuaires ; les variables `OIDC_*`/`LDAP_*` restent valides, jamais avec le fichier. Un compte fédéré est retrouvé par `(identity_source, identity_provider, external_subject)` (migration `006`). Routes : `GET /auth/oidc` ; `provider` pour `/auth/oidc/start` et `directory` pour `/auth/ldap/login`, obligatoires parmi plusieurs ; `GET /auth/ldap` donne les annuaires. CLI : `mfa enrollment-code -directory-id`. Admin UI : un choix par annuaire, un bouton par fournisseur.

**Prouvé** : le défaut, mesuré sur `main` dans un worktree : un autre émetteur au même `sub` rejoint le compte existant. Ici, deux comptes. Application : 8 mutations sur 8 tuées, plus celle des codes MFA. PostgreSQL : tests verts sur `obpg`. Processus réels : OpenLDAP, Samba AD et deux Dex v2.46.0 actifs en même temps, 8 sous-tests verts, 2 mutations tuées. `make build vet test` verts (47 paquets ; `make -o proto-gen`, `buf` absent de la machine). Parcours LDAP existants verts. Vitest : 80 verts.

**Non prouvé, ou limites** :
- un cas du parcours OIDC existant (`no provider there`, émetteur `http://127.0.0.1:1`) attend au lieu de refuser sur cette machine WSL : une connexion vers ce port n'y est jamais refusée (`curl` : 10 s). Le chemin de code n'a pas changé ; la CI tranchera ;
- changer l'émetteur d'un identifiant, ou `OIDC_ISSUER` avec les variables, garde les comptes (`known-limitations.md`) ;
- ~~l'audit d'une connexion d'un compte du fournisseur `""` ne nomme pas son fournisseur, et les refus d'annuaire ne nomment pas l'annuaire~~ : corrigé le 7 novembre 2026 (section suivante « ADR-0076, point 10 »).

**Choix renversables** : le fichier refusé s'il est modifiable par son groupe ou par d'autres ; la limite de 16 fournisseurs ; le critère de sortie marqué atteint à la place du propriétaire.

## 2026-11-07 — ADR-0078 : chaque fournisseur OIDC garde son émetteur

ADR accepté par le propriétaire le même jour (« J'accepte ADR-0078 tel quel, go pour la mise en œuvre »). Table `identity_provider_bindings` (migration `007`) : l'émetteur de chaque `id` et du fournisseur `''`, retenu au premier démarrage. Un autre émetteur refuse le démarrage ; un changement se déclare par `previous_issuer` / `OIDC_PREVIOUS_ISSUER`, exactement l'émetteur retenu, et est écrit à l'audit (`auth.identity_provider_rebound`, détails ADR-0068) avant la ligne. Tout ou rien pour l'ensemble des fournisseurs, dans une transaction, après les autres contrôles. Le client d'audit d'Authentication envoie désormais des détails (contrat `EmitEventRequest.details`).

**Prouvé** :
- le défaut, mesuré sur `main` (`3159a68`) par un test jetable : un autre émetteur au même `sub` retrouve le même compte par les trois voies (variables, entrée du fichier, reprise par `adopt_legacy_accounts`) ;
- application : 10 tests, 5 mutations sur 5 tuées ; PostgreSQL : 2 tests (dont deux transactions simultanées), 3 mutations sur 3 tuées ;
- processus réels (`issuer_binding_flow_test.go`, 5 à 7 s, vrais PostgreSQL, Audit Service, Authentication et Gateway, deux émetteurs de test) : 9 sous-tests verts, 2 mutations tuées (garde-fou retiré, audit écrit après la ligne). Les trois tests de fédération passent deux fois de suite sur la même base ;
- `make build vet test` verts ; séquence du job PostgreSQL de la CI rejouée en local sur une base neuve : `make test` vert, `make test-postgres` 93 verts et 1 rouge (le cas `no provider there`, l'effet WSL déjà noté, inchangé), intégration 96 verts, 7 ignorés, 0 rouge (810 s).

**Non prouvé, ou limites** :
- le cas `no provider there` reste invérifiable sur cette machine ; la CI tranche ;
- confiance au premier démarrage : un émetteur déjà changé avant cette version est retenu tel quel ;
- un changement déclaré est la parole de l'administrateur, consignée, pas une preuve ;
- les annuaires ne sont pas couverts (`known-limitations.md`) ;
- si la validation échoue après l'écriture à l'audit, l'audit dit un changement non retenu ; le démarrage suivant le refait.

**Choix renversables** : l'émetteur comparé au caractère près ; `(variables)` comme ressource d'audit du fournisseur `''` ; un émetteur de plus de 256 octets refusé au changement ; les tests qui réutilisent un `id` fixe oublient d'abord ce qu'un passage précédent a retenu.

## 2026-11-07 — ADR-0076, point 10 : l'audit nomme le fournisseur de chaque connexion

Écart relevé sur ADR-0076 : seul le nom du compte (`oidc:<id>:<sub>`) disait le fournisseur. Les comptes du fournisseur `""` et les refus d'annuaire n'en disaient rien. Désormais, `auth.login`, `auth.login_mfa`, `auth.login_webauthn` et `auth.login_refused` portent dans leurs détails (ADR-0068, hash v4) `identity_source` et, hors comptes locaux, `identity_provider`. Un compte du fournisseur `""` est nommé d'après l'entrée qui le reprend, ou `(variables)`. Un refus d'annuaire nomme l'annuaire, avant comme après le réseau. Le refus d'un second facteur nomme l'annuaire de sa connexion. Aucun schéma ni contrat ne change : le client d'audit envoyait déjà des détails (ADR-0078).

**Prouvé** :
- application : 5 tests (connexion OIDC, annuaire et locale ; compte repris nommé d'après l'entrée ; fournisseur des variables ; refus d'annuaire, avant et après le réseau, et refus local ; refus d'un code d'enrôlement). Sur `main`, ils ne compileraient pas (ni `VariablesProvider` ni détails) : la contre-épreuve est la mutation qui retire les détails. 4 mutations tuées (connexion sans détails, entrée qui reprend non nommée, refus d'annuaire mal nommé, refus de second facteur mal nommé). Une première version de la troisième mutation survivait : elle ne touchait que le refus avant réseau, qu'aucun test ne couvrait. Le cas est ajouté, et la mutation est tuée ;
- processus réels, vrai Audit Service : `audit_login_flow_test.go` (compte local : `identity_source` local, sans fournisseur) et `issuer_binding_flow_test.go` (variables : `(variables)` ; entrée du fichier : son `id` ; compte repris : l'entrée qui le reprend). Les détails sont acceptés par l'Audit Service, sinon aucun jeton ne serait émis. La mutation « connexion sans détails » fait échouer les deux tests.

**Limites** :
- un émetteur d'audit sans détails (aucun en production : le client de `cmd/authentication` les envoie) écrit l'événement sans eux ;
- un refus OIDC au retour (`401`) n'est pas un `auth.login_refused` : il n'a pas de nom de connexion, comme avant.

**Choix renversables** : les noms des deux clés (`identity_source`, `identity_provider`) ; aucun `identity_provider` pour un compte local.

## 2026-11-07 — ADR-0079 : Entra ID, profil OIDC lié à un tenant

ADR accepté par le propriétaire le même jour. Une entrée `oidc` de `IDENTITY_PROVIDERS_FILE` prend `"profile": "entra"` et `"tenant_id"` (GUID en minuscules). L'émetteur doit être exactement `https://login.microsoftonline.com/<tenant_id>/v2.0` (vérifié à la lecture du fichier et à la construction du fournisseur). Chaque jeton doit porter ce `tid`. Un overage de groupes (`_claim_names` qui nomme les groupes, `hasgroups` ; `_claim_sources` seul n'en est pas un) est refusé et jamais suivi. Les rôles ne viennent que de la table de l'entrée. Le profil ne demande pas de scope `groups`. Aucune nouvelle variable, aucune migration, aucune route.

**Prouvé** :
- infrastructure : 7 tests, mutations tuées (tenant, émetteur, autorités multi-tenant, `_claim_names` des groupes accepté, tout `_claim_sources` refusé) ;
- processus réels (`entra_flow_test.go`, 4 à 6 s) : vrai binaire, vrai émetteur en HTTPS, faux Entra ID derrière un proxy `CONNECT` de test et une autorité de test. 6 sous-tests verts, 3 mutations tuées ;
- `make build vet test` verts ; tests de contrat, et tests de fédération sous PostgreSQL (Entra, quatre fournisseurs, émetteur, OIDC, audit des connexions) verts.

**Non prouvé, ou limites** :
- **aucun essai contre un vrai tenant Entra** : le scope demandé et la forme réelle des jetons (claim `groups` en GUID, `tid` en minuscules) sont tirés de la documentation Microsoft ;
- overage : l'utilisateur ne peut pas se connecter (pas de Graph) ;
- comptes invités B2B : seulement au titre du tenant déclaré ;
- pas de SCIM, pas de synchronisation hors connexion.

**Choix renversables** : `tenant_id` exigé en minuscules (le `tid` du jeton est comparé sans casse) ; `_claim_sources` seul ne refuse pas — décision du propriétaire, qui a corrigé la première mise en œuvre (`dd770c7`) ; le scope `openid profile email` pour le profil `entra`.

## 2026-11-07 — ADR-0080, incrément 1 : la recherche des commandes

ADR accepté par le propriétaire le même jour. `GET /recordings/search?q&from&to` : le Command Recorder déchiffre à la volée les sessions dont l'enregistrement a commencé dans la fenêtre. Les bornes sont fixes : 31 jours, 200 sessions, 50 commandes par session, 1 000 au total. Chaque session est autorisée avant d'être déchiffrée. `recording.search` est écrit avant tout déchiffrement, avec l'empreinte HMAC de `q` (`SEARCH_AUDIT_KEY_FILE`). Puis un `recording.read` est écrit par session divulguée, avant la réponse. Sans clé : `404`. Migration `002_search_window.sql`. Dépendance directe `golang.org/x/text` (déjà dans l'espace de travail).

**Prouvé** :
- application : 7 tests, 6 mutations sur 6 tuées ;
- magasins : contrat de la fenêtre et du parcours, en mémoire et sous PostgreSQL ;
- processus réels (`recording_search_flow_test.go`) : 7 sous-tests verts, dont aucune commande en clair dans aucune colonne du Recorder ; la mutation « autorisation retirée » y est tuée ;
- Transit réel (OpenBao local) : une recherche à la borne (200 sessions × 50 commandes) prend 1,08 à 1,52 s.

**Non prouvé, ou limites** :
- les commandes de ces tests sont enregistrées par la route du Recorder, pas tapées dans une vraie session SSH ;
- une session parcourue sans correspondance a été déchiffrée sans `recording.read` (seuls les compteurs le disent) ;
- une session dont la KEK n'est plus détenue fait échouer la recherche entière ;
- **reste à faire** : la recherche des sessions (`GET /sessions/search`, incrément 2) et l'Admin UI (incrément 3).

**Choix renversables** : la borne de 1 000 commandes par réponse ; l'échec entier sur une KEK absente ; le préfixe `search-` des identifiants de recherche ; la recherche désactivée par défaut dans les déploiements (aucune clé générée par `init.sh`).

## 2026-11-07 — ADR-0080, incrément 2 : la recherche des sessions

`GET /sessions/search?q&from&to&status&protocol&requestedBy&privilegedAccountId&breakGlass&cursor` : le Session Broker cherche dans les métadonnées (demandeur, compte, justification, ticket), par `ILIKE … ESCAPE`, sans joker. Fenêtre de 31 jours, 50 sessions par page, 500 regardées au plus ; `next` est un curseur opaque. Qui voit une session est qui peut la lire (ADR-0021). Chaque session servie au titre d'une politique écrit un `session.read` avant la réponse ; sinon, `503`. Migration `005_search_window.sql`.

**Prouvé** : application, 7 tests et 5 mutations sur 5 tuées ; contrat des magasins en mémoire et sous PostgreSQL, échappement prouvé par mutation ; processus réels, 5 sous-tests et une mutation tuée.

**Limites** : le repli de casse est celui de PostgreSQL (`ILIKE`), pas la normalisation NFC des commandes ; une page de moins de 50 sessions avec un `next` n'est pas la fin ; **reste l'Admin UI** (incrément 3).

**Choix renversables** : `q` facultatif ; 500 sessions regardées par page ; le format du curseur ; le demandeur et le décideur sans événement, comme pour la lecture.

## 2026-11-12 — ADR-0090, lot A : l'acquittement du Video Recorder, seul et à plusieurs

`TestVideoRecorderAckLatency` (`services/proxy/rdp-vnc-proxy/internal/interfaces`, `RECORDER_MEASURE=1`, `TEST_DATABASE_URL`, `RECORDER_MEASURE_DUMP`) mesure le temps entre l'envoi d'une image et son acquittement : le délai que chaque image attend avant d'être montrée. Il utilise le vrai Recorder sur PostgreSQL et le vrai client du proxy, avec 1, 5 et 10 sessions de 60 images à 50 ms.

Le tableau est dans ADR-0090. En bref : 15 à 30 ms en médiane jusqu'à 10 sessions, pour les images partielles et les petites images clés ; avec de grosses images clés (184 Ko), une queue de 0,1 à 0,5 s au 95ᵉ centile et jusqu'à 1,3 s au maximum dès 5 sessions.

**Limites** :
- tout tourne sur un seul hôte de 6 cœurs ;
- le stockage objet est en mémoire : la latence propre de S3 n'est pas comptée ;
- les mesures sont bruitées (deux passages, deux queues différentes) ;
- au-delà de 10 sessions, rien n'est mesuré.

**Défaut du harnais, corrigé** : au premier passage, l'image clé de départ des sessions partielles faisait 64 × 64, et le Recorder refusait à bon droit des images partielles de 1280 × 800.

## 2026-11-12 — ADR-0090, lot A : l'acquittement avec un vrai S3

`TestVideoRecorderAckLatency` accepte `RECORDER_MEASURE_S3_ENDPOINT` : le Recorder écrit alors dans ce S3 au lieu du stockage en mémoire de l'épreuve. Il faut un accès en HTTP clair, la clé `test` et le secret `test-secret` ; le seau `screens` est créé s'il manque. Mesuré contre un SeaweedFS 4.52 jetable (`weed server -s3`, image déjà présente), sur le même hôte.

Le tableau est dans ADR-0090. En bref : médiane de 12 à 74 ms avec S3 (11 à 33 ms en mémoire) ; 95ᵉ centile jusqu'à 0,4 s ; maximum au-delà d'une seconde dans deux cas (1,1 et 2,4 s, à 10 sessions).

**Limites** :
- deux passages S3 seulement, très bruités ;
- SeaweedFS en nœud unique sur le même hôte, sans réseau ni TLS : un S3 distant ajoute son aller-retour ;
- toujours pas de scène vidéo, ni plus de 10 sessions.

**Défaut trouvé en chemin, non corrigé** : quand l'adresse de PostgreSQL ne répond pas (paquets perdus, sans refus), le Video Recorder reste bloqué au démarrage, malgré son délai de 10 s. Ici, le conteneur PostgreSQL du bac à sable avait redémarré et changé d'adresse. La cause : `sql.Open("postgres", …)` passe par `Driver.Open`, sans contexte, et lib/pq compose alors le numéro sans délai si le DSN n'a pas de `connect_timeout`. Le `PingContext` n'y peut rien. Les sept services qui ouvrent PostgreSQL ainsi sont concernés. Inscrit au backlog. Corrigé ensuite : voir la section suivante.

## 2026-11-12 — Une adresse PostgreSQL muette n'arrête plus le démarrage

Les sept services qui ouvrent PostgreSQL (Authentication, Authorization, Session Broker, Password Vault, Audit Service, Command Recorder, Video Recorder) passent maintenant par un connecteur lib/pq (`openPool`, dans `postgres_open.go` de chacun), et non plus par `sql.Open("postgres", …)`.
- **Délai par défaut** : une connexion sans `connect_timeout` dans le DSN reçoit 10 s. Ce délai couvre la composition du numéro et l'échange de démarrage de PostgreSQL. Un `connect_timeout` donné par le DSN l'emporte.
- **Contexte** : il borne désormais aussi la composition du numéro de chaque connexion.

**Prouvé** :
- `TestOpenPostgres_GivesUpOnASilentServer` : contre un serveur qui accepte la connexion sans jamais répondre, l'ouverture abandonne (`i/o timeout`). Rouge d'abord : sans le correctif, elle attendait encore au bout de 5 s.
- `TestOpenPostgres_KeepsTheDSNsConnectTimeout` : le délai du DSN l'emporte sur le défaut.
- Mutations : sans le défaut, le premier test échoue ; avec un défaut qui écrase le DSN, le second échoue.
- Les tests PostgreSQL des sept services passent sur une base neuve, ainsi que `TestScreenFlow`.

**Non prouvé** : une adresse qui perd les paquets à la composition du numéro, faute d'adresse muette hermétique. C'est le même délai qui s'applique, et le cas du 12 novembre en relevait.

**Écart local connu** : sous WSL, `TestPostgresFlow_FederatedLoginWithOIDC_RolesFromTheDeclaredMapOnly` échoue sur « must refuse to start ». Il échoue de même sur main, sans ce changement (un port fermé y donne un délai, pas un refus).

**Renversable** : 10 s ; un fichier par service plutôt qu'un module `pkg/` partagé (un module de plus aurait touché `go.work`, le Makefile et une dizaine de documents pour quinze lignes).

## 2026-11-12 — ADR-0090, lot A : une scène vidéo contre Windows

Dernier point du lot A : une scène vidéo. La touche Windows n'atteint pas le shell (PR #101) : le test ne peut lancer aucun programme au clavier. Il demande donc la scène par un fichier du partage, comme le test de déconnexion.
- `oem/rdp-video.ps1`, lancé caché à chaque ouverture de session (entrée `Run` posée par `rdp-setup.ps1`), surveille `video-request` sur le partage.
- Chaque nouvelle demande (sa date d'écriture change) joue une scène : une fenêtre sans bord sur tout l'écran, des blocs de 8 pixels de couleur au hasard, renouvelés 25 fois par seconde, pendant 10 s. C'est le pire cas pour PNG : un majorant pour une vidéo.
- Le script note ce qu'il fait dans `video-status-<utilisateur>.txt` sur le partage, que la CI joint à ses artefacts.
- `TestRDPWindows_Measure` ajoute la scène `video`, en images entières puis partielles. Moins de 50 images dans la scène est une erreur : la vidéo n'a pas joué.

**Vérifié en CI** (PR #149) : la vidéo a joué sur les cinq cibles, 240 à 312 images par scène ; mais chaque demande a joué deux fois (deux noms pour le même partage). Au troisième passage (exécution 43245190987), une lecture par demande, les cinq jobs Windows verts : la cible envoie de 0,7 à 3,0 Mio/s, l'enregistrement reçoit de 1,0 à 1,3 Mio/s, et les images partielles n'y changent rien. Les chiffres sont dans ADR-0090.

**Deux défauts du script, corrigés au second passage** :
- chaque demande jouait deux fois : `\\host.lan\Data` et `\\<passerelle>\Data` sont le même dossier. Une demande est maintenant reconnue à sa date d'écriture, quel que soit le nom par lequel on la lit, et le journal n'est écrit qu'une fois ;
- `powershell -WindowStyle Hidden` montre sa console avant de la cacher, et prenait le clavier à Notepad pendant que les tests de clavier tapaient. Au second passage, deux tests de clavier ont échoué : sur la cible fr-FR, le texte tapé était à l'écran, mais l'enregistrement du fichier n'a pas eu lieu ; sur la cible 32 bpp, les touches étendues ne sont pas arrivées. Le script est maintenant lancé par `rdp-video.vbs` (`wscript`), sans aucune fenêtre.

**Assertion corrigée en chemin** : `TestRDPRecording_WhatTheOperatorSawIsWhatAnAuditorReplays` exigeait une seule lecture pour relire la session. Sur deux cibles, 168 images clés d'environ 25 Ko dépassaient les 4 Mio d'une réponse, et deux lectures étaient donc justes. Le test compte maintenant les lectures que les bornes imposent (600 images, 4 Mio), comme le Recorder remplit une réponse.

## 2026-11-12 — À 50 sessions, le Video Recorder perdait des images : le pool PostgreSQL

`RECORDER_MEASURE_SESSIONS` (par exemple `10,20,50`) fixe le nombre de sessions de `TestVideoRecorderAckLatency`.

**Trouvé** : à 50 sessions, des images n'étaient pas acquittées (`waiting for frame acknowledgement`). Le journal du Recorder disait `cannot assign requested address` : il ouvrait et fermait une connexion PostgreSQL presque à chaque image, faute de connexions gardées (`database/sql` en garde 2 par défaut), jusqu'à épuiser les ports de l'hôte. Une image perdue coupe sa session.

**Corrigé** : les sept services gardent 10 connexions (`poolSize`, dans `postgres_open.go`), au plus ouvertes et gardées inactives. L'essai a comparé le défaut, 10 et 25 à 50 sessions : 48 sessions sur 50 coupées par une image non acquittée avec le défaut, aucune avec 10 ou 25, et 10 aussi rapide que 25.
- **Test rouge d'abord** : `TestPostgres_PoolKeepsItsConnections` (sous `TEST_DATABASE_URL`) échouait sans le correctif, le pool n'ayant aucune borne.
- **Mutations** : sans `SetMaxIdleConns`, 2 connexions sur 10 restent ; sans `SetMaxOpenConns`, le pool n'a plus de plafond.
- **Mesuré après** : aucune image perdue à 10, 20 et 50 sessions, en mémoire comme avec S3 (SeaweedFS jetable), sur quatre passages. Le tableau est dans ADR-0090.

**Non corrigé, défaut du harnais** : `freePort` libère le port avant que le Recorder ne le prenne. Trois passages sur une douzaine sont tombés sur `address already in use` ; je les ai refaits.

**Instable sous charge, non lié** : `TestPostgresFlow_TransitKeepsTheKeys…/a_periodic_token_outlives_its_period` a échoué une fois dans toute la suite, et passe seul.

**Renversable** : 10 connexions par instance, en dur. Un réglage par variable d'environnement viendra si un déploiement en a besoin. Le guide de haute disponibilité dit comment dimensionner `max_connections`.

## 2026-11-13 — ADR-0096, incrément 1 : le canal cliprdr

`pkg/rdp/clipboard.go` : MS-RDPECLIP, texte seul (`CF_UNICODETEXT`), chaque sens selon son droit, borné à 65 526 octets UTF-16. Chaque canal statique a son lecteur. Rien ne l'allume hors des tests.
- **FreeRDP** (`TestRDPInterop_Clipboard`) : son serveur n'ouvre pas son presse-papiers (pas de Monitor Ready) ; la session continue.
- **Windows** (`TestRDPWindows_Clipboard`, en CI) : copie du texte de Notepad (un marqueur tapé avec des lettres placées de même en QWERTY et en AZERTY), puis collage d'un texte et relecture.
- **Premier passage en CI, les cinq Windows, même échec** : Windows envoie ses capacités et Monitor Ready (`received map[1:1 7:1]`), puis plus rien. Même pas la réponse à notre liste de formats, alors que le texte est copié dans Notepad. Cause supposée : nos fragments `cliprdr` partaient sans `CHANNEL_FLAG_SHOW_PROTOCOL`, que mstsc et FreeRDP posent sur ce canal (avec `CHANNEL_OPTION_SHOW_PROTOCOL` dans sa définition). Le serveur ignore l'option : c'est le drapeau de chaque fragment qui décide si `rdpclip` reçoit l'en-tête (MS-RDPBCGR 2.2.1.3.4.1). Les deux sont posés désormais, pour `cliprdr` seulement. **Confirmé par la CI** : les cinq Windows répondent désormais à la liste de formats (`received map[1:1 3:1 7:1]`). Windows Server 2019 et 2022 en 32 bpp copient et collent, « é » et « € » compris.
- **Les trois 2022 en 16 bpp** : Notepad est resté vide, parce que le clic, aux 3/4 de la largeur, tombait sur le bureau. Leur fenêtre de Notepad fait 800 pixels de large en haut à gauche, sans doute laissée ainsi par les tests précédents. Le test trouve désormais la zone de texte à l'écran (le premier carré blanc de 120 pixels) avant de cliquer.
- **`TestRDPWindows_Resize` sur 2022 en 32 bpp** a échoué une fois sur ce passage, après avoir réussi au précédent : capacités reçues, aucune mise en page envoyée. L'hypothèse est un canal Display Control fermé par Windows et jamais rouvert, puisque l'envoi refusé pour canal fermé est silencieux. Cause non établie. Le diagnostic compte désormais ces envois retenus.

## 2026-11-13 — ADR-0095 terminé : `SCREEN_RESIZE` allumé par défaut

Décision du propriétaire (« Oui, tu peux continuer »), une fois les cinq cibles Windows suivies dans un vrai navigateur (#157, #158). Au proxy, `SCREEN_RESIZE` vaut `true` sauf si l'on dit `false` (compose : `${SCREEN_RESIZE:-true}`). En RDP, le `HELLO` porte désormais le bit 1 en plus du bit 0 : l'épreuve RDP de bout en bout attend `3`. VNC n'est pas concerné.

## 2026-11-13 — CI Windows : Windows refuse tout juste après CredSSP (intermittent, à étudier)

Quatre fois depuis le 12 novembre (#144 fr-FR, dernier passage de #155, deux passages de #157) : `TestRDPWindows_CredSSP` passe, puis la première connexion d'écran se ferme en 0,1 à 0,2 s, et Windows refuse toutes les suivantes (`target_unreachable`). Ce n'est jamais la même cible. Relancé, le job passe.

**Ce que disent les journaux de Windows** (fr-FR, run 43352131409, à l'heure de Windows) :
- **18:35:11** : la tâche de fin d'installation installe le certificat épinglé et redémarre les services Bureau à distance. C'est avant que le test voie le certificat, donc ce n'est pas elle.
- **18:36:12-13** : une session est fermée puis déconnectée (événements 59, 23, 39, 40 du LocalSessionManager). C'est le moment de l'échec ; la cause reste à trouver.

**Autre incident, même job relancé (fr-FR, tentative 2)** : la session du navigateur sans interface s'est terminée avant sa première image (fin de session par Windows, `session_ended`). Ce n'était pas la demande de déconnexion déposée par l'épreuve de déconnexion : elle a été retirée, et Windows n'a déconnecté qu'une fois, à 03:11:49 UTC, cinq minutes avant. Cause inconnue.

**Hypothèse retenue, corrigée** : la tâche de fin d'installation (`rdp-setup.ps1`) installe le certificat épinglé puis redémarre les services Bureau à distance. Le certificat prend effet avant le redémarrage, si bien que le test, qui attendait ce seul certificat, commençait trop tôt : CredSSP passait en quelques secondes, puis le redémarrage coupait la première connexion d'écran et refusait les suivantes le temps qu'il dure. Les étapes suivantes du même job fonctionnaient, ce qui va dans ce sens. La tâche écrit maintenant `rdp-ready.txt` une fois le redémarrage fini, que la boucle SYSTEM copie sur le partage ; `windowsTarget` attend ce fichier en plus du certificat. Le journal dira si l'écart existe (« the pinned certificate is presented, but … rdp-ready.txt is not there yet »). Ce défaut est antérieur au redimensionnement (ADR-0095).

**Bilan mesuré le 13 novembre 2026** sur tous les jobs Windows non annulés depuis le 11 novembre (255 jobs, journaux lus par l'API) : deux cas distincts, que `target_unreachable` confondait.
- **A, refus à l'ouverture.** `TestRDPWindows_CredSSP` passe, puis la première connexion d'écran se ferme en 0,1 à 3 s, et les suivantes du même test échouent.
  - 4 jobs sur 205 avant #158, 0 sur 50 après.
  - Le mécanisme est observé directement : sur 2 des 50 jobs suivants, le certificat épinglé était présenté alors que `rdp-ready.txt` manquait encore, et le test a attendu (« the pinned certificate is presented, but … rdp-ready.txt is not there yet »).
  - Cause établie, correctif en place. **Clos.**
- **B, cible perdue en cours de job.** Tout se passe bien jusqu'à `TestRDPWindows_Measure`, puis une session ne s'ouvre plus. À partir de là, plus rien jusqu'à la fin du job, cinq minutes et plus : les épreuves suivantes reçoivent `target_unreachable`, les isolements « reading X.224 connection confirm failed ».
  - Les journaux exportés de Windows s'arrêtent au même moment (fr-FR, run 43191279407 : dernier export à 01:37:13, heure de Windows, soit 09:37:13 UTC ; échec à 09:38:07). La console de QEMU ne montre aucun redémarrage : autant de démarrages que dans les jobs verts.
  - Une fois, la session d'avant n'avait déjà plus reçu d'image pendant 50 s : la machine se figeait.
  - 3 jobs sur 40 entre l'arrivée de la mesure en deux sessions (11 novembre, 20:15 UTC) et le 12 novembre, 09:30 UTC ; 0 sur 165 depuis, la mesure ayant tourné dans chacun.
  - Aucun changement du test, de la cible ou de l'image dockur ne l'explique. **Cause non établie ; non reproduit depuis.** S'il revient, il faudra capturer l'écran de la machine (console de QEMU) au moment de la perte.

## 2026-11-13 — CI Windows : les clics dans Notepad évitent le menu Démarrer

Sur Windows Server 2022 en 32 bpp, deux passages ont perdu les touches des épreuves de clavier et de mesure. Les captures du dernier passage (`extended-1b-ctrl-esc.png`, `extended-3-typed.png`) montrent pourquoi :
- Ctrl+Échap ouvre le menu Démarrer, et l'Échap suivant ne l'a pas toujours refermé ;
- le clic qui redonne la main à Notepad visait le centre de l'écran (640, 400), et le menu s'étend jusqu'à x = 648 : le clic tombait dans le menu, et les touches allaient à sa recherche.

Les épreuves cliquent désormais dans Notepad aux trois quarts de la largeur (`notepadPoint`), hors du menu, ce qui le referme. La touche Windows seule n'ouvre toujours pas Démarrer (`extended-1-windows-key.png`, la limite de PR #101 reste).

**Windows Server 2019, navigateur sans interface** (même passage) : la session s'est terminée 5 s après son ouverture, sur un fragment Fast-Path `LAST` sans `FIRST` (`update refused: Fast-Path action 0, 1475 bytes [code 1 frag 1 comp 0 size 1469]`). Revenu au passage suivant, au deuxième redimensionnement (`13978 bytes [code 1 frag 1 comp 0 size 13972]`). Le message décrivait le fragment en cours, pas la règle qui le refusait : un `LAST` peut fermer une reconstitution qui dépasse 64 fragments ou les 256 Kio que ce client annonce. L'assembleur dit désormais quelle règle refuse, et un test le vérifie. Ce n'était pas l'assembleur : la mise à jour se reconstituait, et c'est sa lecture qui refusait. Avec le détail de chaque rectangle, la cause est apparue : Windows Server 2019 envoie des tuiles entières de 64 × 64 aux bords d'un bureau dont la taille n'est pas un multiple de 64 (le rectangle 17 de 512, de 1 088 à 1 151 sur un bureau de 1 102 de large), et le lecteur refusait toute destination qui dépasse le bureau. Il garde désormais la partie visible d'une tuile qui commence sur le bureau et le dépasse de moins de 64 pixels ; au-delà, ou une tuile qui commence hors du bureau, toujours refusé. Test rouge d'abord, 3 mutations tuées, fuzzers des bitmaps (20 s chacun). Au passage suivant, Windows Server 2019, réduit de 1 102 à 970 de large, envoyait encore des tuiles de l'ancienne largeur, entièrement hors du nouveau bureau (la tuile 16 de 428, à 1 024). Une tuile entièrement hors du bureau est désormais passée : son en-tête est vérifié, ses pixels ne sont ni décodés ni dessinés ; une mise à jour bitmap dont rien n'est sur le bureau est passée aussi. Une tuile qui dépasse le bord de 64 pixels ou plus reste refusée. 2 mutations tuées.

**Harnais du navigateur** : sur fr-FR, les trois tailles suivies, puis l'échec au nettoyage du profil de Chrome (« directory not empty ») : ses processus enfants écrivaient encore. Chrome tourne désormais dans son propre groupe de processus, tué en entier, et son profil est retiré sans faire échouer l'épreuve.

## 2026-11-12 — ADR-0095, incrément 5 : le redimensionnement dans un navigateur sans interface (en cours)

Premier passage CI (run 43307816046) : l'étape échouait avant le navigateur. Le flux compile chaque service avec `GOPROXY=off`, et les modules des autres services n'étaient pas dans le cache du job. `make build` les télécharge d'abord, comme dans `integration.yml`.
- Dans le même passage, sur Windows Server 2022 en 16 bpp, Windows a fermé la première connexion d'écran 0,19 s après son ouverture, juste après CredSSP, puis n'en a plus accepté aucune (`target_unreachable`). C'est la deuxième fois en deux passages. Si cela revient, l'étudier à part, en partant des journaux d'événements que la CI exporte.

`TestScreenFlow_RDPResizeInAHeadlessBrowser`, en CI Windows seulement : nouvelle étape « The resize in a headless browser » de `windows-rdp.yml`, qui construit l'Admin UI (Node 24.21.0, comme `frontend.yml`). Chrome est piloté par le protocole DevTools (`test/integration/cdp_test.go`). En local, ni Windows ni Chrome : l'épreuve se saute. Elle n'a pas encore tourné.

## 2026-11-12 — ADR-0095, incrément 4 : l'Admin UI demande la taille de sa fenêtre

La visionneuse lit le bit 1 du `HELLO` et, s'il est posé, envoie `InputResize` : la largeur de sa zone, et la hauteur de la fenêtre moins 112 px (d'abord la hauteur sous la zone : 480 px seulement, corrigé à l'incrément 5). Elle l'envoie une fois au `HELLO`, puis 500 ms après que la fenêtre a cessé de changer de taille, et seulement si la taille change.
- **CI Windows intermittente** (dernier passage de #155, run 43296146528, code identique au passage précédent tout vert) : sur une cible, Windows ne répondait plus après CredSSP (`target_unreachable`) ; sur une autre, la relecture du clavier, les touches étendues et la vidéo ont échoué, le partage fonctionnant. Relancés tels quels, les deux jobs passent. À surveiller : si les épreuves qui passent par Notepad et le partage échouent de nouveau, chercher ce qui prend le focus.
- **Bac à sable** : il n'a pas de cible RDP. La vérification dans un vrai navigateur demande une cible Windows, qui n'existe qu'en CI : c'est l'incrément 5.
- **Choix renversables** : 112 px pour les boutons et la ligne d'état ; 500 ms d'attente ; la taille en pixels CSS, sans le facteur de l'écran (un écran à 200 % aurait un bureau de la moitié de ses pixels physiques, mais un texte à taille de lecture).

## 2026-11-12 — ADR-0095, incrément 3 : le redimensionnement

`InputResize` et le bit 1 du `HELLO` dans le contrat écran ; le relais borne et rythme (un par seconde, le dernier seul attend) ; le contrôle d'affichage dans `pkg/rdp` ; `RDPCodec.Resize` derrière `SCREEN_RESIZE`, éteint par défaut (compose : `SCREEN_RESIZE: ${SCREEN_RESIZE:-false}`).
- **Windows (incrément 2, CI de #154)** : le contrôle d'affichage s'ouvre et sa capacité arrive sur les cinq cibles. Windows propose aussi `Geometry::v08.01` (4 à 5 fois), `Video::Control`, `Video::Data`, `Telemetry`, `Input` et `ECHO`, tous refusés.
- **FreeRDP** n'offre pas de contrôle d'affichage : `SCREEN_RESIZE` allumé, le redimensionnement est ignoré et la session va son chemin.
- **À ne pas allumer encore** : l'Admin UI refuserait un `HELLO` au bit 1 tant que l'incrément 4 n'est pas fait.

## 2026-11-12 — ADR-0095, incrément 2 : les canaux dynamiques

`pkg/rdp/dynamic_channel.go` : la réponse aux capacités (version 2, sans compression), l'ouverture du seul contrôle d'affichage, le refus de tout autre nom par la réponse du protocole, les données bornées, la fermeture. Rien ne l'appelle hors des tests.
- **Contre FreeRDP 3** : FreeRDP propose `AUDIO_INPUT` une fois les capacités échangées ; il est refusé, et la session continue.
- **Windows (incrément 1, CI de #153)** : les cinq cibles envoient sur `drdynvc` 8 ou 9 messages, une demande de capacités puis des créations de canaux, même avant d'avoir reçu la réponse. Leurs noms seront dans le journal de `TestRDPWindows_DynamicChannels`.

## 2026-11-12 — ADR-0095, incrément 1 : le canal statique drdynvc

ADR-0095 accepté (option B, « Go pour le B »). Premier incrément, dans `pkg/rdp` seulement : `MCSClientSettings.DynamicChannels` annonce `drdynvc` dans `CS_NET`, le joint, et lit ce qui y arrive, borné (64 Kio par message, fragments stricts, aucune compression, aucun canal non joint). Rien ne l'allume hors des tests : le proxy négocie comme avant.

- **Contre FreeRDP 3** (`make test-rdp-interop`, `TestRDPInterop_StaticChannel`) : canal joint, 88 mises à jour d'écran en 5 s, et un message de 4 octets sur `drdynvc` : la demande de capacités (Cmd 5).
- **Contre Windows** : `TestRDPWindows_StaticChannel`, en CI seulement.
- `TestRDPWindows_StaticChannel` est placé avant le test de déconnexion, qui ferme la session.

## 2026-11-12 — ADR-0093 : une relecture lit la suite de segments

**Video Recorder.** Une lecture sert, à partir de `first`, la suite de segments stockés sans trou, bornée à 600 images et 4 Mio de données d'images (`MaxReadFrames`, `MaxReadBytes`).
- **Lecture** : `GetSegmentsFrom` (PostgreSQL et mémoire) ; objets récupérés seize à la fois.
- **Vérification** : chaque segment est vérifié ; un seul défaut refuse toute la réponse.
- **Audit** : un seul `recording.read`, émis avant toute récupération, avec la plage dans ses détails. L'émetteur d'audit du Recorder transmet désormais des détails (ADR-0068).
- **Introuvable** : une lecture demandée à une séquence où aucun segment ne commence.

**Prouvé** :
- contrat de plage des dépôts, en mémoire et **sur PostgreSQL réel** ;
- tests du service : suite entière, borne de 600 images y compris avec des segments de plusieurs images, borne de 4 Mio, trou, séquence absente, segment corrompu au milieu, un audit avant toute récupération ;
- test de plage à la Gateway ;
- **14 mutations sur 14 tuées**. Au premier passage, deux tests manquaient (une séquence absente, des segments de plusieurs images) ; ils sont ajoutés ;
- de bout en bout contre FreeRDP, avec le Recorder réel : chaque session se relit en **1 lecture**.

**Mesuré sur le bac à sable** : la session du propriétaire (213 images) se relit en 1 requête, au lieu de 213. Le budget élargi du bac à sable (600, puis 1 200 par minute) est **retiré** : la relecture et le parcours Base44 passent avec les limites par défaut.

## 2026-11-12 — ADR-0092 : les images partielles allumées par défaut

Le propriétaire a vérifié une session en direct dans un vrai navigateur, sur le bac à sable Base44 avec `SCREEN_PARTIAL_FRAMES` allumé (« Vérifié dans le navigateur »). Son rejeu a d'abord été refusé : un 403 (`operator` n'est pas auditeur ; le seed crée désormais `auditor`), puis un 502 (la Gateway n'admettait pas `png-delta-v1`, corrigé), puis un 429 (le budget par adresse du bac à sable, élargi depuis). Ensuite, le propriétaire a vérifié le rejeu dans un navigateur : « Rejeu vérifié ». `TestScreenFlow_RDPFrom…` compose désormais les images partielles, puisqu'elles sont allumées par défaut. `SCREEN_PARTIAL_FRAMES` vaut désormais `true` sauf `false`, dans le proxy et dans le compose. Toute autre valeur arrête le service, comme avant.
## 2026-11-12 — ADR-0092 : la Gateway refusait de servir une image partielle (corrigé)

**Défaut** : le propriétaire, en auditeur, recevait `502 — video recording unavailable` en relisant sa session écran. La Gateway revalide chaque segment que le Recorder lui rend, et n'admettait que le codec `png` : un segment contenant une image partielle était « invalid » (`frame 0 is invalid` dans son journal). L'incrément 3 avait oublié cette couche. L'épreuve de bout en bout relisait par le gRPC du Recorder, sans passer par la Gateway, et ne pouvait pas le voir.

**Correctif** : la Gateway admet `png-delta-v1`, et vérifie de nouveau qu'il s'agit du message `FRAME_DELTA` de sa propre séquence, car le Recorder est une frontière de confiance.

**Prouvé** :
- test rouge d'abord, avec exactement l'erreur vue ; puis servi tel quel, et refusé quand il s'agit d'une autre séquence, d'autre chose qu'un message, ou d'une image clé sous le codec partiel ;
- **3 mutations, 3 tuées**. Au premier passage, une image clé sous le codec partiel survivait : le cas est désormais testé ;
- **sur le bac à sable** (Gateway redémarrée sur ce correctif), l'auditeur relit la session du propriétaire : 63 images, 1 clé et 62 partielles.

**Constat à traiter à part** : le segment 64 a été refusé en 429. La Gateway limite les requêtes par adresse (60 en rafale, puis une par seconde), et le proxy enregistre chaque image comme un segment à elle seule : un rejeu de plus d'une image par seconde finit par s'arrêter. C'est antérieur aux images partielles.
## 2026-11-12 — Bac à sable Base44 : un compte auditeur pour relire les enregistrements

Le propriétaire n'a pas pu relire une session dans l'Admin UI : `403 — access denied: no policy matches this resource for the caller's roles`. Ce n'est pas un défaut. Relire un enregistrement demande `recording:session:read` (ADR-0070), et le seed ne donnait ce droit à personne. `operator` (`platform-admin`, `vault-admin`) n'est pas auditeur.

Le seed crée désormais un compte distinct, `auditor` / `openbastion-demo` (rôle `session-auditor`, par la CLI comme `operator`), et la politique `session-auditor-recordings` (`recording:session:*`, par l'API publique). C'est idempotent : ni le compte ni la politique ne sont réécrits s'ils existent. On garde ainsi la séparation entre qui tient la session et qui la relit. Appliqué au bac à sable par `restart seed` : `user auditor created`, `recording read policy -> HTTP 201`. Par l'API, sur la session écran du propriétaire, `operator` reçoit 403 et `auditor` 200 (segment scellé).

**Budget de requêtes du bac à sable** : en auditeur, la relecture s'arrêtait en 429. Toute l'UI arrive à la Gateway depuis l'adresse du relais Vite, et la limite par adresse (60 en rafale, puis 60 par minute) était partagée entre les connexions, les pages et les segments. Une relecture lit un segment par image. Le compose du bac à sable élargit ce budget (`CLIENT_REQUEST_BURST=600`, `CLIENT_REQUEST_RATE_PER_MINUTE=1200`) ; les limites par utilisateur sur les sessions et les actions ne changent pas, ni les défauts de production. Vérifié : l'auditeur relit les 213 segments de la session du propriétaire, jusqu'au 404 de fin. **Traité depuis** (ADR-0093) : une relecture lit la suite de segments en une requête, et ce budget élargi a été retiré.

## 2026-11-12 — ADR-0092, incrément 6 : les chiffres des images partielles

Le tableau complet est dans ADR-0092, « Résultats ». En résumé : en frappe et quand le pointeur bouge, le volume enregistré baisse de 20 à 300 fois ; l'encodage d'une image passe de 4 à 48 ms à moins de 1 ms ; la latence ne se dégrade nulle part.

**Nouveau** :
- `vnc.Session.ServerBytes` compte les octets de la cible (`countingConn`) ; un test de l'ouverture le vérifie, avec sa contre-épreuve ;
- `TestVNCMeasure` (moteur) mesure une vraie cible VNC dans les deux modes, avec `VNC_MEASURE_ADDR`, `_CA`, `_NAME`, `_PASSWORD` et `_DUMP`. Il a été lancé contre le TigerVNC du bac à sable, à son adresse sur le réseau Docker.

**Constat** : la première mesure en images partielles semblait figée : aucun octet de la cible pendant 50 s. La cause n'est pas le proxy. Sans gestionnaire de fenêtres, le clavier va à la fenêtre sous le pointeur, et le serveur X garde la position du pointeur d'une session à l'autre ; la session précédente l'avait laissé hors de xterm. Le banc place désormais le pointeur sur xterm avant de taper, comme le faisait déjà la mesure FreeRDP.

**Test Base44 rendu robuste** : il échouait après la mesure VNC. D'abord, le serveur X garde la position du pointeur d'une session à l'autre, et la mesure l'avait laissé hors de xterm. Ensuite, le terminal avait défilé : le texte de `cat` s'écrit en bas, et non plus en haut. Le test place donc le pointeur sur xterm, après la première image (le relais vérifie les coordonnées contre sa taille), et compare toute la fenêtre de xterm hors du carré du pointeur. Il passe avec `SCREEN_PARTIAL_FRAMES` allumé.

**Décision du propriétaire** (« Après un vrai navigateur ») : `SCREEN_PARTIAL_FRAMES` reste éteint par défaut, jusqu'à la vérification d'une session en direct et d'un rejeu dans un vrai navigateur. Une PR en brouillon l'allume.

## 2026-11-12 — ADR-0092, incrément 5 : VNC envoie des images partielles

`pkg/vnc` passe par le même `screenstream.FrameEncoder` que RDP (`Config.PartialFrames`, `VNCCodec.PartialFrames`, `SCREEN_PARTIAL_FRAMES` désormais pour RDP et VNC).
- **Image inchangée** : pas d'image.
- **Image clé** : à la demande du relais (`RequestKeyFrame`), servie par la boucle qui sert déjà le pointeur, même sur un écran immobile et sans forme de curseur. Une nouvelle taille du bureau donne aussi une image clé.
- **Enveloppe du moteur** : elle transmet la demande (`vncScreenSession.RequestKeyFrame`).

**Prouvé** :
- 4 tests VNC : seul ce qui change voyage, une copie à l'identique ne fait pas d'image, le pointeur donne ses tuiles, l'image clé demandée égale l'écran composé, une nouvelle taille donne une image clé, et `Open` n'active tout cela que sur demande. S'y ajoutent un test de l'enveloppe, sous `-race` ;
- **9 mutations, 9 tuées**. Au premier passage, deux avaient survécu : une demande d'image clé sans forme de curseur, et la ligne d'`Open` que mes tests contournaient. Les tests les couvrent désormais ;
- **contre le TigerVNC du bac à sable Base44** : `TestBase44Preview` passe en images entières puis avec `SCREEN_PARTIAL_FRAMES=true`, posé le temps du test dans le compose du bac à sable puis retiré à l'identique. Le test compose désormais lui-même les images partielles, à partir du format du fil, indépendamment de `pkg/screenstream`.

**Constat** : en images partielles, le parcours s'est d'abord bloqué. xterm cache le pointeur pendant la frappe (forme vide), et TigerVNC n'en renvoie la forme qu'au mouvement suivant : le premier déplacement ne change pas l'écran, et à juste titre aucune image ne part. En images entières, une image identique partait. Le test déplace désormais le pointeur en trois pas.

**Non vérifié** : l'Admin UI dans un vrai navigateur, en direct et en rejeu ; aucun outil de navigateur dans cet environnement. Les chiffres VNC en images partielles ne sont pas mesurés (incrément 6).

## 2026-11-12 — ADR-0092, incrément 4 : l'Admin UI affiche et rejoue les images partielles

- **Décodage** (`protocol.ts`) : `FRAME_DELTA`, avec les bornes de `pkg/screenstream` (1 à 64 rectangles, chacun non vide, dans l'image, un PNG ; rien de reste, aucune longueur au-delà).
- **En direct** (`ScreenViewer`) : une chaîne de promesses peint les images strictement dans l'ordre. Ce qui précède la dernière image clé reçue n'est même pas décodé : elle remplace tout. Une image partielle doit suivre l'image reçue juste avant elle et avoir la taille de l'écran, et chaque rectangle doit être un PNG de sa taille ; sinon la session se ferme. Chaque rectangle remplace ses pixels (`clearRect` puis `drawImage`), sans mélange. Les images clés peuvent arriver après un trou (le relais remplace ce qu'une page lente n'a pas pris), jamais une image partielle.
- **En rejeu** (`VideoReplay`) : les segments portent les deux codecs. Une image partielle doit être celle de sa propre séquence. L'image suivante, si elle est partielle, est posée sur celle du canvas ; toute autre position est recomposée depuis l'image clé qui la précède, dont la taille (IHDR du PNG) doit être celle de l'image partielle.
- **Runtime** : `SCREEN_PARTIAL_FRAMES` (`true`/`false`, éteint par défaut, toute autre valeur arrête le service) allume les images partielles pour RDP. Le compose suit, et l'OpenAPI admet le codec `png-delta-v1`.

**Prouvé** :
- Vitest : 112 tests (décodage et refus, peinture en ordre malgré un décodage lent, reprise à une image clé après un trou, refus en direct et en rejeu, pas à pas sans recomposition, sauts en avant et en arrière, changement d'image clé) ; `tsc` et `vite build` passent ;
- **14 mutations, 14 tuées**. Au premier passage, un codec inconnu portant un vrai PNG survivait : un test le couvre désormais.

**Non vérifié** : le direct et le rejeu dans un vrai navigateur. La composition repose sur `clearRect` puis `drawImage`, éprouvée en Go (`Composer`) mais pas sur un canvas réel. Le bac à sable Base44 n'a que VNC, qui reste en images entières (incrément 5).

## 2026-11-12 — ADR-0092, incrément 3 : le Video Recorder et le relais acceptent les images partielles

**Le Video Recorder :**
- **Transport** : une image partielle voyage dans `frame_data` sous la forme de son message `FRAME_DELTA`, avec le codec `png-delta-v1` (le schéma Protobuf ne change pas).
- **Validation** avant d'acquitter : message lisible, séquence et horodatage de l'image, chaque rectangle un PNG de sa taille. `RecordingWriter.followScreen` refuse en outre une image partielle sans image clé de même taille avant elle, d'un segment à l'autre.
- **Format** : un segment qui contient une image partielle est scellé au format 2 (données associées) ; un segment d'images clés reste au format 1, octet pour octet. `openSegment` n'accepte un segment que sous le format que ses images demandent : ni un segment 2 qui se ferait passer pour un 1, ni l'inverse.

**Le relais et le client gRPC :**
- **Relais** (`proxycore`) : une image partielle n'est acceptée qu'après une image clé et à sa taille, et le Recorder reçoit sa propre copie des rectangles.
- **Client** du proxy : un `FRAME_DELTA` part sous `png-delta-v1`.

**L'opérateur en retard** (complément à ADR-0092) : le relais remplaçait l'image en attente par la plus récente. Il ne le peut plus pour une image partielle. L'affichage la met en file (32 images ou 4 Mio au plus). Au-delà, il demande une image clé (`proxycore.KeyFrameRequester`, que RDP produit même sur un écran immobile) et n'envoie plus rien jusqu'à elle.

**Prouvé** :
- **de bout en bout contre FreeRDP 3**, avec le vrai proxy, le vrai Video Recorder et PostgreSQL : en images partielles, 2 images clés (dont celle du passage en 1024 × 768) et 3 images partielles. Chaque image montrée est relue octet pour octet sous son codec, et l'écran recomposé par l'auditeur à partir de l'enregistrement est celui de l'opérateur. La même épreuve en images entières passe toujours ;
- unitaires : Recorder (aller-retour, refus, formats 1 et 2 dans les quatre sens), relais (copie des rectangles, refus), client gRPC (codec, octets), affichage (file, borne en nombre et en octets, demande unique, rien après le débordement, reprise), demande d'image clé côté RDP ;
- **20 mutations : 18 tuées, 2 équivalentes**. Les deux équivalentes : une image partielle de taille non nulle est déjà refusée devant un écran de taille 0, au relais comme au Recorder. Au premier passage, deux tests manquaient dans l'affichage ; ils sont ajoutés.

**Pas encore** : l'Admin UI ne sait ni afficher en direct ni rejouer une image partielle (incrément 4), et `SCREEN_PARTIAL_FRAMES` n'est donc pas offert par le runtime. VNC reste en images entières (incrément 5).

## 2026-11-12 — ADR-0092, incrément 2 : RDP envoie des images partielles

`screenstream.FrameEncoder` produit les images d'ADR-0092. Il compare l'image à montrer à la précédente, par tuiles de 32 pixels. Les tuiles changées d'une rangée forment des segments, et un segment se fond avec celui du dessus quand il couvre les mêmes colonnes.
- **Image clé** : à la première image, à chaque changement de taille, toutes les 10 s ou 300 images, et à la place d'une image partielle qui aurait plus de 64 rectangles, couvrirait plus de la moitié de l'écran ou dépasserait 4 Mio.
- **Image inchangée** : pas d'image (`ErrUnchanged`). En images entières, le proxy envoyait des images identiques, par exemple pour un pointeur caché qui bouge.
- **Câblage RDP** : `RDPFramebuffer.EnablePartialFrames` et `ForceKeyFrame` (à la réactivation), `RDPCodec.PartialFrames` dans le moteur. Le runtime ne l'offre pas encore : le Video Recorder refuserait ces images, ce sera l'incrément 3.

**Prouvé** :
- `pkg/screenstream` : 200 étapes de changements aléatoires (tailles non multiples de 32), où chaque image encodée puis décodée et composée redonne l'image, octet pour octet. S'y ajoutent chaque règle d'image clé, l'image inchangée, le pointeur et la réactivation ;
- moteur : un pixel donne une tuile, le pointeur donne ses tuiles (la zone quittée est repeinte), une réactivation donne une image clé, et l'écran composé égale une image clé du même moment ;
- **18 mutations : 17 tuées**. La survivante est quasi équivalente : après une image inchangée, `dirty` resté vrai ne cause qu'une tentative de plus, elle-même inchangée.

**Mesuré contre FreeRDP 3** (local, 1280 × 800, xterm) :

| Scène | Images entières | Images partielles |
|---|---|---|
| Frappe, enregistré | 297 Kio/s, 19,7 Ko par image | **4,1 Kio/s**, 247 octets par image |
| Défilement, enregistré | 109 Kio/s | **11,5 Kio/s** (une image clé) |
| Encodage par image | 12 ms | **0,2 ms** |
| Latence touche → image, médiane | 97 ms | 59 ms |

La scène du pointeur ne mesure rien chez FreeRDP : xterm cache le pointeur pendant la frappe, et la cible l'annonce caché (forme, puis « caché »). Les images partielles le reconnaissent et n'envoient rien ; les images entières envoyaient 18 images identiques. Windows mesurera le pointeur : la CI de la PR fait tourner la mesure Windows dans les deux modes.

## 2026-11-11 — ADR-0092, incrément 1 : le format des images partielles

`pkg/screenstream` connaît `FRAME_DELTA` (type 4). Le message porte la séquence et la taille de l'image, comme un `FRAME`, puis 1 à 64 rectangles, chacun avec `x`, `y`, largeur, hauteur, longueur du PNG et le PNG lui-même.
- **Bornes** (ADR-0092 §2) : chaque rectangle est non vide, contenu dans l'image et porte un PNG ; le tout tient en 4 Mio (`ErrFrameTooLarge`). Rien ne reste après le dernier rectangle, et aucune longueur ne dépasse le message. Un `FRAME` qui porterait des rectangles est refusé.
- **Composition de référence** (`Composer`) : une image clé remplace l'écran ; une image partielle remplace les pixels de ses rectangles, sans mélange, sur l'image de séquence précédente et sur nulle autre.
- **Refus** : une image partielle sans image clé avant elle (`ErrNoKeyFrame`), un trou de séquence (`ErrSequenceGap`), une autre taille d'écran, un PNG d'une autre taille que son rectangle, un PNG illisible. Tous rendent le compositeur inutilisable jusqu'à l'image clé suivante.

**Prouvé** :
- l'écran recomposé à partir d'une image clé et de deux images partielles est, octet pour octet, celui d'une image clé du même moment ;
- aller-retour du codec, chaque borne à l'encodage et au décodage, refus du compositeur, remplacement sans mélange ;
- fuzzers `FuzzDecode` (graine `FRAME_DELTA`) et `FuzzComposer`, 20 s chacun ;
- **18 mutations : 17 tuées, une équivalente** (le décompte nul au décodage est déjà refusé par la validation commune). Au premier passage, le remplacement « sans mélange » survivait, parce que toutes les couleurs du test étaient opaques : un test l'éprouve désormais avec un pixel transparent.

**Pas encore** : aucun codec n'émet d'images partielles. Le relais, le Video Recorder et l'Admin UI ne les connaissent pas, et l'Admin UI refuse le type 4. Ce sont les incréments 2 à 4, derrière `SCREEN_PARTIAL_FRAMES`, qui restera éteint jusque-là.

## 2026-11-11 — ADR-0090, lot A : les premiers chiffres RDP

Le banc de la PR #130 a tourné sur les cinq cibles Windows de la CI (run 43068035637) et contre FreeRDP en local. Le tableau et les conclusions sont dans ADR-0090, « Résultats du lot A » ; les fichiers `measure.json` sont dans l'artefact de chaque cible.

**En bref** :
- Windows n'envoie **rien** au repos, et 11 à 80 Kio/s en frappe. Le serveur FreeRDP, lui, repeint en continu (2,2 Mio/s), et le proxy écarte ces repeints identiques.
- Le volume **enregistré** domine : une image PNG entière par changement, de 30 à 202 Ko selon le fond d'écran. Cela donne 420 à 2 370 Kio/s en frappe, et 500 à 2 650 Kio/s quand seul le pointeur bouge, alors que la cible n'envoie alors rien.
- L'encodage coûte 9 à 27 ms par image (39 ms au pire).
- Latence touche → image : médiane 37 à 84 ms.
- Pic du tas : 6 à 20 Mio.

**Conclusion** : les lots B et C ne sont pas justifiés par la mesure, et ADR-0089 tient. Le levier est le format d'enregistrement (des images partielles), qui demande sa propre décision.

**Limites du banc** :
- le pic du tas est celui de tout le processus de test ;
- la latence est mesurée sur le même hôte ;
- la scène « texte dense » est une fenêtre du Bloc-notes repeinte (Ctrl+Début), non une page de texte plein écran ;
- non mesurés : l'acquittement du Video Recorder, une vidéo, plusieurs sessions simultanées.

## 2026-11-11 — ADR-0091, incrément 3 : le pointeur VNC dessiné dans l'image

Avec l'encodage `Cursor`, la cible VNC laisse son pointeur hors de son tampon d'image et en envoie la forme. Le proxy la jetait ; il la dessine désormais, derrière le même `SCREEN_DRAW_POINTER`.
- **Décodage** (`pkg/vnc/pointer.go`) : 32 bpp au format de la session, masque d'un bit, ligne par ligne, bit de poids fort d'abord. La borne est de 128 × 128 pixels, point chaud compris (RFB n'en fixe pas, les thèmes X vont au-delà de 32). Une forme vide cache le pointeur ; une forme hors borne ferme la session.
- **Dessin** : sur une copie du tampon, à la position de l'opérateur, et seulement quand une forme a été reçue. Sinon, la cible dessine son pointeur elle-même, et il n'en faut pas deux.
- **Déplacements** : la cible ne répond pas à un simple déplacement. `pointerLoop` fait une image de chaque déplacement, à la cadence. Un verrou (`frameMu`) ordonne ses images et celles du lecteur sur un seul tampon et une seule séquence. Le lecteur attend la fin de la boucle avant de fermer le canal des images.
- La session le dit (`PointerDrawn`) : le `HELLO` VNC porte désormais le drapeau à 1, et l'Admin UI cache la flèche du navigateur.

**Prouvé** :
- 7 tests et un fuzzer (`FuzzReadCursor`, 20 s), sous `-race` ;
- **16 mutations, 16 tuées**. Au premier passage, 2 ont survécu (un pixel transparent sur un fond noir, le découpage au bord droit) ; le test a été renforcé ;
- parcours VNC et RDP sur processus réels (base PostgreSQL jetable) : drapeau à 1 dans les deux ;
- **contre TigerVNC réel** (le `vnc-target` du bac à sable Base44, sondé depuis l'hôte avec `pkg/vnc`) : TigerVNC envoie le curseur texte de xterm (9 × 16, point chaud 4,8), dessiné à la position de l'opérateur et jugé sur PNG.

**Vérifié ensuite (PR suivante)** : le parcours complet Base44 (`TestBase44Preview`). Le bac à sable était en panne : le job PKI, sans réseau par construction, ne trouvait pas `golang.org/x/net v0.62.0` dans une image construite avant cette montée de version ; sans PKI, SeaweedFS ne démarrait pas, et le Video Recorder redémarrait en boucle. `up -d --build` l'a réparé (consigné dans `local.yaml`). Le test étendu au pointeur avait lui-même un défaut : une lecture WebSocket bornée par un délai **ferme** la connexion (`coder/websocket`). La ligne de base est désormais la dernière image lue. Résultats : SSH et écran passent ; le `HELLO` VNC porte le drapeau ; l'image change sous le pointeur, où l'on voit sur PNG le curseur de xterm, à travers la Gateway, le relais et l'enregistrement. **Contre-épreuve** : `SCREEN_DRAW_POINTER=false` dans le compose du bac à sable, le test échoue (`helloFlags:0`) ; le compose a ensuite été rétabli à l'octet près.

**Choix renversables** : la borne 128 ; rien dessiné tant que la cible n'a pas envoyé de forme ; une image par déplacement, à la cadence.

## 2026-11-11 — ADR-0091, incrément 4 : l'Admin UI ne montre plus deux pointeurs

Le propriétaire a choisi un **drapeau dans `HELLO`** (plutôt qu'un réticule local, ou `cursor: none` pour tout RDP). Le bit 0 de l'octet qui suit le protocole, jusque-là réservé à zéro, dit que le pointeur est dans les images (`screenstream.HelloPointerDrawn`). Les autres bits restent réservés : posés, ils font refuser le message, côté Go comme côté UI.
- Une session qui dessine le pointeur le dit (`proxycore.PointerDrawer`), et `ServeScreen` le reporte dans le `HELLO`. L'adaptateur RDP le dit quand `DrawPointer` est vrai ; VNC ne dit rien, donc 0.
- L'Admin UI lit le drapeau et met alors la classe `pointer-drawn` sur le canvas (`cursor: none`). Sans le drapeau, la flèche du navigateur reste.
- ADR-0071 §6 (contrat) et ADR-0091 §5 amendés.

**Prouvé** :
- Go : aller-retour du codec et bits réservés refusés, `HELLO` du relais (dessiné, non dessiné, session muette), adaptateur RDP ;
- UI : décodage, bits réservés refusés, classe posée seulement avec le drapeau ;
- **9 mutations, 9 tuées**. La règle CSS ne s'éprouve pas sous jsdom : c'est la classe qui est testée ;
- processus réels : le parcours RDP par l'API publique reçoit le drapeau à 1, le parcours VNC à 0 (base PostgreSQL jetable en local, deux tests verts).

**Limite** : un décodeur antérieur refuse un `HELLO` qui porte le drapeau. L'UI et le proxy sont livrés ensemble ; un client tiers devra suivre.

**Corrigé au passage (défaut de l'incrément 1)** : la CI de la PR #124 a refusé une forme du serveur shadow de FreeRDP, et la description du refus l'a dite entière : `xorBpp 24, cache 0, hot spot 0,2, 1x2`, avec un octet de padding. Le point chaud était hors de la forme, ce que MS-RDPBCGR n'interdit pas. Il est désormais borné par la taille maximale d'une forme (< 32), plus par la forme elle-même ; le dessin découpe ce qui sort du bureau. Cette forme n'arrive pas à chaque session : c'est vraisemblablement la cause de l'échec du parcours RDP par l'API publique, vu une fois sur la PR #123 et passé à la relance. Test et 3 mutations tuées, dont le retour à l'ancienne règle.

## 2026-11-11 — ADR-0091, incrément 2 : le pointeur RDP dessiné dans l'image

Le pointeur est branché de bout en bout, derrière `SCREEN_DRAW_POINTER` (allumé par défaut ; `false` rend le comportement antérieur, toute autre valeur arrête le service) :
- **`pkg/rdp`** : `MCSClientSettings.PointerShapes` annonce un cache de 25 formes, couleur et nouvelles, dans le Pointer Capability Set. `ReadBitmapUpdate` rend alors les mises à jour de pointeur (`RDPBitmapUpdate.Pointer`, sans rectangle), en Fast-Path comme en slow-path, et dit qu'une réactivation a eu lieu (`Reactivated`). Éteint, rien ne change : pas de cache, mises à jour ignorées. Une mise à jour hors profil est refusée (`ErrRDPPointer`, avec la description du paquet).
- **`FrameWithPointer`** dessine le pointeur sur une copie du bureau, encode cette copie, puis la jette.
- **Moteur** : `RDPCodec.DrawPointer`. Les mises à jour de la cible sont appliquées au fil de la lecture, et le déplacement de l'opérateur (`Input`) place le pointeur. Chaque changement passe par la cadence : une image par intervalle au plus, la dernière position. Un clic sur place ne fait pas d'image. Une réactivation vide le cache, et une mise à jour de pointeur que le client n'a pas demandée ferme le flux.

**Prouvé** :
- unitaires : 3 tests `pkg/rdp` sur TLS réel (Fast-Path et slow-path dans l'ordre, refus selon le réglage, capacité), le dessin sur copie, et 5 tests moteur (pointeur de l'opérateur, pointeur de la cible et son cache, refus, réglage éteint, cadence), sous `-race` ;
- **20 mutations : 19 tuées, une ne peut l'être que contre une cible réelle** (le réglage non transmis à la session). Le test Windows exige donc des mises à jour de pointeur de la cible ;
- **contre FreeRDP 3** (`TestRDPInterop_Pointer`, local) : la session vit et le pointeur est dans l'image (69 pixels changés sous lui). Le serveur de test n'envoie **aucune** mise à jour de pointeur, c'est donc la flèche du proxy qui est dessinée, jugée sur PNG ;
- contre Windows (CI de la PR #123, premier passage) : sur Windows Server 2022 en 16 et 32 bpp, **9 à 12 mises à jour de pointeur**, toutes des formes de Windows, toutes acceptées, et le pointeur est dans l'image. **Windows Server 2019 a fermé la session** sur une forme « nouvelle » de 272 octets : un pointeur monochrome 32 × 32 à 1 bpp, que l'ADR ne prévoyait pas. Le 1 bpp est désormais décodé : blanc ou noir, inversant ou clair selon AND, masques lus de haut en bas comme FreeRDP le fait contre Windows. Test et 4 mutations sur 4 tuées. L'orientation reste à juger sur la PNG de la CI suivante ;
- l'enregistrement RDP de bout en bout contre FreeRDP sur Xvnc (CI PostgreSQL) a aussi fermé la session sur une forme « nouvelle » de 29 octets, que la sonde locale n'a pas reproduite. Les refus disent désormais l'en-tête de la forme (profondeur, taille, point chaud, longueurs), jamais un pixel (`describeRDPPointerHeader`). `TestRDPInterop_Pointer` tourne désormais sur Xvnc.

**Limites** : l'Admin UI montre encore la flèche du navigateur en plus de celle de l'image (incrément 4) ; VNC sans pointeur (incrément 3) ; chaque mise à jour de pointeur de la cible fait une image, même invisible (une forme non placée) ; le volume enregistré n'a pas été mesuré (lot A d'ADR-0090).

**Choix renversables** : allumé par défaut (ADR-0091) ; une image pour chaque mise à jour de pointeur ; la position de l'opérateur prime jusqu'à la prochaine position de la cible, et inversement.

## 2026-11-11 — ADR-0091, incrément 1 : les formes du pointeur RDP, décodées et bornées

`pkg/rdp/pointer.go` décode les mises à jour de pointeur :
- Fast-Path : codes 5 (caché), 6 (défaut), 8 (position), 9 (couleur), 10 (en cache) et 11 (nouveau) ;
- slow-path : PDU 0x1b, avec ses messages système, position, couleur, en cache et nouveau.

Il les suit dans `RDPPointer`, avec un cache de 25 formes, puis les dessine sur une **copie** du bureau (`DrawOn`), jamais dans le framebuffer.

- **Formes** : 24 et 32 bpp, au plus 32 × 32 pixels (la borne de MS-RDPBCGR sans `LARGE_POINTER_FLAG`). Les masques sont lus de bas en haut, chaque ligne paddée à deux octets, avec des longueurs exactement celles que la taille impose, et un octet de padding final au plus.
- **Rendu** : là où AND est à 0, la couleur XOR est opaque. Là où AND est à 1, le bureau est combiné par un ou exclusif avec la couleur XOR : le blanc inverse, le noir laisse transparaître. En 32 bpp, l'alpha est appliqué ; une forme dont l'alpha est nul partout est lue comme une forme 24 bpp.
- **Refus** : tout le reste ferme la session (`ErrRDPPointer`, qui est un `ErrMCSConnection`). Cela couvre une autre profondeur, une forme trop grande, un point chaud hors de la forme, un index hors du cache et une entrée de cache jamais remplie.
- **Défaut** : `SYSPTR_DEFAULT` ne transporte pas de forme ; le proxy dessine sa propre flèche, noire bordée de blanc. Rien n'est dessiné tant qu'aucune position n'est connue. Une réactivation (`Reset`) vide le cache et garde la position.

**Corrigé dans l'ADR-0091** : il annonçait « 96 × 96 sans annonce de grands pointeurs ». MS-RDPBCGR 2.2.9.1.1.4.4 dit 32 × 32 sans `LARGE_POINTER_FLAG`.

**Prouvé** :
- 7 tests et un fuzzer, `FuzzParseRDPPointer` : 30 s, sans échec ;
- **24 mutations, 24 tuées**. Au premier passage, 6 ont survécu et ont mis au jour 6 tests manquants, ajoutés depuis : des longueurs qui se compensent, une forme 16 bpp bien formée, une hauteur sans largeur, un pixel inversant dans une forme avec alpha, le pointeur dessiné avant toute position, et le masquage seul ;
- toute la suite de `pkg/rdp`, et `-race` sur ces tests.

**Non branché** : le Pointer Capability Set annonce toujours un cache de taille 0, `ReadBitmapUpdate` ignore encore ces mises à jour, et `Frame` ne dessine pas de pointeur. Le branchement fait l'objet de l'incrément 2 : capacité à 25, mises à jour suivies, position de l'opérateur, `SCREEN_DRAW_POINTER`. Il sera éprouvé contre FreeRDP et Windows.

**Non vérifié** : les formes de Windows. On ne sait pas encore si le 32 bpp y est prémultiplié, ni si des formes 1 bpp y arrivent ; une forme refusée fermerait la session, et c'est l'incrément 2 qui le dira.

**Choix renversables** : 24 et 32 bpp seulement ; l'alpha lu comme non prémultiplié ; la forme vide 0 × 0 acceptée ; le dessin de la flèche par défaut.

## 2026-11-11 — Go 1.27.4 : GO-2026-6859 (`net/http`)

Le 11 novembre 2026, `make vuln` (Security, PR #120) échoue : GO-2026-6859, trouvée dans `net/http@go1.27.3`, corrigée en 1.27.4, appelée par la CLI (`openbastion.userCreate`). La chaîne passe en 1.27.4 partout où 1.27.3 était épinglée : `GO_VERSION` des workflows, l'action `setup-go`, et les images `golang:1.27.4-alpine` de `deploy/docker-compose` et `deploy/base44`, épinglées au digest Docker Hub du 10 novembre (`sha256:0a5f7fe7…`). Les chaînes `go1.27.3` des tests de `buildinfo` et `command` sont des données d'exemple, laissées telles quelles. **Preuve** : le scan rouge sous 1.27.3 (run 42980977310), puis vert sous 1.27.4 dans la CI de cette PR. **Non vérifié en local** : `govulncheck` y est tué par l'environnement (voir plus haut).

## 2026-11-11 — ADR-0071 : les touches étendues contre Windows

`TestRDPWindows_ExtendedKeys`, aux cinq cibles :
- les touches étendues arrivent : « / » du pavé, et AltGr+0 et AltGr+E en AZERTY (`/@€`) ;
- le bouton Ctrl+Alt+Suppr affiche l'écran de sécurité ;
- **la touche Windows seule n'ouvre pas le menu Démarrer**, alors que Ctrl+Échap l'ouvre. La cause n'est pas établie ; c'est une limite, et Ctrl+Échap en est l'équivalent.

**Corrigé** : l'export de la cible prend le `kbd.txt` le plus récent, hors du partage.

**Vu une fois de plus** : sur la cible console, après le logoff, Windows a cessé de répondre (X.224), et l'enregistrement et les isolements sont tombés. La même cible était passée à la PR #101.

## 2026-11-09 — ADR-0071 §3 : une fin de session par la cible se dit `session_ended`

Écart de la relecture d'ADR-0071 : le Disconnect Provider Ultimatum était refusé, et l'opérateur lisait `target_unreachable` quand Windows fermait la session. Il donne désormais `rdp.ErrSessionEnded`, puis `END session_ended`. Une connexion qui ne fait que se fermer reste un échec : `crypto/tls` ne distingue pas un `close_notify` d'une cible morte.

**Prouvé** :
- tests rouges d'abord ;
- contre-épreuve contre FreeRDP tué en pleine session ;
- contre Windows, aux quatre cibles : la session fermée par Windows (demande sur le partage, boucle SYSTEM) finit le flux sans erreur.

**Mesuré** : la touche Windows n'atteint pas l'interface de Windows. Win+R a écrit « r » dans le Bloc-notes. Les touches étendues restent à éprouver.
## 2026-11-09 — ADR-0071 §8 : la cadence des images RDP

Écart n°3 de la relecture d'ADR-0071 : RDP faisait une image (PNG, enregistrement, acquittement) de chaque mise à jour qui changeait l'écran. Désormais l'adaptateur applique chaque mise à jour au framebuffer (`Draw`) et n'émet qu'une image par `SCREEN_FRAME_INTERVAL_MS` au plus (`Frame`), celle de l'écran le plus récent. La première part sans délai, celle en attente à l'échéance, la dernière avant la fin.

**Prouvé** : 40 mises à jour dans un intervalle donnent 2 images (la première et la plus récente) ; une image en attente part à l'échéance ; `Draw` puis `Frame` équivaut à `Apply` ; 4 mutations tuées sur 4. Interopérabilité FreeRDP, enregistrement et route publique verts.

**Choix renversable** : le même intervalle que VNC (50 ms par défaut).

## 2026-11-09 — ADR-0071 : le bouton Ctrl+Alt+Suppr

Écart de la relecture d'ADR-0071 : le bouton promis pour RDP n'existait pas. Le lecteur l'offre désormais pendant une session RDP. Il envoie Ctrl, Alt, Suppr enfoncés puis relâchés, en scancodes ; VNC n'en a pas.

**Prouvé** : 2 tests Vitest (91 → 93), 2 mutations tuées sur 3. La garde interne survit, le bouton étant déjà caché pour VNC.

## 2026-11-09 — ADR-0071, incrément 4 : les fuzzers en CI

Écart de la relecture d'ADR-0071 : 22 fuzzers dans `pkg/rdp`, aucun dans `pkg/vnc` ni `pkg/screenstream`, et aucun lancé par le CI.

**Ajouté** :
- quatre fuzzers : `ServerInit` et messages serveur VNC, décodage du flux écran et de l'entrée, avec aller-retour ;
- `make fuzz` ;
- `fuzz.yml` : 30 s par cible, un job par paquet, à chaque PR qui touche ces paquets et le mardi, entrée fautive en artefact.

**Prouvé** : chaque nouveau fuzzer tient 20 s sans échec. Une borne retirée de `readServerInit` est trouvée en 0,18 s, et son entrée est gardée comme graine.

**Limite** : VeNCrypt et l'authentification VNC n'ont pas de fuzzer propre.

## 2026-11-09 — ADR-0071 §8 : le break-glass d'un écran est refusé dès sa création

Écart d'ADR-0071 trouvé en relisant l'ADR : le Broker créait une demande break-glass `rdp` ou `vnc`, la mettait en approbation, et elle échouait au `connect` (le proxy refuse `break_glass`). Elle est désormais refusée dès sa création, avant toute autorisation : enregistrée `denied`, auditée (`session.breakglass_requested`, échec), `409` (`ErrBreakGlassNotForScreens`). SSH garde son break-glass ; le refus du proxy reste, en seconde défense.

**Prouvé** : test rouge d'abord, test HTTP du `409`, 4 mutations tuées sur 4.

**Écarts restants d'ADR-0071** :
- une fin de session par la cible donne `target_unreachable` au lieu de `session_ended` ;
- RDP n'a pas de cadence d'images ;
- ni bouton Ctrl+Alt+Suppr, ni pointeur ;
- `SCREEN_MAX_PIXELS` et `SCREEN_ATTACH_TTL_SECONDS` ne sont pas des réglages ;
- les fuzzers ne tournent pas en CI ;
- la matrice n'a ni Windows 2019 ni RealVNC, et rien n'est mesuré.

## 2026-11-09 — ADR-0089 (accepté) : le texte RDP reste rendu par bitmaps

Dernier critère de sortie d'ADR-0071 : « texte lisible (glyphes) ». Le client n'annonce ni ordre ni cache de glyphes. Windows et FreeRDP envoient donc le texte déjà rendu, en bitmaps, lisible à l'œil sur les captures Windows en 16 et 32 bpp.

L'opérateur et l'enregistrement reçoivent des PNG complets : des glyphes n'économiseraient que du débit entre la cible et le proxy, jamais mesuré comme un problème, au prix du plus gros parseur restant. ADR-0089 propose de garder les bitmaps et de réécrire le critère en « texte lisible ».

**Accepté** le 9 novembre 2026 (« Garder les bitmaps »). Les critères de sortie de l'incrément 3 d'ADR-0071 sont tous tenus ; restent la réactivation jamais rencontrée chez Windows et l'incrément 4 (durcissement et preuves).

**Ajouté** : `TestTextOrdersAreRefused`. GlyphIndex, FastIndex, FastGlyph et Cache Glyph sont refusés par l'analyseur d'ordres et dans une session, qui n'annonce aucun ordre. Mutations :
- la garde de session, retirée, est attrapée ;
- la vérification des drapeaux de l'analyseur, retirée, survit, parce qu'une vérification plus loin refuse aussi l'ordre : deux couches se couvrent.

## 2026-11-09 — ADR-0071 : QWERTY et AZERTY vérifiés contre Windows

Incrément 77, critère de sortie « clavier AZERTY et QWERTY vérifiés ». Une quatrième cible Windows a la disposition fr-FR (`prepare.sh … KEYBOARD`, `KEYBOARD` de dockur, `Set-WinUserLanguageList`).

`TestRDPWindows_KeyboardLayout` tape par le codec, en scancodes comme l'opérateur, des touches dont le caractère diffère entre les deux dispositions. Le Bloc-notes enregistre le texte, que le partage rapporte au runner, et le test le compare.

**Mesuré** : `qwaz;m,1!` sur les trois cibles en-US, `azqwm,;&1` sur la cible fr-FR. Les mêmes touches donnent deux textes : la disposition de la cible s'applique (`keyboardLayout` 0, celle de l'utilisateur).

**Premier passage rouge** : texte juste à l'écran, mais le Bloc-notes n'enregistre pas dans `Documents` (`Desktop\Shared`, `System32`). L'export cherche désormais le fichier.

**Limites** : deux dispositions ; ni touches mortes ni AltGr.

**Reste** des critères de sortie : le texte par le cache de glyphes.

**Choix renversables** : fr-FR comme seconde disposition ; une quatrième VM Windows par passage.

## 2026-11-09 — ADR-0071 : une image trop grande pour l'enregistrement est une perte d'enregistrement

Incrément 76, critère de sortie « `session.recording_lost` sur image > 4 Mio ». Une image dont le PNG dépasse 4 Mio n'est toujours pas dessinée. Le moteur RDP comme VNC renvoie désormais `screenstream.ErrFrameTooLarge`, que `proxycore` traduit en `ErrRecordingLost` :
- l'opérateur reçoit `END recording_lost` ;
- l'audit reçoit `session.recording_lost` puis `session.terminate`, et le credential est purgé.

Avant, c'était `target_unreachable` (RDP) ou `codec_unsupported` (VNC), sans audit de perte.

**Prouvé** : tests rouges d'abord (relais, framebuffer RDP, `emitFrame` VNC, code de fin VNC), maillon du moteur RDP, 5 mutations tuées sur 5.

**Mesuré en passant** : un écran de bruit opaque de 1280×1024 tient sous 4 Mio (PNG en RGB, 3,9 Mo). Il faut 1600×1200 pour le dépasser.

**Limite** : pas sur processus réels contre une cible à l'écran incompressible.

**Reste** des critères de sortie : glyphes (QWERTY et AZERTY : incrément 77).

## 2026-11-09 — ADR-0071 : le lecteur de l'écran enregistré, dans l'Admin UI

Incrément 75. La page « Enregistrements » relit l'écran d'une session RDP ou VNC (`web/admin-ui/src/pages/audit/VideoReplay.tsx`) :
- les PNG acquittés, au rythme enregistré (écarts bornés entre 40 ms et 2 s, vitesse ×1, ×2 ou ×4), image par image ou par le curseur ;
- les segments lus au fil de la relecture, cinq images d'avance au plus, chacun audité au nom de l'auditeur ;
- refus d'un segment invalide (PNG, 4 Mio, horodatage, nombre d'images) ; arrêt au-delà de 256 Mio chargés ;
- la fin dit si l'enregistrement a été scellé ou interrompu.

**Prouvé** : 6 tests Vitest (85 → 91 une fois la PR #94 fusionnée), 6 mutations tuées sur 6, `vite build` passe.

**Limites** :
- pas vu dans un navigateur réel contre un enregistrement réel ;
- ni export vidéo, ni recherche dans l'image.

**Choix renversables** : les bornes de rythme ; 256 Mio ; cinq images d'avance ; le libellé « Session de l'écran », distinct du champ de la relecture des commandes.

## 2026-11-09 — ADR-0071 : la priorité MCS d'un PDU de Windows

Au CI de la PR #94, Windows a envoyé un Share Data PDU en priorité MCS « top » (`0x30`), et le lecteur, qui n'acceptait que « high », a fermé la session avant la première image. Ce refus est intermittent : vert aux passages précédents. La description des refus MCS (PR #93) l'a nommé. Toute priorité est désormais lue, et les bits réservés restent refusés. Test rouge d'abord (le paquet même), puis vert ; la suite `pkg/rdp` passe.

## 2026-11-09 — ADR-0088 : RDP ouvert aux opérateurs, derrière un interrupteur

Go du propriétaire : « Traite la réactivation et l'enregistrement contre Windows, puis la route opérateur et finir par le lecteur vidéo dans l'Admin UI ». RDP suit la route écran de VNC, derrière `RDP_ENABLED` (`true` ou `false`, toute autre valeur est fatale), éteint par défaut au Broker comme au proxy.

**Changements** :
- **Broker** : `connect` refuse RDP avant tout scope tant que l'interrupteur est éteint ; le routeur envoie `rdp` au pool écran.
- **Proxy** : `establish-session` accepte `rdp` seulement avec le codec RDP ; la route écran choisit le codec d'après le ticket.
- **Gateway** : un ticket `rdp` reste derrière le cookie `HttpOnly`. Correctif de sécurité, test rouge d'abord : un ticket `rdp` serait sinon passé tel quel au navigateur.
- **Admin UI** : scancodes Set 1 de `KeyboardEvent.code` pour une session RDP ; RDP proposé dans les formulaires ; écran ouvert pour une session RDP active.
- **Compose** : `RDP_ENABLED` vaut `false` par défaut.
- **Contrats** : OpenAPI à jour.

**Prouvé** :
- parcours sur processus réels depuis l'API publique jusqu'à FreeRDP 3 : écran, scancodes, `session_revoked`, rejeu identique à l'octet, audit ;
- contre-épreuves : Broker éteint, `409` avant tout scope ; proxy éteint, `503` ;
- tests unitaires du Broker, du proxy, de la Gateway et de l'UI (Vitest : 80 → 85 tests).

**Limites** :
- glyphes, AZERTY et QWERTY vérifiés : non tenus (`recording_lost` au-delà de 4 Mio : tenu, incrément 76) ;
- pas de presse-papiers ;
- pas encore contre Windows depuis l'API publique.

**Choix renversables** : deux interrupteurs plutôt qu'un ; `RDP_CONNECT_TIMEOUT_SECONDS` à 15 s ; les touches non mappées (Pause, touches multimédias) ne sont pas envoyées.

## 2026-11-09 — ADR-0071 : l'enregistrement et la reprise par le codec, contre Windows

PR #93.

**Mesuré** :
- **Enregistrement** : `TestRDPRecording` contre Windows, aux trois cibles ; images montrées identiques à l'octet aux images rejouées, enregistrement scellé (11 à 16 bpp, 12 à 32 bpp, 8 à la console).
- **Reprise** : `TestRDPWindowsIsolation_Reactivation` reprend deux fois la session déconnectée par le codec. Aucun `Deactivate All`, aucun refus.
- **Cible `fPromptForPassword`** : sous NLA, la session s'ouvre avec les identifiants délégués, sans rien demander. Elle ne déclenche donc pas de réactivation, et a été retirée.

**Incident** : sur cette cible, l'isolement a tapé le mot de passe de test (aléatoire, propre au passage, VM détruite) dans le Bloc-notes, et la capture est partie en artefact. Artefact supprimé ; la saisie est retirée. Aucun test de cette PR ne tape plus de secret.

**Ajouté** : `ReadBitmapUpdate` décrit ses refus MCS (une reprise s'était arrêtée sur un refus muet, une fois, sur la cible retirée) ; l'isolement de reprise note les PDU slow-path qu'il ignorait (aucun) ; le job Windows génère les contrats Protobuf et démarre PostgreSQL pour l'enregistrement.

**Reste** : la réactivation contre Windows. Aucun déclencheur reproductible n'est connu, elle reste éprouvée contre FreeRDP seulement.

## 2026-11-08 — ADR-0071 : l'enregistrement RDP de bout en bout

Incrément 73, sans exposer RDP (choix du propriétaire). `make test-rdp-recording` (`services/proxy/rdp-vnc-proxy/internal/interfaces/rdp_recording_test.go`) assemble le vrai serveur du proxy avec le codec RDP, le vrai Video Recorder (processus, PostgreSQL, mTLS) et FreeRDP 3. Le ticket est enregistré comme le ferait le Broker. Stockage objet, audit et autorisation sont simulés, comme dans le parcours VNC.

**Mesuré** : 4 images montrées, 4 enregistrées, identiques à l'octet, enregistrement scellé, en 1280×800 puis en 1024×768. La taille change en pleine session : `xrandr` sur un Xvnc, Xvfb ne pouvant pas changer de taille. Un lecteur sans droit et l'identité du proxy sont refusés, et la lecture est auditée.

**Prouvé** : 3 contre-épreuves, chacune fait échouer le test : octet ajouté à l'enregistrement, pas de scellement, pas de suivi de taille.

**En CI** : une étape du job PostgreSQL, qui a Docker et la base.

**Limites** :
- pas depuis l'API publique (chemin RDP du Broker fermé) ;
- pas contre Windows ;
- pas de lecteur vidéo dans l'Admin UI ;
- RDP reste non exposé.

**Choix renversables** : Xvnc pour cette seule cible (`RDP_DISPLAY=resizable`) ; l'étape dans le job PostgreSQL plutôt qu'un job à part.

## 2026-11-08 — ADR-0071 : la réactivation

Incrément 72. Après un `Deactivate All`, le client confirme le nouveau Demand Active et refait la finalisation sous le nouveau partage (`pkg/rdp/mcs_reactivation.go`, appelé par `ReadBitmapUpdate`). Il suit aussi un changement de taille du bureau : le moteur repart d'un bureau noir de la nouvelle taille, la séquence des images continue, et le pointeur est borné par le nouveau bureau.

**Mesuré** : contre FreeRDP 3, un client qui demande 1024×768 à un serveur de 1280×800 se faisait fermer la session (`TestRDPInterop_Reactivation` rouge). Il voit maintenant l'écran à 1280×800.

**Prouvé** :
- tests unitaires de bout en bout sur TLS et 7 refus ;
- test du moteur ;
- 16 mutations tuées, `-race` vert ;
- `make test-rdp-interop` vert (4 tests).

**Limites** :
- Windows n'a jamais envoyé de `Deactivate All` à ce client, en aucun passage, et aucun déclencheur reproductible n'est connu sur la cible du CI ;
- l'enregistrement d'une session dont la taille change n'est pas éprouvé ;
- RDP reste non exposé.

**Choix renversables** : 16 réactivations par session, 30 s chacune ; bureau noir après un changement de taille.

## 2026-11-08 — ADR-0071 : les fragments Fast-Path, réassemblés contre Windows

PR #90. Le client annonce `TS_MULTIFRAGMENTUPDATE_CAPABILITYSET` (`MaxRequestSize` 256 Kio) et réassemble les mises à jour Fast-Path fragmentées (`pkg/rdp/fastpath_fragments.go`) : FIRST, NEXT…, LAST d'un même code, contigus, non compressés, 256 Kio et 64 morceaux au plus ; tout écart ferme la session, de même qu'un TPKT au milieu d'une séquence.

**Mesuré** : au passage #53, Windows fragmente dès que la capacité est annoncée ; le test d'écran passait, mais les isolements, qui lisent le flux eux-mêmes, refusaient le premier fragment. Ils réassemblent désormais comme le codec (`reassembleFastPath`). Passage #54, trois cibles vertes : après la finalisation, 4 et 5 fragments à 16 bpp, 125 à 32 bpp ; écran fidèle, « ob » tapé, reprise de la même session (3, et 1 à la console), « rr » conservé.

**Prouvé** : tests rouges avant, refus (hors séquence, code qui change, taille et nombre dépassés, fragment vide, séquence interrompue), bout en bout sur TLS, mutations tuées, fuzzing, `-race`.

**Reste** (ADR-0071 en cours) : la réactivation (`Deactivate All`), jamais rencontrée, toujours refusée ; RDP non exposé.

**Choix renversables** : 256 Kio et 64 morceaux ; une seule mise à jour par PDU (pas de compression Fast-Path).

## 2026-11-08 — ADR-0071 : la reprise d'une session Windows

PR #89, passage CI #52 : la matrice Windows a trois cibles (16 bpp, 32 bpp, 16 bpp avec la session de console que dockur ouvre). `TestRDPWindowsIsolation_Reconnect` ouvre une session, tape, ferme, se reconnecte : Windows rend la même session (identifiant 3, écran conservé). Sur la cible console, la connexion reprend la session 1, bureau et saisie compris. Mesuré sur un passage ; avant, PR #88 : un Synchronize Event n'évite pas la perte de touches tapées sitôt après un clic (5 essais complets sur 6 sans, 3 et 0 avec).

**Reste** (ADR-0071 en cours) : fragments Fast-Path et réactivation jamais rencontrés, toujours refusés ; RDP non exposé.

## 2026-11-08 — ADR-0071 : le 32 bpp éprouvé contre Windows

PR #86, passages CI #46 à #50 : `.github/workflows/windows-rdp.yml` lance deux cibles en parallèle, 16 bpp (Windows tel qu'installé) et 32 bpp (autorisé par la stratégie « Limit maximum color depth », `prepare.sh DIR 32`). Le test d'écran exige la profondeur que la cible autorise (`CredSSPClientSession.BitsPerPixel`).

**Mesuré** : aux deux profondeurs, la session s'ouvre, l'écran est fidèle à l'œil (RDP 6.0 planar à 32 bpp, Interleaved RLE à 16 bpp), et « ob », Entrée arrivent dans le Bloc-notes.

**Corrigé** :
- un PDU Fast-Path se lit jusqu'à 0x7fff octets (15 bits), non plus 16 383 ; un TPKT reste borné ;
- un écran 32 bpp est opaque : Windows envoie un plan alpha de zéros, que le décodeur recopiait (écran blanc) ;
- un appui de touche ne porte plus `KBDFLAGS_DOWN`, qui dit une répétition (MS-RDPBCGR, FreeRDP).

**Limite** : des touches envoyées quelques microsecondes après un clic ont été perdues (passages #48 et #49), avec et sans `KBDFLAGS_DOWN` ; au rythme d'une personne (une seconde, 50 ms), aucune en dix sessions. Cause probable, non prouvée : le focus de Windows ; un Synchronize Event à l'activation reste à mesurer. Une installation Windows du CI a échoué une fois (passage #50, cible 16 bpp, aucun certificat en 90 min), relancée verte.

## 2026-11-08 — ADR-0071 et ADR-0086 : la session RDP complète contre Windows

PR #81, passages CI #13 à #43 de `.github/workflows/windows-rdp.yml` (Windows Server 2022 par dockur, laissé par défaut). Détail passage par passage dans ADR-0071 ; décision de profondeur dans ADR-0086 (go du propriétaire le 8 novembre : « Option 1, décode le 15/16 bpp »).

**Ce qui marche, mesuré contre Windows** : CredSSP (Windows ne demande pas le MIC ; le client l'envoie non demandé, RC4 réinitialisé, `pubKeyAuth` à la séquence 1), MCS, canaux, Client Info, licence, capacités, finalisation ; Windows ouvre la session avec les identifiants délégués et le notifie (`LogonNotified`) ; écran 16 bpp fidèle (Interleaved RLE et non compressé) ; clic et clavier (« ob » tapé dans le Bloc-notes).

**Ce qui a été corrigé, dans l'ordre où Windows l'a montré** :
- `supportedColorDepths` : 15, 16, 24 et 32 bpp ; avec 24 et 32 seuls, Windows coupait 1 ms après le Connect-Initial (bisection contre le Connect-Initial de FreeRDP rejoué derrière ce client).
- `bitmapCompressionFlag` à TRUE, comme MS-RDPBCGR l'exige ; à FALSE, `ERRINFO_BADCAPABILITIES`.
- Décodage 15/16 bpp (ADR-0086) : Windows par défaut a `RDP-Tcp\ColorDepth` 3 et propose 16 bpp à un client sans pipeline graphique.
- 4096 rectangles par mise à jour bitmap (Windows envoie l'écran entier en 260 tuiles de 64 × 64), avec un bitmap au plus complété à 4 pixels de large.
- Les refus disent ce qui a été reçu (`describeRDPServerPacket`), et le codec nomme l'étape en échec ; même code de refus.

**Outils de diagnostic laissés dans le dépôt** : isolements `pkg/rdp/*_windows_*_test.go` (CredSSP, Connect-Initial, Confirm Active, séquence, ouverture de session, clavier), relancés à la demande par l'entrée `isolation` du workflow ; FreeRDP 3 et gopher-rdp comme clients de référence ; export des journaux RDP de Windows (peu fiable : vide à plusieurs passages) ; le premier paquet réel de Windows en non-régression (`pkg/rdp/testdata/`).

**Limites** : 16 bpp, 65 536 couleurs ; 8 et 24 bpp refusés ; le 32 bpp (RDP 6.0 planar) n'est pas éprouvé contre Windows ; fragments Fast-Path et réactivation non rencontrés, toujours refusés ; la reprise d'une session déjà ouverte sur la cible n'est pas validée (la cible de test ferme toute session avant d'être prête) ; RDP reste non exposé. ADR-0071 reste « mise en œuvre en cours ».

**Choix réversibles** : `keyboardLayout` 0 conservé (l'isolement montre que le clavier marche avec) ; bornes 4096 rectangles et complément de 4 pixels ; la cible de test sans session au départ ; l'étape d'isolement du CI limitée à la séquence et au clavier.

## 2026-11-07 — ADR-0071 : une cible Windows en CI (dockur/windows)

À la demande du propriétaire (« utilise `dockur/Windows` et configure un environnement Compose à lancer par la CI », sans lancement local, faute d'espace disque) : `test/integration/testdata/rdp/windows/` (`docker-compose.yml`, `prepare.sh`, `oem/install.bat`, `oem/rdp-setup.ps1`), `make test-rdp-windows`, `.github/workflows/windows-rdp.yml`. Windows Server 2022 dans une VM KVM, installée sans intervention. Une autorité de test et un certificat RDP sont créés à chaque passage, puis installés par le script OEM. NLA reste activé, et le Bloc-notes s'ouvre à chaque ouverture de session. Le test se connecte avec l'empreinte connue d'avance, joue CredSSP, l'image et l'entrée, et dépose les captures en artefacts.

**Vérifié en local** : `prepare.sh` (certificat vérifié par l'autorité, SAN et EKU, PFX SHA1/3DES, `install.bat` en CRLF), `docker compose config`, la syntaxe du workflow, `go vet`, et la mise en attente du test sans `RDP_WINDOWS`.

**Non vérifié** : rien n'a tourné contre Windows (ni image tirée, ni VM lancée, conformément à la demande). Le premier passage du CI dira si le runner a KVM, si 40 Go et 90 minutes suffisent, et si `rdp-setup.ps1` installe le certificat et le rend lisible par NETWORK SERVICE. ADR-0071 reste « mise en œuvre en cours ».

**Choix renversables** : Windows Server 2022 (pas 2025 ni Windows 11) ; 40 Go, 6 Go de RAM, 2 cœurs ; le nom `rdp-windows.test` ; le lundi à 3 h 23 ; hors des contrôles requis.


## 2026-11-12 — Premiers composants React de `@openbastion/ui`

La stratégie choisie pour la bibliothèque partagée est l'option C : React natif
et HTML pour les primitives simples ; Radix UI sera réservé aux interactions
complexes, encapsulé derrière les composants OpenBastion. `@openbastion/ui`
expose maintenant `Alert`, `Badge`, `Button`, `Card`, `Checkbox`, `Input`,
`Label`, `Separator`, `Skeleton`, `Switch` et `Textarea` avec des props
TypeScript. React est déclaré comme peer dependency pour éviter une seconde
instance dans les applications. Les façades `admin-ui/src/shared/ui/` pour
Button, Badge et InlineNotice réexportent les implémentations partagées.

Le premier lot n'ajoute aucune dépendance d'exécution tierce. Les tests de
contrat du package sont exécutés depuis Vitest Admin UI : 15 fichiers et 153
tests ont réussi après configuration de la déduplication React dans Vite. Le
contrôle TypeScript a réussi ; le build Vite initial a rencontré un `EACCES`
sur l'ancien répertoire `dist/` appartenant à root, et sera relancé avec un
dossier de sortie temporaire. L'ADR-0075 reste `Proposé` : seule la stratégie
technique des composants partagés est inscrite, l'architecture complète du
User Portal n'est pas déclarée acceptée.

Ce lot ne livre pas encore le catalogue complet (Radix overlays, navigation,
calendrier, graphiques, notifications et helpers d'image restent à faire). Le
User Portal n'est pas encore présent dans le dépôt ; sa consommation devra être
validée lors de sa création.

## 2026-11-12 — Synchronisation de la PR #151 avec main

`origin/main` a avancé jusqu'à `c1c5a2f` (PR #152, ADR-0095 sur les canaux
virtuels RDP). Le conflit dans `docs/adr/README.md` provenait de deux entrées
ADR-0095 concurrentes. L'entrée RDP de `main` est conservée. À la demande
explicite du propriétaire, la décision de déplacement du package d'icônes est
intégrée à l'ADR-0073 ; aucun ADR autonome n'est maintenu pour cette évolution.

## 2026-11-12 — Formulaires avancés de `@openbastion/ui` (ADR-0073)

Le catalogue partagé ajoute les primitives natives `Form`, `FormField`,
`FormDescription`, `InputOTP`, `RadioGroup`, `RadioGroupItem`, `Select` et
`Slider`. `FormField` relie le contrôle à son libellé, à sa description et à
son erreur via `aria-describedby`/`aria-invalid`. Les groupes radio sont
composables, supportent les modes contrôlé et non contrôlé, et conservent la
sémantique native. Select et Slider restent des contrôles HTML ; InputOTP
utilise le contrat navigateur `autocomplete=one-time-code`, `inputMode=numeric`
et une longueur bornée. Aucun composant ne valide une règle métier ni ne fait
d'appel réseau.

Validation mesurée : Vitest Admin UI, 16 fichiers et 159 tests réussis ;
TypeScript réussi ; build Vite réussi avec une sortie isolée dans
`/tmp/openbastion-admin-ui-refactor-build-forms` (le répertoire `dist` habituel
contient des artefacts root non nettoyables par l'utilisateur courant).
Aucune dépendance externe n'a été ajoutée dans cet incrément.

Limites : les overlays Radix, la navigation, les composants avancés et les
notifications restent à réaliser dans les incréments suivants. Le catalogue
complet n'est pas livré.

## 2026-11-12 — Overlays accessibles de `@openbastion/ui` (ADR-0073, en cours)

Le package ajoute `Dialog`, `AlertDialog`, `DropdownMenu`, `Popover`, `Tooltip`,
`Sheet` et `Drawer`. Les cinq primitives Radix sont des peer dependencies de
`@openbastion/ui`, fournies par chaque application ; `Sheet` et `Drawer` sont
composés à partir de Dialog. Les wrappers n'exposent pas les types Radix. Le
bundler conserve les liens symboliques npm et déduplique React pour que les
primitives et le renderer utilisent la même instance.

Les tests complets passent : Vitest, 17 fichiers et 166 tests ; TypeScript ;
build Vite avec sortie isolée dans `/tmp/openbastion-admin-ui-refactor-build-overlays` ;
`npm audit` (0 vulnérabilité) ; `make license-check` ; `make ui-tokens-test`
(36 paires, deux thèmes). Les tests couvrent ouverture/fermeture et Escape,
confirmation explicite, sélection de menu, popover, tooltip et composition
Sheet/Drawer.

Le premier essai a révélé une deuxième instance React provenant du peer installé
dans le répertoire du package. Les primitives Radix sont désormais des peer
dependencies exactes, fournies par l'application, et Vite préserve les liens
symboliques tout en dédupliquant React. Les chemins TypeScript résolvent les
primitives depuis le `node_modules` de l'application. Après `npm ci` dans
l'Admin UI et suppression des `node_modules` locaux du package, les tests et le
build passent sans dépendance cachée dans le répertoire source.

## 2026-11-12 — Synchronisation suivante de la PR #151

`origin/main` a avancé jusqu'à `706dc9c` (PR #153, canal statique RDP). La
branche `refactor/admin-ui-infrastructure` a intégré cette évolution sans
conflit. Les tests UI complets (17 fichiers, 166 tests), TypeScript, build Vite
isolé, audit npm (0 vulnérabilité), contrôle de licence et `go test ./pkg/rdp/...`
passent après intégration.

## 2026-11-12 — Navigation partagée de `@openbastion/ui` (ADR-0073, en cours)

Le catalogue ajoute `Accordion`, `Collapsible`, `Breadcrumb`, `Command`,
`ContextMenu`, `HoverCard`, `Menubar`, `NavigationMenu`, `Pagination`,
`Sidebar` et `Tabs`. Les disclosures et menus complexes sont des wrappers
Radix ; Breadcrumb, Pagination, Sidebar et Command sont des composants
OpenBastion natifs. `Command` filtre ses options par valeur et permet le
parcours clavier avec les flèches ; le menu latéral conserve `aria-current`
pour la destination active. Les composants de navigation ne déclenchent aucun
appel API et ne prennent aucune décision métier.

Les tests complets passent : 18 fichiers, 177 tests ; TypeScript ; build Vite
avec sortie isolée dans `/tmp/openbastion-admin-ui-refactor-build-navigation` ;
`npm audit` (0 vulnérabilité) ; `make license-check` ; `make ui-test` (contrastes
Light/Dark et absence de couleurs codées en dur). Les 11 tests ciblés couvrent
disclosure, collapsible, breadcrumb, tabs, recherche et navigation clavier de
Command, sidebar, pagination, menubar, navigation menu, context menu et hover
card. Les tests UX-02 de la palette de commandes sont conservés ; leurs événements clavier partent de `document`, cible réelle des écouteurs globaux
installés par l'application ; les tests vérifient ainsi le même chemin que les
interactions clavier de l'opérateur.

## 2026-11-12 — Synchronisation de la PR #151 avec main (PR #154)

`origin/main` a avancé jusqu'à `20bcb96` (PR #154, canaux dynamiques RDP,
ADR-0095 incrément 2). L'intégration dans `refactor/admin-ui-infrastructure`
a été automatique, sans conflit. Après intégration : `make ui-test` (18 fichiers,
177 tests, tokens et couleurs), TypeScript, build Vite isolé, `npm audit`
(0 vulnérabilité), `make license-check` et `go test ./pkg/rdp/...` réussissent.

## 2026-11-12 — Présentation avancée de `@openbastion/ui` (ADR-0073, en cours)

Le package ajoute `AspectRatio`, `Avatar`, `Calendar`, `Carousel`, `Chart`,
`Image`, `Progress`, `Resizable`, `ScrollArea`, `Toggle`, `ToggleGroup` et les
utilitaires `isSafeImageSource`/`resolveImageSource` dans
`web/packages/ui/src/lib/image-helpers.js`. Calendar s'appuie sur le contrôle
natif date du navigateur ; Chart dessine des graphiques SVG simples ; Carousel
est contrôlé ou non contrôlé ; Resizable accepte le redimensionnement natif
par pointeur et les flèches clavier. Les sources Image/Avatar n'acceptent que
HTTPS ou des chemins relatifs locaux, jamais `data:`, `javascript:` ou les URL
protocol-relative. Image essaie une seule fois la source de secours et évite
les boucles de rechargement si elle échoue également.

Les validations complètes passent : 19 fichiers Vitest, 189 tests ; TypeScript ;
build Vite isolé dans `/tmp/openbastion-admin-ui-refactor-build-advanced` ;
`npm audit` (0 vulnérabilité) ; `make license-check` ; `make ui-test` (tokens,
contrastes et audit des couleurs). Les tests couvrent aussi les sources HTTPS,
le rejet des schémas exécutables et protocol-relative, le fallback d'image et
l'absence de boucle si la source de secours échoue.

## 2026-11-12 — Notifications de `@openbastion/ui` (ADR-0073, en cours)

Le catalogue ajoute `ToastProvider`, `Toast`, `Toaster`, `Sonner` et le hook
`useToast`. Les applications peuvent soit utiliser `Sonner` (provider +
Toaster prêt à l'emploi), soit composer explicitement `ToastProvider` et
`Toaster`. Les notifications supportent les variantes default/success/warning/
danger, les rôles accessibles `status`/`alert`, la fermeture manuelle,
l'expiration automatique configurable et une file visible limitée à cinq
éléments. Aucun service externe ni dépendance supplémentaire n'est requis.

La validation sur `refactor/refactor-admin-ui` passe : `make ui-test` (21 fichiers,
194 tests), TypeScript et build Vite isolé dans `/tmp/openbastion-admin-ui-refactor-build-verify` ;
`npm audit --audit-level=high` (0 vulnérabilité dans les deux packages) ;
`make license-check` ; contrôles de contraste et audit des couleurs. Le build
standard `make ui-build` est bloqué par des fichiers préexistants appartenant à
root dans `web/admin-ui/dist/assets` (`EACCES` lors du nettoyage Vite) ; aucun
fichier de ce répertoire n'a été supprimé ni modifié. Le build isolé réussit.
`git diff --check` passe.
Les quatre tests ciblés couvrent notification et fermeture manuelle, rôle
assertif pour danger, expiration automatique, composition Sonner et limite de
file. Un test Table confirme la sémantique native, les en-têtes et la légende.


## 2026-11-12 — Audit accessibilité mobile (ADR-0073, étape 6)

La navigation latérale mobile se comporte désormais comme un dialogue modal :
`role=dialog`, `aria-modal=true`, nom accessible, arrière-plan (skip link,
en-tête et contenu principal) rendu `inert`, focus initial dans la navigation,
piégeage de Tab/Shift+Tab, fermeture avec Échap et restitution du focus au
déclencheur après fermeture ou sélection d'une rubrique. Le bouton de backdrop
est retiré de l'ordre de tabulation et de l'arbre d'accessibilité. Les champs
conservent un indicateur de focus système visible en mode Windows `forced-colors`.

Le test rouge a d'abord échoué car la navigation mobile n'exposait aucun
dialogue ; après correction, le test couvre le rôle modal, l'inertie du fond,
les deux sens de bouclage du focus, Échap et la sélection d'une rubrique.
Validation : Vitest séquentiel, 21 fichiers et 194 tests ; TypeScript ; build
Vite isolé dans `/tmp/openbastion-admin-ui-refactor-build-a11y` ; contrôles de
contraste (36 paires, thèmes clair/sombre), audit des couleurs codées en dur.
La première exécution Vitest parallèle a subi un dépassement de délai sur le
test de raccourci UX-05 ; ce même fichier passe seul et la suite complète passe
avec `--maxWorkers=1`.

Limites : aucune installation de navigateur ni d'outil d'audit d'accessibilité
n'est disponible sur LT209227 dans cet environnement. Les captures et essais
visuels réels à 320/768/1024/1440 px ainsi que le parcours lecteur d'écran
(VoiceOver/NVDA) restent à faire ; aucune conformité WCAG globale n'est
revendiquée. `origin/main` a été récupéré avant l'incrément ; aucun commit
additionnel n'était à intégrer (branche en avance de 50 commits, sans retard).


## 2026-11-12 — Constructeur de filtres de la page Comptes (ADR-0073)

La barre de filtres de l'inventaire est réorganisée selon la référence visuelle fournie : déclencheur repliable « Filtres avancés », compteur de critères actifs, panneau structuré en lignes Champ / Opérateur / Valeur et connecteurs ET. La recherche textuelle locale est présentée comme la première condition « OÙ ». Les quatre filtres catégoriels existants, les vues sauvegardées et leur stockage versionné sont conservés ; la recherche ne quitte pas la page déjà chargée et aucun endpoint supplémentaire n'est appelé. Le panneau et ses contrôles restent utilisables au clavier et se réorganisent sur mobile.

Un test de composant vérifie l'état ARIA du déclencheur, la structure du constructeur, le compteur après activation d'un critère et le repli/dépli du panneau. Une première exécution des tests a révélé que le libellé accessible historique du champ de recherche avait été modifié ; il a été restauré afin de préserver les contrats d'accessibilité existants.


## 2026-11-12 — Constructeur dynamique des filtres Comptes (ADR-0073)

Le constructeur de filtres de l'inventaire Comptes passe de quatre champs fixes à des règles configurables : **Protocole**, **Approbation**, **Identité de la cible** et **Rotation**. Chaque règle expose un comparateur « est / n'est pas » et une valeur dont les options dépendent du champ. Les règles après la première sont reliées par **AND** ou **OR** ; l'évaluation est explicitement de gauche à droite. La recherche textuelle reste toujours combinée au groupe de règles par AND. Le nombre de règles est borné à dix.

Les vues sauvegardées stockent désormais les règles (enveloppe version 2), sans texte de recherche ni donnée de compte. Les vues version 1 existantes sont migrées à la lecture en règles équivalentes combinées par AND ; elles restent disponibles après la mise à jour. La portée reste strictement limitée aux comptes déjà chargés sur la page : aucun appel de recherche globale ni nouvel endpoint.

Validation : 'make ui-test' passe (22 fichiers, 200 tests), dont les tests de sélection dynamique, comparateur négatif, AND/OR sur les résultats, migration des vues version 1 et absence de persistance des termes de recherche. 'make ui-tokens-test' (inclus dans 'make ui-test') passe : contrôles de contraste clair/sombre et absence de couleurs codées en dur. 'npm run build -- --outDir /tmp/openbastion-admin-ui-refactor-build-filter-rules' passe, TypeScript compris. 'make ui-build' atteint la compilation mais reste bloqué au nettoyage du 'dist' préexistant par un EACCES sur un asset appartenant à root ; aucun asset préexistant n'a été supprimé ou modifié.

Limite : le rendu n'a pas été contrôlé dans un navigateur réel ; le conteneur Base44 actif dépend du checkout principal et n'a pas été redémarré ni modifié.


## 2026-11-12 — Limiter le constructeur de filtres à quatre champs (ADR-0073)

Le constructeur n'autorise désormais que quatre blocs, un par champ disponible : Protocole, Approbation, Identité de la cible et Rotation. L'ajout choisit automatiquement le premier champ encore inutilisé ; le bouton est désactivé lorsque les quatre blocs sont présents et les champs déjà utilisés dans les autres blocs ne peuvent pas être sélectionnés. Le modèle de vues sauvegardées refuse également plus de quatre règles ou des champs dupliqués.

Validation : make ui-test passe, 22 fichiers et 202 tests. Les tests couvrent quatre blocs distincts, le refus des doublons et le refus d'une cinquième règle dans les vues persistées. Aucun changement d'API ou de portée du filtrage.

## 2026-11-12 — Synchronisation de `refactor/refactor-admin-ui` avec `main`

La branche intègre `origin/main` jusqu'à `a97c2e1` (PR #156). Elle récupère
notamment le redimensionnement à la demande des sessions RDP (ADR-0095,
implémentation proxy, flux d'écran et visionneuse). Le seul conflit concernait
`ScreenViewer.tsx` : la mesure et l'envoi des dimensions issus de `main` sont
conservés, tout en gardant les composants partagés `Button` et `InlineNotice`
et les classes de présentation de la refonte Admin UI.

Validation après résolution : `make ui-test` passe (22 fichiers, 206 tests),
`npm run build -- --outDir /tmp/openbastion-admin-ui-refactor-build-main-sync`
réussit (TypeScript et Vite, 244 modules), et `go test` passe pour `pkg/rdp`,
`pkg/proxycore`, `pkg/screenstream` et tous les packages de
`services/proxy/rdp-vnc-proxy`.

## 2026-11-13 — Synchronisation de `refactor/refactor-admin-ui` avec `main` (PR #157–#159)

La branche intègre `origin/main` jusqu'à `6465317` (PR #157, #158 et #159).
L'architecture Option C est conservée : `@openbastion/ui`,
`@openbastion/design-tokens`, `@openbastion/icons`, le shell Admin UI, les
préférences opérateur et les vues sauvegardées restent présents. Les suppressions
et réorganisations frontend de `main` qui auraient remplacé ce socle n'ont pas
été reprises. L'ADR-0073 et son index portent désormais le statut
« Accepté, mise en œuvre en cours ».

Les évolutions RDP sont intégrées : demande de taille conservée avant que le
canal Display Control soit prêt, application à réception des capacités, gestion
des redémarrages du canal, activation du redimensionnement par défaut, décodage
borné des fragments Fast-Path et tolérance aux tuiles bitmap Windows qui
chevauchent légèrement le bord du bureau. La visionneuse mesure la hauteur
utilisable depuis la fenêtre, après retrait des contrôles persistants.

Validation sur LT209227 : `make ui-test` passe (22 fichiers, 206 tests),
`npm run build -- --outDir /tmp/openbastion-admin-ui-refactor-build-main-6465317`
réussit (TypeScript, 244 modules), `npm audit --audit-level=high` signale
0 vulnérabilité, et `go test ./pkg/rdp/... ./pkg/proxycore/... ./pkg/screenstream/... ./services/proxy/rdp-vnc-proxy/...`
réussit. `git diff --check` passe. Le contrôle de couleurs a d'abord signalé
un faux positif sur le numéro de PR écrit dans un commentaire ; le commentaire
a été reformulé et le contrôle passe ensuite.

Les scénarios navigateur contre les cinq cibles Windows sont fournis par la CI
Windows (#157/#158) ; ils ne sont pas relancés localement, conformément à la
contrainte KVM/ressources de cet environnement.

## 2026-11-13 — ADR-0096, incrément 2 : les droits du presse-papiers, du Broker au proxy

Le Broker évalue à la création d'une session RDP `clipboard:to-target:<compte>` et `clipboard:from-target:<compte>` (action `session:clipboard`), les inscrit dans `sessions` (migration `006`, faux par défaut) et les passe au proxy dans `EstablishSession` (champs 9 et 10). Le proxy les porte jusqu'à `proxycore.SessionMetadata`, et refuse (`400`) un droit pour une session VNC. Rien ne les lit encore : le moteur RDP ouvrira `cliprdr` selon eux à l'incrément 3.

Choix renversable : les droits voyagent dans `EstablishSession`, pas dans le scope du Vault, que le proxy ne lit pas (l'ADR disait « dans le scope »).

Vérifié : `make build vet test` ; tests Broker avec `TEST_DATABASE_URL` sur un PostgreSQL 16 jetable ; contrat proto↔JSON ; 12 mutations, 12 tuées. Non fait : aucun test sur processus réels de bout en bout (rien ne s'ouvre encore côté cible).

## 2026-11-13 — ADR-0096, incrément 3a : un texte du presse-papiers s'enregistre

Le message `CLIPBOARD` (type 5) du flux écran, enregistré sous le codec `clipboard-text-v1` dans la suite des images, scellé au format 3, servi par la Gateway à la relecture. Rien ne le produit encore : le relais (3b) et `SCREEN_CLIPBOARD` viennent ensuite. La relecture de l'Admin UI refuse ce codec jusqu'à l'incrément 4.

Vérifié : tests de `pkg/screenstream`, du Video Recorder, de la Gateway et du proxy ; `FuzzDecode` 20 s ; 14 mutations, 14 tuées.

## 2026-11-13 — ADR-0096, incrément 3b : le relais du presse-papiers, derrière `SCREEN_CLIPBOARD`

`pkg/proxycore/clipboard.go` : un transfert est contrôlé (contrat), borné (10 par minute et par session), audité (`session.clipboard`, sens, taille et empreinte, jamais le texte), enregistré et acquitté, puis livré. Un refus est audité en échec et la session continue ; un enregistrement perdu la termine. Le relais décale les images du nombre de textes passés pour garder une seule suite, et la file d'affichage ne jette jamais un texte. Le moteur RDP annonce `cliprdr` selon les droits, demande le texte dès que la cible en propose un, et en garde quatre au plus en attente. `SCREEN_CLIPBOARD` est éteint par défaut ; le compose l'expose.

Vérifié : `pkg/proxycore` sous `-race`, moteur, auditeur, contrat, Vitest ; 21 mutations, 21 tuées. **Non fait** : aucun transfert à travers le relais complet contre Windows ni dans un navigateur (incréments 4 et 5) ; coller depuis la page n'existe pas encore.

## 2026-11-13 — ADR-0096, incrément 4 : coller et copier depuis la page

Le contrat écran porte le presse-papiers dans les deux sens : bits 2 et 3 du `HELLO`, entrée `CLIPBOARD` (type 5, longueur variable, 98 297 octets au plus) encodée et décodée par `pkg/screenstream`. Le contrat est indépendant du client, en vue du client Desktop d'ADR-0098 (proposé, PR #174). Le proxy n'élargit sa limite de lecture que pour une session qui peut coller ; la Gateway valide les deux formats. L'Admin UI a un panneau « Presse-papiers » (coller sur geste, texte montré avant l'envoi ; copier sur geste), et la relecture montre les transferts.

Vérifié : `pkg/screenstream` (fuzzing de l'entrée), `pkg/proxycore` sous `-race`, proxy, Gateway, Vitest. **Non fait** : un navigateur réel contre Windows (incrément 5) ; `SCREEN_CLIPBOARD` reste éteint.

## 2026-11-13 — ADR-0096, incrément 5 : le presse-papiers éprouvé dans un vrai navigateur contre Windows

`TestScreenFlow_RDPClipboardInAHeadlessBrowser` (CI Windows, PR #176, run 43415425495) est vert sur les cinq cibles :
- Chrome sans interface colle un texte par le panneau. Il arrive dans Notepad, qui le recopie, et la page l'affiche.
- La relecture par l'API publique contient exactement les deux transferts ; l'audit réel porte les deux `session.clipboard`, sans le texte.
- Le bouton « Copier » a réussi. Les captures fr-FR montrent AZERTY, « é » et « € » intacts.

ADR-0096 est mise en œuvre. `SCREEN_CLIPBOARD` reste éteint : l'allumer par défaut est la décision du propriétaire.

## 2026-11-13 — ADR-0071 : la touche Windows atteint le shell de la cible

Cause de l'écart « la touche Windows seule n'ouvre pas le menu Démarrer » (PR #101, #119) : le Client Info ne posait pas `INFO_ENABLEWINDOWSKEY` (0x00000100, MS-RDPBCGR 2.2.1.11.1.1), que FreeRDP et mstsc posent. Sans lui, Windows ne prend pas la touche pour la touche Windows, et Win+R tapait « r ».

`TestRDPWindows_ExtendedKeys` mesure désormais la part de l'écran que change chaque touche, au lieu d'une capture à juger.
- **Rouge d'abord** (PR #180, run 43439650707) : sur les cinq cibles, Ctrl+Échap change 41 à 42 % de l'écran (le menu s'ouvre, la mesure le voit) ; la touche Windows, 0,0 %.
- **Vert ensuite** (run 43444272056) : avec le drapeau, la touche Windows change 41 à 52 % de l'écran. La capture fr-FR montre le menu Démarrer ouvert.

## 2026-11-13 — ADR-0095 : une mise en page restée sans effet est redemandée

Sur #170 (2022, 32 bpp) puis #180 (console), `TestRDPWindows_Resize` a échoué une fois. Le diagnostic ajouté sur #170 dit, pour #180 : capacités reçues, 1 mise en page envoyée, 0 retenue par un canal fermé. Windows n'a pas suivi en 60 s, et le moteur ne redemandait jamais une taille déjà demandée. Juste après, la session du navigateur sur la même cible n'a reçu aucune image en 2 min. Cause côté Windows non établie : l'export de ses journaux (400 derniers événements RDP) ne remontait que trois minutes.

Correctif : redemander la même taille après 5 s, et ne rien demander quand le bureau a déjà la taille. Deux tests, trois mutations tuées. Il réduit l'écart sans prouver qu'il l'efface.

## 2026-11-13 — ADR-0090 : l'acquittement du Video Recorder avec un S3 sous TLS

`TestVideoRecorderAckLatency` accepte un S3 en HTTPS. L'autorité de confiance passe par `RECORDER_MEASURE_S3_CA_FILE` ; le HTTP clair n'est plus autorisé que pour le stockage de l'épreuve elle-même.

**Banc** : deux SeaweedFS 4.52 jetables sur le même hôte, l'un en HTTPS (autorité de test, certificat pour `127.0.0.1`), l'autre en HTTP clair ; un PostgreSQL 16 jetable. Quatre passages alternés à 1, 5 et 10 sessions.

**Résultat** (tableau dans ADR-0090) :
- partielles : aucun coût mesurable ;
- images clés : médiane de 0 à 50 ms de plus, 95ᵉ centile jusqu'à 0,47 s (0,32 s en clair), maximum jusqu'à 1,5 s (0,7 s) ;
- bruité d'un passage à l'autre.

**Hypothèse non vérifiée** : 4 connexions inactives par hôte côté client S3, donc de nouvelles poignées de main TLS à 5 et 10 sessions.

**Non mesuré** : le mTLS du compose, et un S3 distant.

## 2026-11-13 — `RDP_ENABLED` et `SCREEN_CLIPBOARD` allumés par défaut

Décision du propriétaire, le 13 novembre 2026 : « SCREEN_CLIPBOARD par défaut, RDP_ENABLED par défaut », une fois RDP et le presse-papiers prouvés contre les cinq Windows de la CI.
- **Code** : le Broker et le proxy écran lisent leurs interrupteurs par `switchFromEnv` (testé : absent vaut le défaut, `false` ferme, toute autre valeur arrête le service), avec le défaut à `true`. Le compose suit.
- **Ce qui ne change pas** : le presse-papiers ne s'ouvre que dans les sens qu'une politique accorde, refusés par défaut ; `RDP_ENABLED=false` ou `SCREEN_CLIPBOARD=false` ferment comme avant.
- **Non couvert par un test** : la valeur par défaut passée à `switchFromEnv` dans chaque `main`, vérifiée à la relecture ; les piles de test fixent ces variables explicitement.

## 2026-11-13 — Admin UI : l'écran distant ne piège plus le clavier (WCAG 2.1.2)

L'écran prenait toutes les touches, Tab compris (`preventDefault`) : une personne au clavier seul n'en sortait plus. Désormais :
- **Sortie** : Ctrl+Alt+Maj+Échap rend le clavier à la page, sur le premier bouton de l'écran. Échap n'est pas envoyé ; la perte du focus relâche tout sur la cible, comme avant. Échap seul part à la cible, comme toute touche. Le choix de la combinaison est renversable.
- **Présentation** : l'écran est une application (`role="application"`, « écran distant »), décrite par l'aide visible : comment saisir, comment sortir, et que le texte de la cible se lit par le panneau Presse-papiers.

Vérifié : 3 tests Vitest, 2 mutations tuées. **Reste** : l'image elle-même est illisible à un lecteur d'écran ; aucune reconnaissance de texte n'est prévue.


## 2026-11-13 — Synchronisation avec `main` (PR #186 et #189)

La branche `refactor/refactor-admin-ui` intègre `origin/main` jusqu'au commit
`8d8c486` (PR #186 et #189). Les trois ADR RDP ajoutés par #186 sont conservés
au statut **Proposé** : ADR-0099 (licence RDS), ADR-0100 (Kerberos/CredSSP) et
ADR-0101 (RDPGFX). Aucun de ces choix n'est adopté implicitement.

La correction d'accessibilité de #189 est intégrée dans `ScreenViewer` :
`Ctrl+Alt+Maj+Échap` restitue le clavier à la page sans transmettre Échap à la
cible, la perte du focus relâche les touches côté cible, et Échap seul reste
transmis comme une touche ordinaire. Le canvas expose `role="application"`,
une description accessible et une aide visible qui explique la saisie, la
combinaison de sortie et la lecture du texte par le panneau Presse-papiers.
Les indications sont traduites en français et en anglais. L'image reste
illisible par un lecteur d'écran ; aucune reconnaissance de texte n'est
prétendue.

Option C et les fonctionnalités UX livrées sont conservées, notamment les
packages partagés et les ressources i18n FR/EN. ADR-0073 reste
« Accepté, mise en œuvre en cours ».

Validation sur LT209227 : `make ui-test` passe (23 fichiers, 228 tests),
`npm run build -- --outDir /tmp/openbastion-admin-ui-refactor-build-main-6110754`
réussit (TypeScript, 222 modules), `npm audit --audit-level=high` signale
0 vulnérabilité, les contrôles de contraste clair/sombre et de couleurs
codées en dur passent, et `git diff --check` / `git diff --cached --check`
passent. Les tests Windows ne sont pas relancés localement.
## 2026-11-13 — CI Windows : le cas B se reproduit

Le cas B (cible perdue en cours de job), dit « non reproduit » le matin même (#178), est revenu à 18:44 UTC sur 2022 en 32 bpp (PR #185, run 43482811541, job 132083637113).
- `TestRDPWindows_Measure/whole-frames` passe, scène vidéo comprise.
- Le dernier export de Windows date de 10:43:49, heure de Windows, soit 18:43:49 UTC. 31 s plus tard, `partial-frames` ne reçoit aucune image, pas même au repos, puis « no key made a frame ».
- Toutes les épreuves suivantes du job : « reading X.224 connection confirm failed ».

**Ce que cela change** : 4 occurrences sur environ 210 jobs depuis le 11 novembre, toutes pendant `TestRDPWindows_Measure` ou juste après. Ce n'est pas un effet de #185 : le cas existait avant elle, et son propre changement s'est vérifié contre Windows dans le même passage. Ma conclusion « non reproduit » était prématurée : 0 sur 165 ne suffisait pas pour un phénomène de l'ordre de 2 %.

**Suite** : capturer l'écran de la machine Windows au moment de la perte (console de QEMU par dockur), et relever l'heure de la dernière image de la mesure.

## 2026-11-13 — Synchronisation avec `main` jusqu'à `d03756c` (PR #185)

La synchronisation intègre la décision et l'implémentation de `target_auth_failed` décrites ci-dessous, ainsi que les corrections du proxy écran et les tests associés. Le diagnostic du cas B de CI Windows conservé juste au-dessus reste inchangé ; la prochaine preuve attendue est toujours la capture de la console QEMU au moment de la perte.

## 2026-11-13 — ADR-0071 §12 : `target_auth_failed`, la cible a refusé les identifiants

Décision du propriétaire : « Oui, code dédié ». Le contrat écran gagne le code END 14, `target_auth_failed`, après les autres (leurs numéros sont figés par un test).
- **RDP** : `pkg/rdp` distingue `ErrTargetCredentialsRefused` quand la cible répond, dans le `errorCode` CredSSP, un NTSTATUS de refus des identifiants : 0xC000006D, 0xC000006A, 0xC0000064, 0xC0000071, 0xC0000072, 0xC0000193, 0xC0000224 ou 0xC0000234. Tout autre statut reste un échec CredSSP ordinaire.
- **VNC** : `vnc.ErrAuthentication`.
- **Relais** : il audite `session.target_auth_failed`, sans rien du secret, et purge le credential.
- **Admin UI** : « La cible a refusé les identifiants du compte : son secret dans le coffre est à vérifier. »
- **Prouvé** : tests à chaque étage, 6 mutations tuées. Contre Windows, `TestRDPWindows_CredSSP` exige désormais que le mauvais mot de passe soit reconnu comme tel (CI de la PR).

## 2026-11-13 — ADR-0101, incrément 1 : le canal graphique, ses capacités et ZGFX

- **Fait** (dans `pkg/rdp`, non branché au service) :
  - `GraphicsPipeline` annonce le pipeline graphique ;
  - le canal `Microsoft::Windows::RDS::Graphics` entre dans la liste fermée, avec une borne de 16 Mio par message ;
  - les capacités annoncées tiennent H.264 dehors et le cache à 16 Mo, et la confirmation est vérifiée ;
  - la décompression RDP 8.0 (ZGFX) est bornée et fuzzée.
- **Ajout au plan** : ZGFX n'était pas listé dans l'ADR, mais tout message de la cible en dépend, la confirmation comprise.
- **Mesuré contre FreeRDP 3** : la version 10.7 est confirmée ; 325 messages, 4,98 Mo, sans faute ; codec RemoteFX progressif (avec perte), qu'aucune capacité n'éteint.
- **Mesuré contre les cinq Windows** (CI de #194) :
  - les cinq confirment la version 10.6 avec nos drapeaux ;
  - images en ClearCodec (21 à 29 par session), plus 1 ou 2 en RemoteFX progressif, avec perte ;
  - cache très sollicité (727 à 1010 `CacheToSurface`), une `MapSurfaceToScaledOutput`.
- **Écart corrigé** : Windows pose `Sp = 2` sur les PDU DATA du canal graphique ; le champ n'est plus lu (MS-RDPEDYC le dit inutilisé).
- **Décision à prendre avant l'incrément 3** : que faire d'une image RemoteFX progressif, qu'aucune capacité n'éteint.
- **Mémoire** : 2,5 Mo d'historique par session au pipeline ouvert, plus un message de 16 Mio au plus en cours de réassemblage.

## 2026-11-13 — CI Windows : l'écran de la machine, à chaque passage

Pour trouver les causes de l'instabilité (cas B, machine perdue après la déconnexion, session sans image après un redimensionnement), la CI Windows prend à chaque passage une image de l'écran de la machine telle que QEMU la montre. Elle la prend sur la console VNC de QEMU, dans le conteneur dockur (port 5900, sans authentification, jamais publié). `vnc_snapshot.py`, en bibliothèque standard seulement, demande une image entière en Raw et l'écrit dans l'artefact sous `guest-screen.png`. Ce n'est pas `pkg/vnc`, qui refuse par principe tout VNC sans VeNCrypt. L'étape relève aussi, dans la ligne de commande de QEMU, où est son moniteur, et ne fait échouer aucun job.

**Premier essai** (run 43506332714) : le moniteur QEMU n'écoute pas sur TCP 7100 (« Connection refused »), et la liste des ports montre la console VNC sur 5900. D'où ce second essai. Le client est éprouvé contre un serveur RFB factice : pixels relus exacts.

## 2026-11-14 — CI : le schéma SBOM ne se télécharge plus

Le contrôle « Containers / Images — Trivy » de #194 a échoué sur un réseau coupé, pas sur une vulnérabilité :
- **Cause** : le schéma CycloneDX 1.7 copié dans `third_party/` renvoie à `spdx.schema.json`, que `jsonschema` téléchargeait depuis `cyclonedx.org` pendant le job (« Connection reset by peer »).
- **Correctif** :
  - les trois schémas auxquels il renvoie (`spdx`, `cryptography-defs`, `jsf-0.82`) sont copiés depuis la même révision amont (`6470e34`), à laquelle le schéma principal a bien l'empreinte déjà enregistrée ;
  - le script vérifie les quatre empreintes et résout toute référence depuis ces fichiers, par un registre sans téléchargement : une référence inconnue fait échouer le contrôle.
- **Prouvé** :
  - le test du script tourne derrière un proxy qui ne répond pas ;
  - un identifiant SPDX connu passe, un inconnu est refusé ;
  - contre-épreuve : derrière un proxy qui coupe les connexions, l'ancien script échoue exactement comme en CI.

## 2026-11-14 — ADR-0101, incrément 2 : surfaces, cache et trames ; RemoteFX progressif décidé

- **Décision, par délégation du propriétaire** (« choisis les options qui te semble les plus recommandées ») : une image en RemoteFX progressif sera décodée, et enregistrée telle qu'elle a été montrée. ADR-0070 tient entre ce que voit l'opérateur et ce que relit l'auditeur, mais plus à l'octet de la cible, comme à 16 bpp aujourd'hui. Elle est renversable ; ses alternatives sont dans ADR-0101.
- **Fait** : le compositeur (`pkg/rdp/graphics_surface.go`) dessine :
  - les surfaces, le remplissage, les copies et le cache ;
  - les fins de trame, avec leur acquittement.
- **Bornes** : 64 surfaces, 64 Mio de pixels, 4096 emplacements de cache et 16 Mio de cache.
- **Prouvé** :
  - 40 refus et un fuzzer ;
  - 20 mutations tuées ;
  - contre FreeRDP, 322 trames acquittées.
- **Contre les cinq Windows** (CI de #196) : aucune faute ; 6 à 9 trames dessinées et acquittées par session.

## 2026-11-14 — ADR-0101, incrément 3 : ClearCodec

- **Ordre revu, par délégation** : ClearCodec avant Planar. Windows n'envoie que ClearCodec et RemoteFX progressif ; Planar reste refusé tant qu'aucune cible ne l'envoie.
- **Fait** :
  - ClearCodec (`pkg/rdp/graphics_clearcodec.go`) : les calques résiduel, bandes et sous-codecs (brut et RLEX), les caches de V-bars, les glyphes et la séquence ;
  - le non compressé.
- **Lectures de FreeRDP** là où la spécification se tait : la suite RLEX inclusive, une palette d'une couleur à un bit, le curseur des petites V-bars qui revient à zéro.
- **Prouvé** : 40 refus, un fuzzer, 22 mutations tuées.
- **Contre les cinq Windows** (CI de #197) :
  - l'écran est juste, au rectangle NSCodec et au RemoteFX progressif près ;
  - un écart corrigé : une petite V-bar sans pixel, gardée comme un emplacement vide ;
  - NSCodec est employé par 4 cibles sur 5.

## 2026-11-14 — ADR-0101, incrément 3 bis : NSCodec dans ClearCodec

- **Fait** : le sous-codec 0x01 de ClearCodec (`pkg/rdp/graphics_nscodec.go`), avec ses plans bruts ou en séries et sa chrominance réduite ou sous-échantillonnée.
- **Couleur** : la conversion de FreeRDP (`nsc_decode`). Elle décale la chrominance avant de la lire comme signée, et n'inverse pas le rouge et le bleu. Deux lectures fausses l'ont précédée (orange en #198, vert en #199) ; la cause a été trouvée en rejouant les messages bruts de la CI (voir ADR-0101).
- ~~**À corriger à part**~~ (**corrigé le 21 novembre 2026**, voir plus bas) : le planar AYCoCg de l'ancien chemin (`decodeRDP6AYCoCg`) lit aussi l'octet comme signé avant le décalage, et n'inverse pas le rouge et le bleu, alors que FreeRDP (`prim_YCoCg.c`) et la spécification inversent. Il a été éprouvé contre Windows, peut-être seulement en ARGB (`ColorLossLevel` 0, où rien de cela ne joue). Aucune cible ne l'exerce encore.
- **Prouvé** : 18 refus, un fuzzer, 15 mutations tuées.
- **Contre les cinq Windows** (CI de #198) : les couleurs sont justes après l'inversion rouge-bleu.

## 2026-11-14 — ADR-0101, incrément 4 : RemoteFX progressif

- **Fait** : le décodeur (`pkg/rdp/graphics_progressive.go`), pour les premiers passages et les raffinements, avec les deux ondelettes inverses.
- **Référence** : FreeRDP 3.15, lu et non copié. La spécification ne donne ses algorithmes qu'en figures.
- **Prouvé** :
  - une trame réelle de FreeRDP, rejouée et épinglée par son empreinte, l'image vérifiée à l'œil ;
  - 23 refus, un fuzzer, 24 mutations tuées.
- **Éprouvé contre les cinq Windows**, et figé par une session Windows Server 2022 rejouée (`testdata/graphics/windows-2022`), qui pine aussi l'ondelette « Reduce-Extrapolate » et les raffinements.
- **Instabilités vues dans la CI de #199, sans lien avec son code** :
  - le test de la palette de commandes de l'Admin UI (« opens with Ctrl+K… », combobox introuvable) ;
  - le presse-papiers du moteur, qui n'a pas trouvé Notepad à l'écran ;
  - le presse-papiers en navigateur, dont le texte copié n'est pas revenu en 60 s.
- **CI de #199, premier passage** : le fond d'écran de Windows 2022 est enfin dessiné, en RemoteFX progressif. Une bande et le bloc du filigrane, tous deux en NSCodec, sont sortis verts ; c'est corrigé ci-dessus, dans la même PR.

## 2026-11-14 — ADR-0101, incrément 5 : le pipeline graphique au proxy, derrière `SCREEN_RDPGFX`

- **Fait** : `SCREEN_RDPGFX` (éteint par défaut). Les trames du pipeline arrivent au framebuffer du proxy comme des mises à jour bitmap, ce qui ne change rien pour le relais, l'enregistrement et les images partielles.
- **Prouvé** :
  - la session Windows rejouée à travers le moteur donne l'écran du compositeur au pixel près, chaque trame acquittée ;
  - contre FreeRDP, le codec complet suit les touches.
- **En attente** : la CI Windows de la PR (pipeline allumé puis éteint, octets comparés).
- **Reste** : la vérification en navigateur et l'enregistrement relu avec `SCREEN_RDPGFX`, puis la décision de l'allumer par défaut.


## 2026-11-14 — Remédiation P0 sécurité ADR-0003/0006/0008/0009/0010 (lot 1, local/non fusionné)

- Travail isolé dans `/tmp/openbastion-p0-remediation`, branche `fix/p0-security-adr-0003-0010`, basée sur `origin/main` (`1ab59f6`). Les worktrees `refactor/refactor-admin-ui` et `feat/rdpgfx-engine` sont restés propres et inchangés.
- SSH : `ssh.PasswordCallback` ne matérialise le `string` qu'au handshake ; le callback est libéré et le buffer source purgé dès le retour de `ssh.NewClientConn`. `Credential.Purge` est également garanti à la sortie du codec. Limite documentée : l'API `x/crypto/ssh` impose une copie `string` temporaire, non effaçable explicitement avant GC.
- RDP/VNC : `relayScreen` purge le credential dès le retour réussi de `ScreenCodec.Open` / `ClipboardCodec.OpenWithClipboard`, et également à la sortie en erreur. Les contrats `Codec`, `ScreenCodec` et `ClipboardCodec` interdisent de conserver une copie après authentification.
- Tests négatifs : identité `agent` refusée sur Vault (`fetch-credential`, `authorize-scope`), Audit (`emit-event`) et Video Recorder gRPC (ingestion, lecture, readiness). `mtlstest.Standard` est dérivé de `pki.StandardServices`. Tests de couverture ajoutés pour les routes Authentication et Audit.
- Attribution d'audit : `emitter` est déjà dérivé du certificat mTLS (ADR-0027) ; `actor_id` demeure l'acteur humain fourni par un service autorisé. Cette distinction et le risque d'un service émetteur compromis sont documentés dans `docs/security/known-limitations.md`.
- Écarts toujours ouverts : secrets arbitraires dans arguments/éditeurs/champs RDP-VNC pouvant apparaître dans les enregistrements ; aucun parcours d'injection contrôlée n'est livré. La revue post-incident break-glass n'est pas implémentée. Les matrices complètes T-01/T-03/T-05/T-06 restent à produire.
- Validation réussie : `make build vet test` ; `go test -race -count=1 ./pkg/proxycore` ; `go test -race -count=1 ./services/proxy/ssh-proxy/...` ; tests du module Video Recorder ; `git diff --check`. Les outils Protobuf ont été installés sous `/tmp/openbastion-p0-tools` uniquement.
- Contre-épreuve rouge sur un worktree détaché de `1ab59f6` : `TestServeScreen_DecodesAndRelaysBoundedOperatorInput` échoue avec « screen credential remained in memory after target authentication » ; `TestSSHCodec_PurgesCredentialAfterTargetAuthenticationWhileSessionRemainsActive` échoue avec « credential remained in memory after target authentication ». Sur la branche de remédiation, les deux passent sous `-race`.
- `make test-integration` complet : **échec par timeout global de 300 s** sur `TestLDAPFlow_AnActiveDirectoryUserLogsIn_NestedGroupsCount_ADisabledAccountIsRefused`, pendant `docker build -q -t openbastion-test-samba ...` ; aucune assertion de remédiation P0 n'a échoué. Les parcours `ApprovalFlow`, `BreakGlassApproval`, `BreakGlassDiscovery`, `BreakGlass`, `BreakGlassQuota`, `AuditBounds`, `AuditLogin`, `FullFlow`, `GatewayFlow`, `HostCertFlow` et `HostKeyFlow` exécutés avant ce blocage ont réussi.
- Parcours d'intégration P0 ciblés : `go test ./test/integration -run '^(TestRecordOrRefuse|TestRecordingFlow|TestMTLS_TheWholeProduct|TestSSHFlow)' -v -count=1 -timeout=240s` : **PASS, 57,7 s**. Cela couvre le refus fail-closed à la panne du recorder, l'enregistrement/relecture (le mot de passe sudo est absent), les attaques mTLS et le flux SSH réel.
- Aucun test Windows (`RDP_WINDOWS`, `RDP_INTEROP`) ni pile Docker Compose (`COMPOSE_TEST`) n'a été activé. Les tests PostgreSQL ont été ignorés faute de `TEST_DATABASE_URL` ; le build d'image Samba de test a été tenté par la suite d'intégration complète et a provoqué le timeout. Aucun ADR accepté modifié ; aucun push, PR ou merge effectué ; aucune branche supprimée.


## 2026-11-14 — Lot 2 ADR-0097 : saisie de secret SSH et contrat MFA step-up (en cours, non livré)

- Worktree isolé : `/tmp/openbastion-lot2`, branche `fix/recording-secret-redaction`, base `cc7c22f` (merge PR #203). Les worktrees RDP et Admin UI ne sont pas touchés.
- Le codec SSH et `pkg/proxycore` disposent maintenant d'une injection locale qui contourne le flux opérateur enregistré, sérialise la saisie avec l'entrée ordinaire, écrit un marqueur non secret, exige l'acquittement de l'audit et du recorder avant frappe et purge le buffer. Tests ciblés et tests `-race` SSH/proxycore réussis avant la présente étape ; `make build vet` a réussi avec les outils Protobuf déjà présents dans `/tmp/openbastion-p0-tools/bin`.
- Ce branchement n'est pas exposé comme fonctionnalité utilisateur : le callback de session n'est pas encore relié à un parcours d'autorisation/step-up complet. Aucune route publique n'a été ajoutée.
- Contrat préparatoire ajouté : `docs/security/secret-injection-step-up-contract.md`. Il définit le challenge MFA lié à l'acteur/session/compte/protocole/action, un grant opaque stocké sous empreinte SHA-256, sa consommation atomique à usage unique, les règles de mTLS, les vérifications Broker/Authorization, l'ordre Audit → Recorder → frappe et les tests négatifs/concurrents attendus.
- Décision de conception importante : le parcours B (secret fourni par l'opérateur) ne doit pas être relayé en clair par la Gateway ou le Broker, car cela violerait l'invariant ADR-0003. Il reste bloqué jusqu'à un canal navigateur → proxy chiffré de bout en bout, avec décision cryptographique dédiée. Aucun fallback presse-papiers.
- Non fait à ce stade : migration PostgreSQL des grants, challenge/verify/consume Authentication, client mTLS Broker → Authentication, vérification de session et Authorization au Broker, émission de scope Vault, routage de commande vers l'instance proxy active, intégration UI, VNC/RDP. Aucune API d'injection n'est utilisable.
- Pas de commit, push ou PR ; aucun test Windows local.


### 2026-11-14 — ADR-0097, incrément 1 : stockage des grants MFA d'action

- Migration additive Authentication `008_mfa_action_grants.sql` : empreinte SHA-256 comme clé primaire, acteur/session/compte/protocole/action, expiration et date de consommation ; aucune valeur brute du grant n'est stockée.
- Contrat de domaine `MFAActionGrant` et `MFAActionGrantRepository` ; validation stricte du hash (32 octets), des champs obligatoires, des protocoles SSH/VNC/RDP et des actions `secret:inject` / `secret:paste`.
- Magasin mémoire : consommation compare-and-swap sous mutex. PostgreSQL : `UPDATE ... WHERE consumed_at IS NULL AND expires_at > ... AND contexte exact RETURNING`, atomique entre réplicas.
- Tests ajoutés : expiration, rejeu, substitutions d'utilisateur/session/compte/protocole/action, et 32 consommateurs concurrents (un seul gagnant). `go test -race -count=1 ./services/access/authentication/internal/domain ./services/access/authentication/internal/infrastructure` et `go vet` : PASS.
- Limite de validation : `TEST_DATABASE_URL` n'est pas défini ; les sous-tests PostgreSQL ont été explicitement ignorés. La sémantique PostgreSQL est donc implémentée mais pas encore éprouvée sur une base réelle dans cette session.
- Toujours non implémentés : émission aléatoire du grant après preuve MFA, challenges d'action, vérification TOTP/WebAuthn step-up, consommation via mTLS Broker, et orchestration Vault/proxy.

- Vérification globale après l'incrément 1 : `make test` PASS (tous les packages unitaires du monorepo, 56,65 s). `go test -race` Authentication Infrastructure et `go vet` ciblé PASS ; `make build vet` avait également passé avant le dernier raffinement du type de binding, puis les tests monorepo ont recompilé le code final. `git diff --check` PASS.
- Aucun test Windows exécuté localement. Aucun test PostgreSQL réel : `TEST_DATABASE_URL` absent. Aucun commit, push ou PR.


## 2026-11-14 — ADR-0097, incrément 2 : défis MFA d'action Authentication (en cours, non livré)

- Authentication : modèle `MFAActionChallenge` distinct des défis de login ; défi lié à `user_id`, `session_id`, `account_id`, `protocol`, `action`, facteurs autorisés, session WebAuthn, compteur d'essais et échéance. Seule l'empreinte SHA-256 du défi est stockée.
- Migration additive `009_mfa_action_challenges.sql`. Magasins mémoire et PostgreSQL : lecture, incrément d'essais, suppression après 5 échecs, consommation atomique d'un défi. `008_mfa_action_grants.sql` garde l'empreinte du grant ; consommation `UPDATE ... WHERE ... consumed_at IS NULL AND expires_at > ... RETURNING`.
- Application : `StartMFAActionStepUp` ne propose que les facteurs enrôlés ; les rôles stricts ne peuvent pas utiliser TOTP. `VerifyMFAActionStepUp` vérifie TOTP (étape consommée par CAS) ou WebAuthn (vérificateur RP/origin existant), consomme le défi, écrit l'audit avant de rendre un grant opaque de 32 octets, valable 30 secondes. Aucun JWT de connexion n'est émis.
- `ConsumeMFAActionGrant` vérifie le même contexte, consomme atomiquement le grant et écrit l'événement d'audit avant de retourner le succès. Un grant rejeté pour mauvais contexte n'est pas brûlé ; rejeu, expiration, challenge rejoué et changement de session sont refusés.
- Trois routes HTTP/JSON internes : `/auth/v1/internal/action-step-up/start`, `/verify`, `/consume`. `CallerRules()` réserve toutes les routes à `session-broker`; tests refusent explicitement Gateway et SSH Proxy. Les réponses challenge/grant sont `Cache-Control: no-store`.
- Contrat Protobuf ajouté : `proto/authentication/v1/action_step_up.proto`, messages et RPC Start/Verify/Consume ; `make proto-gen proto-lint` PASS. Contrat documenté dans `docs/api/grpc/README.md`, modèle SQL dans `docs/architecture/data-architecture.md`, identités et limites actualisées.
- Tests Authentication : `go test -count=1 ./services/access/authentication/internal/domain ./services/access/authentication/internal/application ./services/access/authentication/internal/infrastructure ./services/access/authentication/internal/interfaces ./services/access/authentication/cmd/authentication` PASS. Ils couvrent TOTP, WebAuthn strict, non-enrôlé, mauvais facteur, expiration, binding session, grant non-JWT, consumption/rejeu, 32 consommateurs concurrents, 5 essais et audit fail-closed.
- PostgreSQL : tests d'infrastructure se skippent sans `TEST_DATABASE_URL` ; aucune base réelle n'a encore validé les migrations 008/009 et les CAS SQL. `Makefile` et `.agents/settings/postgresql.yaml` incluent les deux tables dans les TRUNCATE dédiés.
- Non implémenté : client mTLS du Session Broker, route opérateur Gateway/Broker, validation de session/compte et Authorization au Broker, intégration Vault/proxy, UI. Les routes Authentication sont présentes mais aucune injection utilisateur ne fonctionne de bout en bout.
- Le parcours B reste bloqué : aucun secret opérateur ne traverse la Gateway/Broker en clair ; canal E2E navigateur → proxy à concevoir dans un ADR dédié.
- `git diff --check` PASS au dernier contrôle ; pas de commit, push ou PR ; aucun test Windows local.


### Validation complémentaire PostgreSQL 16 — incrément 2

- Le conteneur de mesure `ob-measure-pg` n'exposait pas de port hôte. Une base isolée `openbastion_stepup_test` a été créée dans ce conteneur, sans toucher à la base `measure` ni exécuter `make test-postgres` (qui effectue des TRUNCATE).
- `TEST_DATABASE_URL` pointait uniquement vers cette base dédiée ; les migrations Authentication 1 à 9 se sont appliquées.
- `go test -v -count=1 ./services/access/authentication/internal/infrastructure -run '^TestMFAAction(Grant|Challenge)_'` : PASS, y compris les sous-tests PostgreSQL.
- Même sélection sous `-race` : PASS ; PostgreSQL confirme un seul gagnant sur 32 consommateurs concurrents, pour le grant comme pour le challenge.
- Suite complète `go test -race -count=1 ./services/access/authentication/...` avec la base dédiée : PASS.
- La base dédiée est conservée dans le conteneur `ob-measure-pg` pour les prochaines validations ; aucun secret de connexion n'a été écrit dans le dépôt.

### Vérification finale du lot 2 / incrément 2

- `PATH=/tmp/openbastion-p0-tools/bin:$PATH make build vet` : PASS.
- `PATH=/tmp/openbastion-p0-tools/bin:$PATH make test` : PASS sur tous les packages du monorepo ; ce passage n'avait pas `TEST_DATABASE_URL`, donc les tests PostgreSQL ont été validés séparément ci-dessus sur la base dédiée.
- `TEST_DATABASE_URL=<base dédiée> go test -race -count=1 ./services/access/authentication/...` : PASS, tests PostgreSQL compris.
- `buf lint`, `gofmt` sur tous les fichiers Go modifiés et `git diff --check` : PASS.
- Aucun test Windows local. Aucun test d'intégration multi-services pour le parcours step-up ; le client mTLS Broker et l'orchestration restent non branchés. Aucun commit, push ou PR.

### 2026-11-14 — ADR-0097, incrément 3 : client mTLS Session Broker → Authentication

- Ajout du port applicatif `MFAActionClient` et de ses DTO dans Session Broker ; l'adaptateur HTTP `MFAActionClient` implémente `start`, `verify`, `consume` sans dépendance de l'application vers l'infrastructure.
- `cmd/session-broker` lit `AUTHENTICATION_URL` (défaut interne `127.0.0.1:8086`) et construit le client via `rt.Client(mtls.Peer{..., Service: mtls.Authentication})` : l'identité appelante est donc le certificat `session-broker`, et le pair est épinglé comme `authentication`.
- Le client borne les réponses à 1 Mio, refuse les statuts non 200, les réponses incomplètes et les données JSON supplémentaires ; les corps d'erreur du service distant ne sont jamais reflétés dans les erreurs locales.
- Tests ciblés du client couvrent les trois chemins, la liaison acteur/session/compte/protocole/action, le transfert du facteur et du grant, l'ordre des opérations et le refus fail-closed sans fuite du diagnostic upstream.
- Validation : `go test ./services/access/session-broker/internal/infrastructure -run MFAAction -count=1` PASS ; `go test ./services/access/session-broker/... -count=1` PASS après correction des tags JSON du contrat de réponse.
- **Limite** : seul le client mTLS est câblé. Les use cases Broker qui vérifient session active + propriétaire + Authorization, l'exposition Gateway, la consommation du grant au moment d'une action proxy, le scope Vault et la frappe effective ne sont pas implémentés. Aucune injection utilisateur n'est disponible. Le parcours B reste interdit jusqu'au canal E2E navigateur → proxy.

### 2026-11-14 — ADR-0097, incrément 4 : use cases step-up côté Session Broker

- À la fin de l'incrément 4, start/verify/consume étaient des méthodes applicatives distinctes. À l'incrément 5, verify et consume ont été consolidées dans `InjectVaultSecretWithStepUp` et les méthodes retournant le grant ont été supprimées afin qu'il ne quitte jamais la portée locale du flux d'injection.
- Le Broker reconstruit le binding à partir de l'identité Gateway vérifiée et de la session persistée : seul le demandeur, sur une session active et non expirée, peut agir ; compte et protocole proviennent exclusivement du stockage.
- Chaque appel vérifie Authorization sur une ressource séparée et exacte : `secret:inject:account:{id}` / `secret:inject` ou `secret:paste:account:{id}` / `secret:paste`. Le refus est audité et fail-closed ; une panne Authorization est indisponible, jamais autorisée.
- Le grant reste un DTO interne au Broker. Sa consommation revalide session et politique. Le futur orchestrateur devra enchaîner consommation et commande proxy sans exposer le grant à Gateway/UI.
- Tests applicatifs couvrent la reconstruction du binding, l'autorisation compte/action, non-demandeur, politique refusée avec audit, session expirée et transmission/consommation du grant.
- **Toujours non livré** : aucun endpoint Gateway/Broker, aucun scope Vault d'injection, aucune route de commande proxy ni enchaînement transactionnel consume-grant → proxy. Pas d'injection utilisateur. Le parcours B reste interdit jusqu'au canal chiffré E2E navigateur → proxy.

- Validation globale après les incréments 3 et 4 : `PATH=/tmp/openbastion-p0-tools/bin:$PATH make build vet test` PASS sur l'ensemble du monorepo (69 s au second passage) ; `go test -race ./services/access/session-broker/... -count=1` PASS ; `go vet ./services/access/session-broker/...` PASS ; `git diff --check` PASS. Aucun test Windows local. Aucun parcours multi-services réel du step-up ni injection cible de bout en bout.

### 2026-11-14 — ADR-0097, incrément 5 : parcours A Vault → proxy SSH → session enregistrée

- Session Broker : nouveau use case `InjectVaultSecretWithStepUp` qui n'expose jamais le grant. Ordre : vérifier MFA → recharger session et Authorization → consommer le grant → créer un scope Vault 15 s lié à session/compte/proxy → envoyer uniquement le scope au proxy. Si la consommation MFA échoue, ni Vault ni proxy ne sont appelés. Le protocole est limité à SSH tant que VNC/RDP n'ont pas leur `SecretTyper` intégré.
- Routage HA : amendement ADR-0046. `ProxyPool` utilise le rendezvous hashing SHA-256 sur session ID + nom stable d'instance. Toutes les répliques Broker, même avec ordre de configuration différent, choisissent la même instance. Aucun failover d'établissement/injection vers un autre proxy ; une instance propriétaire indisponible signifie refus. La révocation continue d'interroger toutes les instances en parallèle.
- SSH Proxy : `POST /internal/v1/inject-vault-secret` est réservé au mTLS `session-broker`. Le corps transporte seulement session ID, account ID et scope à usage unique. Le proxy vérifie un shell interactif actif et non ambigu, lie l'opération au contexte d'annulation du relay, récupère le credential directement auprès du Vault via mTLS `ssh-proxy`, compare cible et compte utilisateur, puis exige audit préalable `session.secret_injection_started` + marqueur Command Recorder strict « injection requested » avant la frappe SSH directe, suivi d'un événement résultat `session.secret_injected`/`session.secret_injection_failed`. Le presse-papiers et le flux enregistré ordinaire ne reçoivent pas le secret. Si l'audit final échoue après la frappe, l'issue cible peut être ambiguë ; l'événement préalable reste durable et une vérification manuelle est nécessaire avant nouvelle tentative.
- Le registre refuse les sessions à plusieurs shells actifs pour éviter une destination ambiguë ; une fois qu'il ne reste qu'un shell, l'injection redevient possible. La session annulée ne consomme pas le scope. Les buffers de credential et le corps JSON Vault sont bornés et purgés.
- Contrat Protobuf `ProxyControl.InjectVaultSecret` ajouté et code généré (`buf generate`), routes/identités documentées dans `docs/api/grpc/README.md`, `docs/security/secret-injection-step-up-contract.md`, `known-limitations.md`, ADR-0046 et ADR-0097.
- Tests ciblés : Session Broker, proxy pool (routage déterministe multi-réplicas, ordre d'instances différent, pas de failover), SSH Proxy (route mTLS, session inactive/ambiguë/annulée, cible Vault, audit/recording/typing, purge), et client Vault borné.
- Limites restantes : pas de routes Gateway/Broker publiques ou UI ; pas de `SecretTyper` VNC/RDP ; pas de canal E2E navigateur → proxy pour le parcours B ; intégration réelle multi-services/CI à valider. Aucun commit/push/PR.

- Validation finale de l'incrément 5 : `PATH=/tmp/openbastion-p0-tools/bin:$PATH buf lint` PASS ; `go test -race ./pkg/proxycore/... ./services/access/session-broker/... ./services/proxy/ssh-proxy/... -count=1` PASS ; `go vet` sur ces trois périmètres PASS ; `PATH=/tmp/openbastion-p0-tools/bin:$PATH make build vet test` PASS sur tout le monorepo (117 s) ; `git diff --check` PASS. Aucun test Windows local. Les tests sont unitaires/HTTP in-process ; aucun test multi-services sur processus réels n'a encore été exécuté.

### 2026-11-14 — CI #204 : correction des contrats internes et de l'intégration multi-proxy

- Le premier run GitHub Actions `43635411671` (commit `e18704d`) a révélé trois écarts dans le job d'intégration, alors que Go/build/vet/unit, `-race`, frontend, sécurité, Trivy, version et DCO étaient verts.
- `TestContract_EveryInternalRouteCarriesTheFieldsOfItsProtoMessage_OrSaysWhyNot` : le client d'audit SSH émet désormais `details` pour l'injection de secret ; l'ancienne déclaration `protoOnly` était obsolète. Correction de la divergence et ajout des paires contractuelles pour les DTO MFA start/verify/consume et l'injection proxy, avec explication des champs `RequestContext` omis car l'identité mTLS fait autorité.
- `TestContract_NoInternalJSONStructEscapesTheTable` : les DTO du nouveau parcours step-up n'étaient pas inscrits au tableau de contrats ; les payloads anonymes du client MFA sont devenus des types nommés et sont liés aux messages Protobuf correspondants. Les clés des détails d'audit sont des constantes afin que le contrôle des map literals ne soit pas contourné.
- `TestProxyInstances_ATicketIsIssuedByOne_AndEndingASessionCutsItOnAll` : l'ancien test supposait le round-robin et le failover vers une autre instance, alors que l'addendum ADR-0046 impose désormais une affinité rendezvous stable et un refus fail-closed si le propriétaire est indisponible. Le test réel ouvre deux tickets sur la même instance, vérifie qu'un ticket est refusé sur l'autre, et arrête/reprend l'instance propriétaire avant de retenter la terminaison.
- Contre-vérifications locales : les deux tests de contrat passent ; `TestProxyInstances_ATicketIsIssuedByOne_AndEndingASessionCutsItOnAll` passe sur processus réels (25,8 s). La suite d'intégration complète sans base est en cours ; le job PostgreSQL 16 du run #204 est encore en cours. Le run initial conserve son échec historique ; un nouveau run sera nécessaire après le commit correctif.
- Suite d'intégration complète locale, sans `TEST_DATABASE_URL` : `GOWORK=$PWD/go.work go test -v ./test/integration/... -count=1 -timeout=900s` : **PASS, 610,94 s**. Les tests PostgreSQL explicitement conditionnés par `TEST_DATABASE_URL` ont été ignorés ; le job PostgreSQL GitHub Actions du premier run a lui aussi échoué sur les mêmes tests de contrat et d'affinité, et non sur une assertion SQL distincte.


### 2026-11-14 — ADR-0097, incrément 6 : routes Gateway/Broker et parcours A multi-processus

- Gateway : `POST /sessions/{id}/secret-injection-step-up` et `POST /sessions/{id}/secret-injection`, authentifiés par bearer token, soumis au même seau de débit que les actions de session et avec `Cache-Control: no-store` sur succès et erreurs. Le challenge exige un corps vide ; la preuve accepte uniquement challenge/facteur/TOTP/WebAuthn. Les champs inconnus (acteur, rôles, compte, credential, grant, scope) sont refusés. L'acteur et les rôles sont reconstruits depuis le jeton vérifié.
- Session Broker : routes accessibles uniquement au certificat mTLS `api-gateway` (la règle `/sessions/` reste la liste blanche). Le Broker reconstruit compte/protocole depuis la session persistée, fixe `secret:inject`, revalide demandeur/session/Authorization, puis garde grant et scope dans le flux interne. La réponse finale est `204` sans corps ; les erreurs sont génériques et ne relaient pas les diagnostics des dépendances.
- OpenAPI et contrat interservices mis à jour ; les tests vérifient les champs autorisés, l'identité forgée, les appelants mTLS refusés, l'absence de grant/scope dans les réponses, TOTP/WebAuthn et le débit partagé.
- Test sur processus réels `TestSecretInjectionFlow_VaultCredentialIsTypedButNotRecorded_AcrossRealProcesses` : **PASS, 39,57 s** au dernier passage. Il enrôle TOTP, ouvre une session SSH, confirme l'action, injecte le credential Vault, constate le marqueur plutôt que le secret dans le Command Recorder, vérifie les journaux et la chaîne d'audit.
- Correctif du test flaky `TestSSHCodec_InjectsSecretOutsideOperatorRecording` : l'ancienne attente s'arrêtait dès que le secret arrivait à la cible et pouvait inspecter les lignes avant que la commande opérateur sérialisée suivante (`id`) ait été relayée. L'attente observe désormais la fin du lot ordonné ; le test ciblé passe 30 exécutions consécutives. Aucun changement à la sérialisation de production.
- Tests `-race` des interfaces Session Broker, Gateway et SSH codec : **PASS**. Après le dernier durcissement de lecture du corps vide, `make build vet test` : **PASS, 118,96 s** ; `buf lint` : **PASS** ; `git diff --check` : PASS. Aucun test Windows local.
- CI PR #204 run `43637732122` : tous les jobs sont verts sauf PostgreSQL 16 / unit avec DB. Le log établit la cause : le même test d'ordre SSH ci-dessus, pas une erreur PostgreSQL ni une migration. Le correctif du test n'est pas encore poussé ; relancer la CI après le commit.
- Limites : UI non raccordée ; injection toujours SSH interactif seulement ; aucun `SecretTyper` VNC/RDP ; parcours B interdit jusqu'à l'ADR et au canal chiffré E2E navigateur → proxy.

## 2026-11-15 — ADR-0111, incrément 2 : timeline des événements dans l'Admin UI

- La page de relecture charge `GET /sessions/{id}/recording/video/events` indépendamment des segments d'images. Les marqueurs restent des métadonnées latérales et ne consomment aucun numéro de séquence vidéo.
- La timeline présente uniquement le type d'événement autorisé `secret_injection_started`, la référence du compte, le protocole et l'heure. Le libellé dit explicitement « demandée » : le marqueur prouve une tentative, pas une réussite ; le résultat reste dans l'audit de session.
- Pagination de 100 événements, curseur opaque contrôlé, plafond navigateur de 1 000 événements et détection des curseurs répétés. En cas d'échec de lecture des événements, la relecture des images reste disponible et l'interface signale séparément l'indisponibilité des marqueurs.
- Tests ajoutés : affichage et synchronisation avec l'image courante, pagination, refus API sans bloquer la vidéo. `npm --prefix web/admin-ui test` : **PASS, 232 tests / 23 fichiers** ; `npm --prefix web/admin-ui run typecheck` : **PASS** ; `npm --prefix web/admin-ui run build` : **PASS** ; `git diff --check` : **PASS**.
- Limite : aucun événement ne sera visible tant que l'injection Vault VNC/RDP n'émettra pas son marqueur depuis le proxy ; cette intégration reste le prochain incrément technique d'ADR-0097.
- Branche isolée : `feat/video-replay-timeline-events`, worktree `/tmp/openbastion-video-timeline-events`. Aucun commit, push, PR ou merge effectué à ce stade.


## 2026-11-15 — ADR-0097 incrément 6 : frappe Unicode VNC/RDP et injection Vault dans le proxy écran

- Ajout du port `proxycore.SecretInputRegistrar`; `relayScreen` enregistre le typer uniquement pour une session qui implémente `SecretTyper` et dont le recorder implémente `SecretInputRecorder`. L'enregistrement utilise l'identité cible capturée avant purge et est retiré à la fin du relay.
- VNC : `WithExclusiveInput` prend le même `writeMu` que l'entrée opérateur ; `TypeSecret` envoie des keysyms Unicode en paires down/up. RDP : le même contrat utilise `inputMu` et `TS_UNICODE_KEYBOARD_EVENT` avec UTF-16, paires press/release et surrogate pairs. Les deux chemins n'utilisent pas le clipboard.
- Ajout de `rdp-vnc-proxy/internal/infrastructure/SecretInputRegistry` : session active unique, protocole VNC/RDP, contexte de relay, vérification exacte cible hôte/utilisateur, scope Vault à usage unique et purge du credential. Les sessions absentes ou ambiguës sont refusées avant fetch.
- Ajout `POST /internal/v1/inject-vault-secret`, `Cache-Control: no-store`, corps JSON strict, allowlist mTLS `session-broker` uniquement. Le Broker existant route déjà VNC/RDP vers le pool screen par affinité déterministe : aucune modification de routeur requise.
- L'audit screen implémente les événements `session.secret_injection_started`, `session.secret_injected` et `session.secret_injection_failed`, sans valeur de secret. `VideoRecorderClient` n'accepte que la source Vault et attend l'accusé durable du marqueur avant frappe.
- Tests ciblés exécutés avec `go test -count=1` : `pkg/proxycore`, `pkg/vnc`, `pkg/rdp`, `rdp-vnc-proxy/internal/engine`, `internal/infrastructure`, `internal/interfaces`, `cmd/rdp-vnc-proxy` — PASS. Les mêmes packages passent sous `go test -race -count=1` ; `go vet` passe sur les packages concernés ; `buf lint` et `make build` passent sur le workspace complet.
- Génération Protobuf locale nécessaire pour compiler le module (les artefacts Go sont ignorés par Git) : `buf generate` exécuté avec les outils installés via `make proto-tools`; aucun artefact généré ajouté au commit.
- **Tests terrain ajoutés mais non exécutés localement** : `pkg/vnc/real_target_test.go` envoie une saisie Unicode à une cible TigerVNC configurée ; `TestRDPWindows_SecretTyperUnicode` vérifie `café` dans le fichier Notepad relu via le partage Windows et s'exécute dans la matrice Windows CI existante. Le poste local ne lance pas de Windows ; attendre les résultats CI.
- **Limites restantes** : test de bout en bout MFA → Broker → proxy → Vault → Video Recorder → target → Audit pour VNC/RDP, interface UI de saisie, et revue de menace ciblée avant activation de la fonctionnalité en production.
- Branche isolée `feat/vnc-rdp-secret-typer`, worktree `/tmp/openbastion-vnc-rdp-secret-typer`. Aucun commit, push, PR ou merge à ce stade.


## 2026-11-15 — ADR-0097 incrément UI : saisie du secret Vault depuis le détail de session

- Branche isolée : `feat/admin-ui-vault-secret-injection`, worktree `/tmp/openbastion-admin-ui-vault-secret-injection`, créé depuis `origin/main` après fusion de la PR #208. Le worktree `main` et les autres tâches n'ont pas été modifiés.
- `SessionDetail` expose l'action uniquement pour les sessions actives ; le composant filtre aussi les protocoles SSH/VNC/RDP. Le compte lié est affiché en lecture seule ; l'UI n'envoie jamais `account_id`, le Broker le dérive de la session persistée.
- Parcours : avertissement/confirmation opérateur → `POST /sessions/{id}/secret-injection-step-up` sans corps → facteur MFA réellement proposé → `POST /sessions/{id}/secret-injection` avec seulement `challenge` + preuve TOTP ou assertion WebAuthn. Le code TOTP est vidé du champ avant l'envoi ; l'assertion WebAuthn utilise `navigator.credentials.get`. Aucun secret Vault, grant MFA ou scope Vault n'est reçu, affiché, persisté ou copié dans le navigateur.
- Garde-fous UI : action masquée pour session inactive ou protocole non pris en charge ; annulation sans appel réseau ; challenge limité à 120 s et vérifié avant l'envoi ; refus si facteur absent ou options WebAuthn invalides ; pas de downgrade vers TOTP si le serveur ne propose que WebAuthn ; refus API affiché sans réessayer automatiquement. Le serveur reste l'autorité pour propriété de session, Authorization, MFA, expiration et relay actif.
- L'avertissement rappelle que la connexion cible doit être ouverte et que le focus doit être placé sur un champ masqué ; l'UI ne prétend pas détecter le focus ni masquer un champ distant. Un champ cible non masqué peut exposer la saisie dans la capture.
- OpenAPI corrigé pour refléter SSH/VNC/RDP et la propriété « aucun credential côté navigateur ». Le contrat step-up, les limitations de sécurité et le backlog ont été actualisés ; ADR-0097 accepté n'a pas été réécrit.
- Tests ajoutés : action absente pour session inactive/protocole sans typer ; annulation sans challenge ; payload TOTP exact sans secret ni compte ; effacement du TOTP après succès et refus ; WebAuthn only ; absence d'options WebAuthn refusée sans downgrade ; expiration locale sans POST de preuve ; erreur 403 fail-closed ; présence du bouton dans le parcours Sessions. `SecretInjection.test.tsx` : **7 tests PASS** ; `features.test.tsx` + `SecretInjection.test.tsx` : **39 tests PASS**.
- `make ui-test ui-build` final : **PASS**, 24 fichiers / **239 tests** ; tokens contrast clair/sombre et contrôle des couleurs : PASS ; build icônes : PASS ; `tsc --noEmit` et Vite build : PASS. La suite ciblée `SecretInjection.test.tsx` passe **7/7**. Un premier run global parallèle avait un échec isolé du test de raccourci dans `preferences.test.tsx` ; ce test passe isolément et le rerun global complet passe **239/239**.
- OpenAPI `yaml.safe_load` : PASS ; `git diff --check` : PASS. Aucun changement de dépendance. Aucun test Windows local, aucune cible TigerVNC réelle, aucun test E2E multi-processus MFA → Broker → proxy écran → Vault → Recorder → Audit exécuté dans cet incrément.
- **Limite restante** : l'UI est câblée au contrat public, mais la frappe réelle VNC/RDP avec navigateur contre TigerVNC/Windows et le parcours multi-processus restent à valider ; le parcours B reste interdit sans canal E2E chiffré navigateur → proxy. Incrément livré sur la branche isolée avec commit DCO signé ; PR de revue associée, sans fusion automatique.


## 2026-11-15 — ADR-0097 incrément 8 : E2E multi-processus VNC/RDP et admission Broker

- Branche isolée : test/secret-injection-multiprocess-e2e ; worktree /tmp/openbastion-secret-injection-multiprocess-e2e, créé depuis origin/main après PR #209. Aucun changement sur le checkout principal ou les autres worktrees.
- Le test Broker a révélé un écart réel : authorizedSecretAction refusait tout protocole autre que SSH, alors que le proxy écran et le routage prenaient déjà en charge VNC/RDP. La garde autorise désormais explicitement SSH, VNC et RDP, et refuse tout autre protocole. Le test vérifie les familles de proxy : SSH → ssh-proxy ; VNC/RDP → rdp-vnc-proxy.
- VNC : scénario multi-processus avec mTLS, PostgreSQL dédié, enrôlement TOTP, session propriétaire, refus d'un autre acteur, refus d'une preuve TOTP invalide, injection Vault et comparaison exacte de la séquence Unicode de keysyms reçue par la cible RFB. Audit, marqueur vidéo, absence du secret dans les journaux et stockage objet vérifiés.
- RDP : scénario multi-processus avec mTLS, PostgreSQL dédié, FreeRDP 3, enrôlement TOTP, refus d'un autre acteur et d'une preuve invalide, injection via Broker/Vault/proxy RDP, audit, marqueur vidéo durable, absence du secret dans les métadonnées et stockage objet, rejeu. FreeRDP Shadow n'est pas utilisé comme oracle de réception Unicode ; le test Windows dédié reste CI-only.
- Le banc de test screen-flow configure explicitement AUTHENTICATION_URL pour que le Broker utilise le service MFA du test ; le burst de connexion est relevé dans ce seul banc de test afin que l'enrôlement TOTP ne soit pas bloqué par les connexions successives du scénario.
- Validation : go test -race ./services/access/session-broker/... PASS ; compilation des packages integration et session-broker PASS ; TestScreenFlow_VNC... complet PASS (115,64 s) ; TestScreenFlow_RDP... FreeRDP 3 PASS. Le test VNC vérifie la cible Unicode exacte ; le test RDP valide la chaîne de contrôle, l'audit et le recording. Aucun test Windows exécuté localement.
- Limites : TigerVNC réel non encore exécuté ; réception exacte du texte RDP sur Windows à confirmer dans la matrice CI existante ; vérification navigateur Admin UI contre cible réelle ; revue de menace ADR-0097 ; parcours B toujours interdit en attente du canal E2E chiffré navigateur → proxy.
- Documentation actualisée : docs/security/known-limitations.md, docs/security/secret-injection-step-up-contract.md et .agents/tasks/backlog.md. Aucun changement de l'ADR accepté ni de dépendance.


## 2026-11-15 — ADR-0097 incrément 8 : E2E multi-processus VNC/RDP

- Le test VNC `TestScreenFlow_VNCFromThePublicAPIToTheTargetAndBack_AcrossRealProcesses/Vault_secret_injection_across_real_VNC_processes` démarre les services séparément sous mTLS, utilise PostgreSQL dédié et une cible RFB de test. Il enrôle TOTP, crée une session détenue par l’acteur, refuse le step-up d’un autre utilisateur et un code TOTP invalide, puis vérifie la séquence de keysyms Unicode exacte reçue par la cible. Audit `session.secret_injected`, marqueur `secret_injection_started`, absence du secret dans les journaux et dans le stockage objet sont vérifiés.
- Le test RDP `TestScreenFlow_RDPFromThePublicAPIToTheTargetAndBack_AcrossRealProcesses` démarre les services séparément sous mTLS avec PostgreSQL dédié et FreeRDP 3. Il exerce le step-up TOTP, le refus d’un autre acteur et d’une preuve invalide, le routage Broker → Vault → proxy RDP, l’événement d’audit, le marqueur vidéo durable, l’absence du secret dans le marqueur et le stockage objet, ainsi que le rejeu. FreeRDP Shadow ne fournit pas de receipt oracle fiable pour la frappe Unicode ; la réception exacte par Windows reste à vérifier par `TestRDPWindows_SecretTyperUnicode` dans la CI Windows.
- `TestInjectVaultSecretWithStepUp_RoutesEverySupportedProtocolToItsProxyFamily` couvre explicitement `ssh → ssh-proxy`, `vnc → rdp-vnc-proxy` et `rdp → rdp-vnc-proxy`. Ce test a révélé puis corrigé une garde `authorizedSecretAction` qui n’autorisait encore que SSH malgré les typers écran.
- Résultats locaux : `go test -race ./services/access/session-broker/...` PASS ; compilation des tests d’intégration PASS ; parcours VNC complet PASS (115,64 s, incluant le test d’expiration) ; parcours RDP FreeRDP 3 PASS (73,65 s). Aucun test Windows lancé localement.
- Limites restantes : smoke test TigerVNC réel, confirmation CI du test Windows de réception Unicode, test navigateur Admin UI contre une cible réelle, revue de menace ciblée et parcours B interdit jusqu’à un canal navigateur → proxy chiffré de bout en bout.


## 2026-11-15 — ADR-0097 : revue STRIDE et navigateur Admin UI

- Revue STRIDE formalisée dans `docs/security/threat-model-secret-injection-adr-0097.md`, référencée depuis `docs/security/README.md`. L'ADR-0097 accepté n'a pas été réécrit.
- La revue sépare les preuves existantes des risques résiduels : course fin/révocation de session contre frappe (P1), issue cible ambiguë après frappe si l'audit final échoue (P1), copies mémoire/dumps (P1), altération des métadonnées de session si PostgreSQL est compromis (P1), exposition dans l'enregistrement si le focus distant n'est pas un champ masqué (P1), et contention/rafale MFA (P2). Le parcours B reste bloqué.
- Nouveau test Go `TestAdminUI_SecretInjectionStepUpInAHeadlessBrowser` : démarre Vite en mode same-origin, sert le vrai React dans Chromium et simule la frontière API. Il vérifie login, navigation Sessions, chargement d'une session active, avertissement opérateur, challenge MFA, effacement du TOTP avant la réponse, payload exact limité à challenge/factor/TOTP, absence de credential/grant/scope et absence de stockage navigateur.
- Le test utilise l'infrastructure CDP déjà présente dans `test/integration/cdp_test.go` ; aucune dépendance npm ou action tierce supplémentaire. Le script `dev` Vite est exposé pour ce test.
- La CI d'intégration est étendue : Node 24.21.0 épinglé, build des icônes, installation npm reproductible, présence obligatoire de Chrome/Chromium, puis exécution du test navigateur avant la suite d'intégration multi-processus. Les API sont simulées uniquement dans ce test UI ; les tests multi-processus existants restent responsables de la preuve serveur.
- Validations locales : `make ui-test ui-build` **PASS** — 24 fichiers, 239 tests ; TypeScript et build Vite **PASS** ; smoke Vite en mode preview same-origin **PASS** (HTTP 200, processus arrêté ensuite) ; génération Protobuf locale `make proto-gen` **PASS** ; `go test ./test/integration -run '^TestAdminUI_SecretInjectionStepUpInAHeadlessBrowser$'` compile et **SKIP** explicitement faute de binaire Chrome sur LT209227 ; `go vet ./test/integration` **PASS** ; YAML workflow et `git diff --check` **PASS**.
- Limite : le parcours Chromium n'a pas encore été exécuté localement ; la CI doit fournir la preuve navigateur. Ce test n'exerce pas une cible TigerVNC/Windows réelle et ne remplace pas les E2E multi-processus VNC/RDP. Aucun test Windows n'a été lancé localement.
- Branche isolée : `security/adr-0097-stride-browser-e2e`, worktree `/tmp/openbastion-adr0097-stride-browser-e2e`. Aucun commit, push, PR ou merge à ce stade.


## 2026-11-15 — ADR-0112, incrément CLI : rapprochement des injections historiques

- PR #215 fusionnée dans `main` (`c00bbd7a58cf342a1f598f6b2b9f3ab618d40db9`) après CI verte ; branche distante et branche locale supprimées. Worktree de la PR conservé détaché. Checkout principal non modifié.
- Nouveau worktree isolé depuis le commit fusionné : `/tmp/openbastion-adr0097-si03-operator-reconciliation`, branche `security/adr-0097-si03-operator-reconciliation`.
- CLI : ajout de `openbastion-cli audit secret-injections` sous l'identité mTLS `admin-cli`, avec `-limit` (1–500), curseur `-before`, sortie `table` ou `json`. Le client impose HTTPS, `Cache-Control: no-store`, une réponse maximale de 1 Mio et refuse une couverture d'archives partielle, un curseur non canonique ou un statut inconnu. Les erreurs upstream ne recopient jamais le corps interne.
- Aucun credential, scope Vault, grant MFA, preuve MFA ou contenu de frappe n'est modélisé ni affiché par le CLI. `completed` reste une preuve d'événement terminal, pas de réception complète par la cible ; aucun retry n'est proposé.
- Tests CLI ajoutés pour la pagination, les deux formats, le refus HTTP/non-HTTPS, l'absence de `no-store`, les erreurs upstream sans fuite, la taille, les identifiants/statuts/couverture invalides et le refus sans mTLS. `go test ./cli/openbastion-cli/... -count=1` : PASS.
- Validation complémentaire : `go test -race ./cli/openbastion-cli/... -count=1`, `go vet ./cli/openbastion-cli/...` et `git diff --check` : PASS. `make build vet test` est bloqué avant compilation par `proto-gen` : `buf` est absent de LT209227 ; aucun outil n’a été installé et aucun test monorepo n’est déclaré PASS.
- L'Admin UI n'est pas raccordée : ADR-0112 réserve l'endpoint à `admin-cli`. ADR-0113 est proposé pour une façade Gateway protégée par une politique explicite `audit:secret-injections:read` sur `audit:secret-injections:all`. Aucun certificat `admin-cli` ne sera livré au navigateur. Décision du propriétaire requise avant d'élargir cette frontière de confiance.
- Restent SI-03 : test multi-processus simulant la perte de l'acquittement Audit après frappe et prouvant l'absence de retry ; E2E PostgreSQL 16 avec écriture d'archive puis lecture après redémarrage ; intégration Admin UI après acceptation d'ADR-0113. Aucun test Windows local.


## 2026-11-15 — ADR-0113 accepté : façade Gateway et rapprochement Admin UI

- Le propriétaire accepte la façade Gateway en lecture seule, la permission transverse explicite `audit:secret-injections:read` sur `audit:secret-injections:all`, et l’absence d’événement de consultation dans la chaîne audit consultée. Aucun certificat `admin-cli` n’est remis au navigateur.
- PR #216 (`security/adr-0097-si03-operator-reconciliation`) était verte sur le commit CLI `a13028c2c16b81fce2f68a34362f6cbdaf8330e7` (workflow #43743600914, succès). La PR reste ouverte et non fusionnée ; l’incrément UI/Gateway est ajouté à cette branche, sans fusion ni suppression de branche.
- Gateway (prototype local non poussé) : route `GET /audit/secret-injections`, authentification bearer, appel Authorization avec la ressource et l’action dédiées, appel Audit Service sous mTLS `api-gateway`, query allowlist `limit`/`before`, réponse JSON bornée à 2 Mio et `Cache-Control: no-store`. Le service Audit n’autorise cette lecture qu’à `admin-cli` et `api-gateway`.
- **Blocage de sécurité avant publication :** le contrat Authorization reçoit `action`, mais `AuthorizationService.CheckAccess` n’en tient actuellement pas compte ; les politiques ne sont évaluées que sur `resourcePattern`. Il faut définir et implémenter un `ActionPattern` (avec migration rétrocompatible et tests) ou réviser explicitement ADR-0113. Ne pas pousser/merger la façade comme si l’action était appliquée tant que ce point n’est pas résolu.
- Admin UI : panneau de rapprochement dans Enregistrements, couverture d’archives affichée, pagination par curseur, validation de la réponse, états chargement/vide/erreur/403/503, avertissement manuel pour `failed` et `outcome_unknown`, aucun geste de réinjection.
- Contrats et déploiement : OpenAPI public, contrat interne Audit, docs d’administration, AUDIT_URL et pair mTLS Gateway mis à jour.
- Validation partielle : `npm ci` Admin UI et build du package d’icônes réussis ; `make ui-test` : PASS, 243 tests / 25 fichiers ; `make ui-build` (typecheck + Vite production) : PASS. Le premier essai a échoué sur une course `npm ci` simultanée (ENOTEMPTY dans `.vitest-cache`), relancé séquentiellement. Les tests Go Gateway sont bloqués localement car `buf`/artefacts `proto/recording/v1` sont absents ; aucun outil installé.
- Aucune modification du checkout principal, aucun test Windows local, aucune fusion de PR.


## 2026-11-15 — ADR-0113/0114 Draft : exposition UI et politiques ressource/action

- PR #216 est fusionnée dans `main` (squash `536201571fc5c66772ee1e7437c94b8e99882515`). L'ancien worktree de la PR #216 a été conservé, mais la nouvelle branche a été créée depuis `origin/main` actualisé dans `/tmp/openbastion-adr0097-si03-operator-reconciliation`. Checkout principal inchangé.
- Branche de travail : `security/adr-0113-0114-authorization-actions`.
- ADR-0113 passé à Accepté et son panneau Admin UI / façade Gateway ajoutés aux changements locaux de la future Draft PR. La Gateway exige action `audit:secret-injections:read` ET ressource `audit:secret-injections:all`, appelle Audit Service avec son identité mTLS, et ne relaie que `limit`/`before`.
- ADR-0114 accepté : `Policy.ActionPattern`, correspondance conjointe ressource/action, deny-overrides parmi les politiques qui correspondent aux deux dimensions, refus si l'une est vide, validation stricte de motif exact ou joker terminal unique. Bootstrap `authz:policy-admin` limité à `authz:policy:create`.
- Migration Authorization `002_action_pattern.sql` additive : `action_pattern TEXT NOT NULL DEFAULT '*'`, remplacement de l'unicité par `(role, resource_pattern, action_pattern, effect)`. Les politiques historiques gardent leur sémantique précédente sur les actions ; elles devront être réduites progressivement. L'omission HTTP de `actionPattern` est compatible et devient `*`.
- Tests Authorization : `go test ./services/access/authorization/... -count=1`, `go test -race ./services/access/authorization/... -count=1`, `go vet ./services/access/authorization/...` PASS. PostgreSQL 16 éphémère dédié : migrations versions 1 et 2 appliquées ; tests du store PASS, y compris roundtrip action, deux actions distinctes pour même rôle/ressource et migration 002 appliquée à une table préexistante avec conservation `action_pattern=*`. Conteneur supprimé à la fin du test.
- Gateway : `go test ./services/access/api-gateway/... -count=1` PASS après génération Protobuf ; Audit callers tests PASS ; contrat `TestContract_NoInternalJSONStructEscapesTheTable` PASS. `make build` PASS sur tous les modules ; `go vet` Gateway, Authorization et Audit Service PASS ; `make proto-lint` PASS.
- Admin UI : `make ui-test` PASS, 243 tests / 25 fichiers ; `make ui-build` PASS (TypeScript + Vite production).
- OpenAPI YAML parsé et contrôlé ; les deux fichiers Docker Compose passent `docker compose config --quiet`.
- Les outils Protobuf ont été installés isolément sous `/tmp/openbastion-proto-tools` (pas dans le PATH global ni dans le dépôt) afin de générer les fichiers ignorés et débloquer les tests Gateway.
- Aucune fusion, aucune suppression de worktree/branche locale, aucun test Windows local.


## 2026-11-15 — ADR-0097 SI-03 : perte d’acquittement Audit après commit

- Branche isolée : `test/adr-0097-audit-ack-loss-multiprocess`, worktree `/tmp/openbastion-adr0097-audit-ack-loss-multiprocess`, créé depuis `origin/main` (`536201571fc5c66772ee1e7437c94b8e99882515`). Le checkout principal et les worktrees des PR en cours n’ont pas été modifiés.
- Le banc `auditSpy` peut désormais perdre une réponse d’événement ciblé après avoir transmis la requête à l’Audit Service réel et reçu son HTTP 200. Il ferme alors la connexion TCP côté proxy, ce qui reproduit une perte d’acquittement après commit et non une panne avant écriture.
- Le test multi-processus SSH conserve le parcours MFA → Gateway → Broker → Vault → proxy → cible → Recorder/Audit. Il exécute une injection normale puis une injection dont l’acquittement terminal est perdu : le Broker répond `outcome_unknown` avec `injection_id` et `Cache-Control: no-store`, la cible reçoit une seule frappe pour cette tentative, aucun retry automatique n’est observé, et le nombre d’événements d’audit reste exactement celui attendu.
- La chaîne d’audit est vérifiée après la perte de réponse. Le test démontre le comportement de non-rejeu ; il ne prouve toujours pas que la cible a traité le secret, donc la vérification manuelle reste obligatoire.
- Validation locale : `make proto-gen` (artefacts générés ignorés par Git) ; `go test ./test/integration -run '^TestSecretInjectionFlow_VaultCredentialIsTypedButNotRecorded_AcrossRealProcesses$' -count=1 -v` : **PASS (108,03 s)**. Le premier essai a seulement été bloqué par les fichiers Protobuf générés absents du worktree ; aucun défaut produit n’a été identifié par cet essai.
- Aucune validation Windows lancée localement. L’E2E PostgreSQL 16 archive/restart/reconciliation passe localement dans la Draft PR #219 ; sa CI reste à confirmer. Le parcours B reste interdit.
- Commit DCO signé `5aa522b524c8b4b5f4e07cd32acd612cb67a9f53` ; branche publiée et Draft PR #218 ouverte : https://github.com/openbastion/openbastion/pull/218. PR non fusionnée.


## 2026-11-16 — SI-02 : preuve VNC sur cible réelle

- Ajout d'un oracle d'entrée indépendant sur une cible TigerVNC réelle : `xev` observe les keysyms reçus par le serveur X11, sans lire l'état interne du proxy. L'E2E multi-processus injecte le secret Unicode via Vault/MFA, vérifie la séquence complète réellement reçue, puis révoque la session et vérifie qu'aucun nouvel événement clavier n'arrive après l'acquittement.
- Le workflow PostgreSQL 16 démarre et arrête la cible une seule fois ; deux blocs setup/cleanup dupliqués ont été supprimés. Le YAML est parsé avec succès.
- Validation locale : `go test ./test/integration -run '^TestScreenFlow_VNCFromThePublicAPIToTheTargetAndBack_AcrossRealProcesses$'` compile et passe mais le test est **SKIP** car `TEST_DATABASE_URL` n'est pas configuré sur LT209227. L'exécution réelle a passé dans la CI PostgreSQL 16 de la PR #220 ; aucun test Windows local.
- Limite explicite : cette preuve vérifie l'absence de frappes après l'acquittement de révocation, mais ne force pas encore une révocation concurrente au milieu de la frappe. SI-02 reste P1 jusqu'à un test déterministe de cette course et au passage CI.
- Correction CI PR #220 : `TestRotateDue_OutsideTheWindow_NothingIsTaken` utilisait des dates fixes incompatibles avec `CreatedAt`, horodaté par `InMemoryStore` via `time.Now()` indépendamment de `WithClock`. Le test ancre désormais son horloge injectable sur le `CreatedAt` réellement stocké, puis avance de 32 jours ; il vérifie le refus à 14:00 UTC et la rotation à 03:00 UTC le lendemain. Le test échoue quand cette correction est retirée.


## 2026-11-16 — ADR-0115 / SI-05 : durée de vie mémoire et core dumps

- ADR-0115 accepté pour cet incrément. `password-vault`, `ssh-proxy` et `rdp-vnc-proxy` appliquent le durcissement Linux avant l'ouverture des listeners : `RLIMIT_CORE=0`, `PR_SET_DUMPABLE=0`, puis vérification par lecture (`Getrlimit` / `PR_GET_DUMPABLE`). Toute erreur empêche le démarrage.
- Les appels système utilisent la bibliothèque standard `syscall` ; aucun nouveau module externe n'est requis. `pkg/processsecurity` et `pkg/securemem` sont des modules Go autonomes du workspace.
- `securemem.Zero` efface les buffers contrôlés avec `clear` et `runtime.KeepAlive`. Les clients Vault effacent les corps JSON de requête/réponse et bornent la réponse à 1 Mio. La rotation SSH utilise un payload `[]byte` dont le backing array est purgé même après consommation par le lecteur ; les diagnostics distants ne sont plus recopiés dans les erreurs.
- Le proxy SSH valide les caractères UTF-8 sans créer une copie `string` pour cette validation. La copie `string` exigée par `x/crypto/ssh` pendant l'authentification de rotation reste inévitable et sa mémoire n'est pas effaçable par l'API publique.
- Validation locale : tests ciblés normaux et `-race` pour `processsecurity`, `securemem`, `proxycore`, clients Vault SSH/RDP-VNC et infrastructure Vault : PASS ; `go vet` ciblé : PASS ; `make build vet` : PASS avec les outils Protobuf déjà présents sous `/tmp/openbastion-proto-tools`. `git diff --check` : PASS. `make test vet build` complet : PASS après correction d’un test existant dépendant de la date réelle (fenêtre de rotation désormais relative à `time.Now`, stable toute l’année). Aucun test Windows local. Le durcissement `PR_SET_DUMPABLE` a été éprouvé dans un sous-processus Linux.
- Limites : Go/GC, chaînes immuables, buffers internes TLS/bibliothèques, mémoire noyau et swap restent hors garantie ; `CAP_SYS_PTRACE` et noyau/hyperviseur compromis hors périmètre. Aucun endpoint pprof/core dump ne doit être ajouté aux processus concernés.


## 2026-11-16 — SI-08 : ADR-0116 accepté, implémentation à réaliser

- Le risque n'est pas fermé par la séparation des rôles PostgreSQL seule : un rôle capable d'altérer `sessions` peut modifier des champs de décision ou rejouer une ancienne ligne valide. Un HMAC stocké dans la même ligne sans compteur externe ne protège pas contre le rollback.
- ADR-0116 définit un HMAC-SHA-256 sur une représentation canonique versionnée, avec clé 32 octets hors base, `metadata_revision` monotone et `metadata_mac` par ligne. L'Audit Service tient la tête indépendante dans sa propre base et écrit `session.metadata_attested` dans la chaîne signée ; le rôle Broker ne peut pas modifier cette tête.
- La lecture vérifie MAC + tête Audit ; rollback, altération ou Audit indisponible = refus fail-closed. Une ligne exactement une révision en avance peut être réconciliée idempotemment si son HMAC est valide ; les écarts supérieurs sont refusés.
- Migration retenue : fenêtre de maintenance, zéro session active/en attente ; l'historique antérieur reste `legacy_unverified`, visible en lecture seule et jamais signé automatiquement. C'est une contrainte opérationnelle explicite de sécurité.
- La PR de cet incrément porte la décision et les contrats d'intégrité ; le code, les migrations, la tête Audit, l'API mTLS et les contre-épreuves anti-rejeu restent à réaliser avant de considérer SI-08 fermé.

## 2026-11-16 — Alignement du panneau gauche de connexion sur le SVG

- La référence `openbastion-auth-connexion.svg` (1440 × 1024) sert de grille : panneau gauche de 560 px, marge de 56 px, verrouillage de marque à 58 px du haut, accroche à y≈264, carte sécurité à (56, 558) en 448 × 200 et pied de panneau en bas.
- Le logo de connexion utilise maintenant le bouclier à trou de serrure du SVG (et non le pictogramme générique à coche utilisé dans les vues applicatives). La taille du mot-symbole, l'interlettrage, le corps du titre, les lignes descriptives et les espacements de la carte ont été rapprochés de la référence.
- Les trois bénéfices de sécurité sont raccourcis pour retrouver les lignes de la maquette sans annoncer une MFA obligatoire pour tous les rôles : la MFA reste appliquée selon la politique d'accès ; les sessions sont chiffrées et tracées ; les secrets restent dans le coffre-fort.
- Le pied de panneau reprend trois niveaux visuels, mais ne reprend pas les valeurs fictives de la maquette (« ACME CORPORATION », « v2.8.0 », hébergement UE). Elles sont remplacées par des informations génériques exactes sur le produit et ses modes de déploiement.
- Les couleurs du pictogramme, du texte de la carte et du pied sont des tokens dédiés ; le contrôle `check-app-colors` ne doit trouver aucune couleur littérale dans le JSX/CSS applicatif.
- Validation finale : `make ui-test ui-build` PASS — 25 fichiers, 246 tests ; TypeScript et build Vite PASS ; contrôles de contraste des tokens clair/sombre PASS ; `check-app-colors` PASS sans couleur littérale dans le code applicatif ; `git diff --check` PASS. Le rendu navigateur à 1440 × 1024 reste à confirmer : la tentative de capture headless Edge n'a pas produit de fichier exploitable.


## 2026-11-17 — Alignement de l'écran de vérification MFA

- Référence : `/home/eldorplus/Downloads/Ecrans/openbastion-mfa-validation.svg` (1440 × 1024). Le second facteur réutilise le panneau de marque de la connexion et reprend à droite le lien de retour, le badge smartphone, le titre, l'identifiant du compte, les six cases OTP, le CTA et le bandeau d'aide.
- `SecondFactor` reçoit l'identifiant déjà saisi au login ; aucun appel supplémentaire n'est fait pour l'afficher. Le challenge serveur, les vérifications TOTP/WebAuthn, l'enrôlement et l'ajout d'une clé restent inchangés.
- Les six cases visuelles reposent sur un unique champ `one-time-code` accessible : saisie numérique, collage, filtrage des caractères, plafond de six chiffres et soumission désactivée avant six chiffres. WebAuthn-only n'affiche aucun champ TOTP ; si les deux facteurs sont autorisés, la clé reste proposée comme alternative.
- Le bouton de retour abandonne le challenge local sans appeler `/auth/mfa/verify`. Le code n'est jamais validé dans le navigateur.
- Aucun endpoint public de code de récupération n'existe dans l'OpenAPI ni dans Authentication au moment de cette vérification. Le lien « code de récupération » de la maquette est donc volontairement omis ; il ne doit être ajouté qu'avec un contrat backend réel.
- Tests ajoutés pour l'écran TOTP (six cases, identité, nettoyage du code, CTA désactivé avant six chiffres, soumission) et pour le retour sans requête de vérification ; le parcours WebAuthn-only conserve ses tests dédiés.
- Suite complète après le test de retour à la connexion : `make ui-test ui-build` PASS — 25 fichiers, 249 tests ; TypeScript/Vite, contraste clair/sombre, `check-app-colors` et `git diff --check` PASS.
- Limite : pas de capture navigateur exploitable à ce stade ; la géométrie est dérivée du SVG et les tests DOM ne prouvent pas un rendu pixel-à-pixel. Vérification visuelle à faire dans un navigateur à 1440 × 1024 et sur mobile.


## 2026-11-17 — Sessions : archivage des références et intégration des onglets

- Les onze fichiers SVG de `/home/eldorplus/Downloads/Ecrans/` ont été déplacés dans `docs/ui/reference-screens/` : les huit écrans sources, la référence Sessions de base et les trois variantes Historique, Enregistrements et Alertes. Le répertoire Downloads/Ecrans est vide.
- `Sessions.tsx` est organisé avec les onglets En direct, Historique, Enregistrements et Alertes ; le parcours live existant (demande, approbation, recherche par identifiant, ouverture d'écran et terminaison confirmée) reste dans son onglet.
- Historique branché sur `GET /sessions/search`, avec fenêtre locale obligatoire (borne supérieure exclusive), maximum 31 jours, filtres et pagination par curseur. Les résultats restent soumis aux droits de lecture du Broker et à son audit préalable.
- Enregistrements branché sur `GET /recordings/search` : recherche plein texte des commandes SSH sur une fenêtre locale de 31 jours maximum (borne supérieure exclusive) ; les résultats peuvent être tronqués. L'action d'ouverture passe vers l'écran d'enregistrements existant et charge `GET /sessions/{id}/recording`.
- Alertes : pas d'API publique de file/compteur/acquittement. L'onglet affiche un badge « API requise » et documente la limite ; il ne compte pas des événements d'audit comme des alertes et ne propose aucune action fictive.
- Aucun endpoint ni schéma backend n'a été modifié. Les onze références sont indexées dans `docs/ui/reference-screens/README.md`.
- Validation finale : `make ui-test ui-build` PASS — 26 fichiers Vitest, 258 tests ; TypeScript et build Vite production PASS ; contrôles de contraste clair/sombre PASS ; `check-app-colors` PASS ; `git diff --check` PASS.
- Rendu navigateur et comparaison pixel-à-pixel non encore vérifiés.


## 2026-11-17 — Shell partagé et Dashboard alignés sur la référence

- L'incrément reste dans le worktree `/tmp/openbastion-ui-reference`, branche `feat/ui-reference-alignment`, destiné à la PR #223. Le checkout principal et les worktrees de sécurité n'ont pas été touchés.
- Le shell place désormais la marque et le contexte de l'espace de travail dans la sidebar, avec une section « Espace de travail » pour les destinations existantes et une section « Ressources » distincte. Les contrôles non implémentés (Infrastructure, paramètres tenant, documentation/help) ne sont pas exposés comme de faux liens. Le fil d'Ariane reste dans la topbar.
- Le menu utilisateur regroupe palette de commandes, langue, thème, préférences et déconnexion. `Ctrl+K` reste actif globalement ; l'ouverture/fermeture du menu gère Échap, clic extérieur et retour du focus. La topbar ne contient plus le déclencheur de la palette.
- Dashboard : composition de référence reprise (titre/actions, bandeau, quatre indicateurs, panneaux de pilotage et liste opérationnelle). Les indicateurs proviennent des réponses Vault et Broker ; les signaux de rotation et d'épinglage sont calculés uniquement sur les comptes chargés et la note précise le périmètre. Le tableau montre les demandes `pending_approval` visibles par l'appelant, pas un flux global de sessions.
- Le graphique temporel de connexion est remplacé par un état explicite « historique agrégé indisponible » : aucune route publique ne fournit cette série. Aucun faux chiffre de sessions actives, ressource protégée, identité ou score de risque n'est affiché. Un bouton Actualiser relance les deux appels publics.
- Les textes FR/EN sont synchronisés. Tests ajoutés/ajustés pour la composition du Dashboard, les données réelles, les limites API, le menu utilisateur, la palette et le retour de focus des préférences.
- Validation : `make ui-test ui-build` PASS — 26 fichiers, 259 tests ; TypeScript et build Vite production PASS ; `check-app-colors` PASS sans couleur littérale ; contrôles de contraste clair/sombre PASS ; `git diff --check` PASS.
- Pas de navigateur ni de binaire Chromium/Firefox installé sur LT209227 dans cet environnement : capture navigateur, vérification responsive réelle et comparaison pixel-à-pixel restent **non vérifiées**. Aucun résultat visuel navigateur n'est revendiqué.

### Ce que cela ne fait PAS

- Ne fournit pas un listing global des sessions actives, un flux de sessions récentes, un agrégat temporel, un score Zero Trust ni un état de santé global des services.
- Ne transforme pas les préférences locales en paramètres de tenant ou de sécurité serveur.
- Ne crée pas de destinations de navigation factices pour Infrastructure, Paramètres tenant, Documentation ou Centre d'aide.
- Ne garantit pas encore une fidélité pixel-à-pixel : aucune capture navigateur n'a pu être produite sur cette machine.


## 2026-11-17 — Sessions : workspace à deux panneaux

- La page reprend la structure de la maquette : quatre cartes d'état, onglets, colonne de gauche (318 px à 1440 px) et panneau de détail à droite. Le formulaire de nouvelle demande est conservé dans une disclosure et reste accessible depuis l'action de l'en-tête.
- La liste latérale est volontairement nommée « Demandes à décider » : elle utilise uniquement `GET /sessions?status=pending_approval`. Elle ne prétend pas être une liste des sessions actives. Une demande sélectionnée est détaillée depuis l'objet déjà retourné par l'API ; aucun `GET /sessions/{id}` additionnel n'est fait pour franchir la frontière de lecture. La recherche par ID conserve le GET et son contrôle d'autorisation.
- Le panneau droit garde les détails, approbation/refus avec confirmation, injection du secret, ouverture d'écran RDP/VNC et terminaison. Le terminal SSH de démonstration du SVG n'est pas reproduit, car l'Admin UI ne possède pas de flux terminal SSH.
- Les cartes indiquent explicitement les limites de listing actif et d'alertes ; elles ne reprennent aucun faux compteur. Les onglets Historique, Enregistrements et Alertes conservent leurs composants et contrats précédents.
- Validation complète après cette évolution : `make ui-test ui-build` PASS — 26 fichiers, 259 tests ; TypeScript/Vite production PASS ; `check-app-colors` PASS ; contraste clair/sombre PASS ; `git diff --check` PASS.

### Ce que cela ne fait PAS

- Ne crée pas un endpoint de listing global des sessions actives et n'affiche pas de sessions fictives.
- Ne crée pas de terminal SSH dans le navigateur ni de flux temps réel qui n'existe pas dans l'API.
- Ne modifie pas les politiques d'autorisation : les objets issus de la file d'approbation ne déclenchent pas une lecture par identifiant ; la recherche manuelle reste soumise à l'autorisation `GET /sessions/{id}`.
- Ne met pas en œuvre le contrat d'alertes de sessions ; l'onglet indique toujours que l'API est requise.

## 2026-11-17 — Reprise du shell selon la maquette Dashboard

- Le shell authentifié est maintenant une grille plein écran : sidebar sur toute la hauteur à gauche, colonne de contenu à droite, topbar dans cette colonne. La topbar et le contenu ne sont plus empilés au-dessus de la sidebar ; la page n'est plus limitée par la largeur maximale générique de `main`.
- La palette de commandes revient dans la topbar sous forme de champ de recherche visible, avec le raccourci `Ctrl K`. Le menu utilisateur est déplacé en bas de la sidebar, sous la carte d'état.
- La zone RESSOURCES expose deux destinations documentaires réelles : l'index de documentation technique et le guide utilisateur. Le lien « Centre d'aide » pointe vers le guide existant en attendant un centre d'aide dédié.
- Le header expose le menu des notifications globales et le lien d'aide. Le panneau notifications présente explicitement l'indisponibilité de l'API globale ; aucun compteur ni événement fictif n'est affiché. Le contrat d'alertes de session reste une proposition ADR-0117, non implémentée.
- La capture précédente était en thème sombre : le thème initial `system` suivait la préférence sombre du système d'exploitation et appliquait les tokens sombres à toute la zone de contenu. Le thème initial devient `light`, conforme à la maquette ; le thème sombre reste activable explicitement dans le menu opérateur.
- Tests shell étendus : structure pleine hauteur, champ de recherche, liens Ressources, panneau notifications vide et fermeture clavier. Validation : `make ui-test ui-build` PASS — 26 fichiers Vitest, 259 tests ; TypeScript/Vite PASS ; contrôles de contraste clair/sombre PASS ; `check-app-colors` PASS ; `git diff --check` PASS.
- Limite : aucune capture navigateur n'a été produite sur LT209227 ; le rendu responsive et la comparaison visuelle pixel-à-pixel restent à confirmer dans un navigateur.


## 2026-11-17 — Footer global et fidélité de la palette (Footer.png)

- `Footer.png` lu via le compte bonikiss : le pied de page légal était limité à la colonne de contenu, laissant un vide sous la sidebar. `LegalNotice` est maintenant intégré comme ligne finale de `.app-workspace`, en `grid-column: 1 / -1`.
- Palette Admin UI alignée sur les couleurs du SVG Dashboard : canvas `#F8FAFC`, surface/topbar `#FFFFFF`, texte `#0F172A`, secondaire `#64748B`, bordure `#E2E8F0`, accent `#2563EB`, sidebar `#0D2137`, surface sidebar `#152E4D`, bordure `#1E3A5F`, muted `#94A3B8`, cyan `#38BDF8`, actif `#133356`. Les couleurs sont exposées par des tokens sémantiques, pas par des déclarations locales.
- La palette de la sidebar et de la topbar est fixe, fidèle à la maquette, y compris en thème sombre ; la zone de contenu continue de suivre le thème opérateur. Le thème clair reste le défaut. Une préférence sombre explicitement persistée dans le navigateur n'est pas écrasée automatiquement.
- `make ui-test ui-build` PASS : 26 fichiers, 260 tests, TypeScript/Vite PASS. `npm --prefix web/packages/design-tokens run check:contrast` PASS en clair et sombre, dont les nouveaux contrôles topbar/footer. `check-app-colors` PASS ; `git diff --check` PASS.


## 2026-11-17 — Correctif shell après WorkEspace-Footer.png

- Cause : la grille plaçait le footer sur une seconde ligne mais la sidebar restait limitée à la première ; `.app-content` imposait également `min-height: 100vh`, repoussant la ligne footer sous le viewport.
- Correction : sidebar en première colonne sur les deux lignes, fond chrome opaque explicite, contenu limité à la première ligne et hauteur minimale de grille répartie entre contenu/footer. Footer étiré sur les deux colonnes sans max-width ni clipping horizontal.
- Import `LegalNotice` redondant retiré de `App.tsx` ; le shell authentifié reste son seul propriétaire.


## 2026-11-17 — Séparation topbar, sidebar et footer

- Le fond de `.app-header` ne doit pas utiliser les tokens chrome/topbar globaux : il est limité à la zone de contenu et utilise `--surface` / `--line`. La sidebar a son propre fond opaque `--ob-color-chrome-background`.
- Cause du footer tronqué/chevauchement : sidebar placée sur les lignes 1 et 2, footer sur ligne 2 et toutes les colonnes. Le footer recouvrait donc la partie basse de la sidebar.
- Correction : sidebar et `.app-content` en ligne 1 seulement ; footer global en ligne 2 sur toutes les colonnes. La ligne 1 réserve `100vh - hauteur footer` au shell, et le footer conserve sa hauteur intrinsèque.


## 2026-11-17 — User-menu-and-Footer.png

- Footer derrière la sidebar : cause confirmée, `.app-sidebar` sticky avec `z-index: 2` au-dessus du footer grid. Le footer global passe en `position: relative; z-index: 3` sur sa propre ligne.
- Menu utilisateur tronqué : le panneau de 18 rem dépassait de la sidebar (14,5 rem) et était coupé par `overflow-x: hidden`. En sidebar développée, le panneau utilise toute la largeur intérieure disponible. En sidebar réduite, il devient un popover fixe ouvert à droite de la sidebar. En mobile, il reste borné à la largeur du tiroir.


## 2026-11-17 — Alignement footer selon Footer.png

- La capture montre explicitement le footer légal sous la zone de contenu uniquement, à partir de la limite droite de la sidebar. La sidebar reste indépendante sur toute la hauteur et conserve son propre bloc « Console OpenBastion ».
- `grid-column: 1 / -1` était incorrect : il faisait traverser le footer sous la sidebar. Le footer utilise maintenant `grid-column: 2 / -1`, ligne 2, sans z-index artificiel. Sur mobile, le shell en flux bloc conserve un footer pleine largeur.


## 2026-11-17 — Sidebar fixe au viewport

- La sidebar desktop ne doit pas suivre le scroll du document. `position: sticky` dans la grille ne garantissait pas son indépendance sur les pages longues.
- Elle est désormais fixée sous la topbar (`top: 4rem; bottom: 0; position: fixed`) et occupe la hauteur disponible du viewport. Sa largeur suit l'état expanded/collapsed (14,5 rem / 4,5 rem). Le scroll éventuel reste interne à la navigation uniquement. Le comportement mobile en tiroir reste distinct.

## 2026-11-17 — Shell partagé : sidebar 240 px et contexte Production

- Sidebar desktop développée fixée à 240 px (15 rem), mesurée dans Chromium à 1440 × 1080 ; la variante réduite existante reste disponible à 72 px. Le tiroir mobile conserve sa largeur adaptative.
- Le sélecteur d'espace de travail affiche « Production ». Son menu indique explicitement qu'un seul espace est configuré sur cette instance : aucune bascule fictive entre tenants/environnements n'est proposée en l'absence de contrat API de sélection. Le contexte est également rappelé dans la topbar.
- Navigation conserve uniquement les six destinations déjà implémentées et leurs API publiques. La carte d'état Console OpenBastion et le profil opérateur restent ancrés en bas de la sidebar.
- Menu Production fermé par Échap et clic extérieur ; le focus initial du tiroir mobile respecte désormais l'ordre DOM et son cycle clavier inclut le sélecteur.
- Libellés français/anglais ajoutés avec parité de clés. Test shell ajouté pour le badge Production, le menu mono-espace et sa fermeture clavier.
- Capture navigateur réelle produite : `/tmp/openbastion-shell-actual.png`. Mesure DOM Chromium : sidebar `width=240px`, `x=0`, `y=64`, hauteur `1016px` à 1440 × 1080. Contrôle responsive Chromium : 320 / 768 / 1024 / 1440 px, sans débordement horizontal du document ni de la topbar ; sidebar 240 px à partir de 761 px.
- Validation : `make ui-test ui-build` PASS — 26 fichiers Vitest, 260 tests ; TypeScript et build Vite production PASS ; contrôles de contraste clair/sombre PASS ; `check-app-colors` PASS ; `git diff --check` PASS. Après l'ajustement sémantique final du panneau, le test shell ciblé (7 tests) et `tsc --noEmit` PASS.
- Limite : la sélection d'un autre workspace/tenant n'est pas implémentée car aucun contrat public de découverte et de changement d'espace n'existe. Le sélecteur n'affiche donc qu'un espace unique configuré.

## 2026-11-17 — Correction Sidebar.png et centralisation CSS

- La largeur desktop de la sidebar suit la capture de référence : 14,5 rem, soit 232 px (et non 240 px). La variante réduite reste à 72 px.
- La sidebar desktop n'est plus fixée entre le haut et le bas du viewport. Elle est sticky, de hauteur intrinsèque (`fit-content`) et limitée à `calc(100vh - 6rem)` pour les navigations longues. Son footer suit le contenu au lieu d'être ancré au bas de l'écran. Le tiroir mobile reste volontairement pleine hauteur et scrollable.
- Capture Chromium `/tmp/openbastion-shell-shared.png` à 1440 × 1080 : sidebar 232 × 800,6 px, position sticky, top 80 px, bas 880,6 px ; le panneau ne remplit plus la hauteur du viewport.
- Consolidation physique des CSS : tokens primitifs/sémantiques + styles des icônes + primitives UI (`packages/ui/styles.css`) + styles applicatifs (`admin-ui/src/app/styles.css`) sont maintenant réunis dans `web/packages/design-tokens/styles.css`.
- Suppression des anciennes feuilles `web/packages/design-tokens/tokens.css`, `web/packages/ui/styles.css` et `web/admin-ui/src/app/styles.css`. Le package design-tokens n'expose plus qu'un point d'entrée CSS : `@openbastion/design-tokens/styles.css`.
- `admin-ui/src/app/main.tsx` importe cette feuille unique. Le script de contraste et les README ont été adaptés. L'API JS de `@openbastion/ui` et le package d'icônes restent distincts ; leurs styles CSS globaux sont centralisés.
- Le dépôt courant ne contient pas encore d'application `user-portal` ; le point d'entrée partagé est prêt pour son intégration lorsqu'elle sera ajoutée.
- Validation : `make ui-tokens-test ui-test ui-build` PASS ; 26 fichiers Vitest / 260 tests ; build TypeScript + Vite PASS ; contrastes clair/sombre PASS ; `check-app-colors` PASS ; `git diff --check` PASS.
- Le build signale toujours le chunk JavaScript principal > 500 kB (616,30 kB minifié) ; avertissement préexistant hors du périmètre CSS.

## 2026-11-18 — Sidebar sur toute la hauteur de la page

- La sidebar desktop était fixée à `top: 5rem` : elle laissait un bandeau de 80 px au-dessus d'elle, alors que les maquettes `docs/ui/reference-screens/` la dessinent de `y=0` à la hauteur totale (`232 × 1080`).
- Elle est désormais fixée à `top: 0; bottom: 0; left: 0` : elle couvre toute la hauteur du viewport, la topbar restant dans la colonne de contenu (à droite de la sidebar), comme sur la maquette.
- Mesure Chromium à 1280 × 800 : `y=0`, hauteur `800 px` (plein viewport), largeur `232 px`. Tiroir mobile inchangé (`top: 4rem`, sous la topbar).
- Validation : `npm test` dans `web` — 26 fichiers, 261 tests PASS.

## 2026-11-18 — Exception npm audit bornée à GHSA-fc5q-39xc-vjpf

- `make vuln` conserve `govulncheck` inchangé et remplace les deux appels `npm audit` directs par `scripts/npm-audit-gate.mjs`.
- Le gate tolère uniquement GHSA-fc5q-39xc-vjpf lorsque tous les paquets vulnérables de la chaîne sont présents dans le lockfile et marqués `dev: true`. Toute autre alerte, dépendance runtime, chaîne incomplète/ambiguë ou cycle reste bloquante.
- Exception temporaire jusqu'au 2026-12-02, documentée dans `docs/security/vulnerability-management.md`. Ce n'est pas une correction de la vulnérabilité ; `npm audit` reste exécuté et ses constats autorisés sont affichés comme exception.
- Tests dédiés : `node --test scripts/npm-audit-gate.test.mjs`.

## 2026-11-18 — Sessions : alignement des quatre vues sur les maquettes

- `Sessions.tsx` porte désormais l'en-tête et les quatre cartes d'indicateurs de la vue active, puis la barre d'onglets (référence `openbastion-sessions.svg`) : chaque onglet a son titre et son sous-titre (Sessions, Historique des sessions, Bibliothèque des enregistrements, Alertes de sessions).
- Historique : panneau unique avec filtres (recherche, statut, protocole, du/au, recherche), colonnes Utilisateur/Cible/Protocole/Début/Durée/Statut/Enregistrement, pied de page et pagination par curseur. Enregistrements : bibliothèque à gauche, aperçu des commandes retrouvées à droite, bouton « Lire le replay ». Alertes : panneau « Alertes récentes » avec l'état explicite du contrat manquant.
- Aucune valeur de démonstration des maquettes n'est reprise. Les cartes affichent un tiret et la raison (total non exposé par la recherche paginée, aucun agrégat, aucune durée, aucune politique de rétention). Les boutons d'export sont présents et désactivés : l'API publique n'expose aucun export.
- Les styles propres aux sessions utilisent les primitives de référence déjà centralisées (`reference-metrics`, `reference-tabs`, `reference-panel`, `reference-table`) ; l'ancien bloc CSS 11.3 (barre de filtres, tableaux ad hoc, résultats d'enregistrements) est supprimé.
- Validation : `npx tsc --noEmit -p .` PASS ; Vitest 26 fichiers / 261 tests PASS ; captures Chromium desktop et mobile (aucun débordement horizontal) ; `docs/ui/reference-screens/README.md` et l'audit mis à jour.
- Limites : la file d'alertes n'a toujours aucun contrat public ; les lignes du tableau d'historique n'ont pas pu être vues avec des données réelles dans la sandbox (aucune session accessible), leur rendu est couvert par `SessionViews.test.tsx`.

## 2026-11-19 — Parcours navigateur : fin d'écran réalignée sur le design system

- Défaut trouvé : `TestScreenFlow_RDPResizeInAHeadlessBrowser` (Windows, CI seulement) vérifiait que l'écran ne s'était pas terminé pendant les redimensionnements par `.notice.error[role="alert"]`. Depuis le passage des notices à `@openbastion/ui` (`ob-notice ob-notice--danger`, déjà sur `main`), ce sélecteur ne trouve rien : la vérification ne pouvait plus échouer.
- Correctif : `screenEndedNotice` (`test/integration/cdp_test.go`) cherche l'alerte enfant direct du viewer (`.screen > [role="alert"]`), par son rôle et non par une classe du design system ; les notices du presse-papiers (dans leur panneau) et de la page (hors viewer) ne comptent pas. Le test presse-papiers fait désormais la même vérification après les deux transferts.
- Les étapes connexion → Sessions → « Chercher une session » → « Ouvrir l'écran » sont mutualisées (`signIn`, `showSession`, `openScreen`) pour les deux tests Windows.
- Nouveau test hermétique `TestAdminUI_ScreenEndIsSeenInAHeadlessBrowser` (job navigateur de `integration.yml`) : vrai React sous Vite, API simulée, WebSocket de l'écran retenu puis refusé. Il éprouve ces étapes sans Windows, et la contre-épreuve du sélecteur : faux pendant la connexion, vrai à la fin. Mesuré : PASS (4,1 s) ; avec l'ancien sélecteur remis, **FAIL** (attente de 15 s épuisée).
- Validation locale : `TestAdminUI_*` 2/2 PASS avec Chromium (Playwright 1255) après `make ui-icons` ; `go vet` et `gofmt` PASS. Les tests Windows eux-mêmes ne tournent qu'en CI (`windows-rdp.yml`) : non exécutés ici.
- `windows-rdp.yml` ne se déclenchait sur aucun des fichiers que traversent ses tests navigateur : la refonte UI n'a jamais fait tourner ces parcours sur une PR. Ses chemins incluent désormais les deux tests navigateur, `cdp_test.go`, `features/screen/**`, `Sessions.tsx`, `SessionDetail.tsx` et `AppShell.tsx` (pas tout `web/admin-ui/**` : le job coûte KVM et ~40 Go, choix renversable).
- Premier passage Windows de la PR 234 : 4 cibles sur 5 vertes (redimensionnement et presse-papiers sur 2022, fr-FR compris). Sur 2019, le presse-papiers échouait : le point de Notepad était converti en coordonnées de page **avant** l'ouverture du champ de collage et de l'historique, qui s'insèrent au-dessus du canvas dans la nouvelle mise en page ; le clic tombait sur le bureau (capture `browser-clipboard-1-pasted.png`). Le test garde le point en pixels du canvas et le convertit au moment du clic, canvas centré, et vérifie par `elementFromPoint` que le point est bien sur le canvas.

## 2026-11-19 — VNC dans le navigateur, et relecture compose/Base44

- Aucun test ne faisait passer une session **VNC** par l'Admin UI : les tests VNC (`screen_flow_test.go`, `secret_injection_vnc_flow_test.go`, `compose_screen_test.go`, `base44_preview_test.go`) passent par l'API publique. Nouveau `TestScreenFlow_VNCInAHeadlessBrowser` : services réels, UI construite servie par la Gateway sous sa politique stricte, Chrome sans interface ; connexion, Sessions, « Chercher une session », « Ouvrir l'écran », première image, pas de bouton Ctrl+Alt+Suppr pour un VNC, une touche tapée sur le canvas reçue par la cible (keysym `0x61`), puis la fin de session affichée par la page (`screenEndedNotice`).
- Cible : le TigerVNC réel du job PostgreSQL (oracle X11 indépendant) quand `OPENBASTION_VNC_TARGET` est défini, sinon la cible RFB simulée. Le job PostgreSQL construit désormais l'UI (`make ui-build`) ; sans le build, le test se met en skip.
- Mesuré en local (PostgreSQL 16 en conteneur, cible simulée, Chromium Playwright 1255) : PASS (34,9 s). Contre-épreuve : sans le clic qui donne le focus au canvas, **FAIL** (la cible ne reçoit pas la touche).
- Compose/Base44 : seule hypothèse d'interface, `src="/ui/assets/` dans l'index servi par la Gateway (`compose_test.go`) ; le build garde `base: "/ui/"` hors aperçu, vérifié sur `dist/index.html`. `make test-compose` et `TestBase44Preview` n'ont pas été relancés ici (Docker complet, et la pile Base44 locale redémarre en boucle hors de cette session). `AGENTS.md` citait `Comptes privilégiés` dans la vérification Base44 : c'est désormais `Accès privilégiés`, onglet `Comptes`.
- **Défaut de CI trouvé (antérieur, depuis 08bdc70 du 16 nov.)** : le job PostgreSQL écrivait `target.sh --env` tel quel dans `$GITHUB_ENV`, soit des lignes `export NOM=valeur` ; GitHub crée alors des variables nommées `export NOM`, et `OPENBASTION_VNC_TARGET` n'était jamais défini. Les sous-tests sur le vrai TigerVNC de `screen_flow_test.go` (injection du secret Vault sur la surface de saisie réelle, parcours et mauvais mot de passe sur cible réelle) étaient sautés en silence, et le nouveau test navigateur tournait contre la cible simulée (constaté au premier passage de la PR 235). Correctif : `sed 's/^export //'` avant `$GITHUB_ENV` ; et `OPENBASTION_VNC_REQUIRED=1` sur l'étape d'intégration, qui fait échouer tout test sur cible réelle sans cible réelle (contre-épreuve locale : FAIL immédiat). `target.sh --env` garde le format `export` pour `eval` en local (`docs/development/testing.md`).

## 2026-11-19 — Nouvelle demande de session : un envoi par clic, erreurs par champ

- Défaut corrigé : le formulaire « Nouvelle demande » (`SessionRequest.tsx`) n'avait aucun état d'envoi ; deux soumissions avant la réponse du serveur créaient deux demandes (test rouge : 2 `POST /sessions` pour 2 soumissions). Un verrou synchrone (`useRef`, posé avant le premier `await`) n'en laisse partir qu'une ; le bouton est désactivé et dit « Envoi en cours… », le formulaire est `aria-busy`. Contre-épreuve : verrou retiré, le test repasse à 2 envois.
- Aligné sur les maquettes `openbastion-sessions-nouvelle-demande-*.svg` : validation par champ (compte et justification non vides, durée entière d'au moins une minute) sans envoi, sous le champ (`aria-invalid`, `role="alert"`) avec un résumé, au lieu de la bulle du navigateur (`noValidate`) ; justification en zone de texte ; compteur du ticket (`n/128`) ; textes d'aide ; bouton Annuler ; erreur serveur « La création n'est pas confirmée. Vos champs sont conservés. » suivie du code et du message de l'API, champs conservés. Le Broker reste la seule autorité : protocole du compte, format du ticket, bornes de durée.
- `FormCard` gagne des options facultatives (`submitting`, `submittingLabel`, `noValidate`, `footer`, `secondaryAction`) ; les autres formulaires sont inchangés.
- Défaut antérieur vu à la capture : le sous-titre de la fenêtre affichait la clé `sessions.live.requestModalDescription`, absente des traductions ; ajoutée en français et en anglais, et le test de la demande vérifie le texte.
- Validation : Vitest 30 fichiers / 278 tests, `tsc` et build Vite **PASS** ; captures Chromium (API simulée) des états ouvert, erreurs de validation, envoi en cours, erreur serveur.

## 2026-11-19 — Sessions : le demandeur ne se voit plus proposer « Approuver »

- L'écran Sessions proposait « Approuver » et « Refuser » à quiconque ouvrait une demande en attente, y compris à son auteur, qui recevait alors le refus du Broker. Il suit maintenant la règle du Broker (`decide`, `session_broker_service.go`) : l'approbateur voit les deux actions ; le demandeur voit « Vous avez fait cette demande : une autre personne doit la décider. », aucune action sur une demande d'approbation, et « Retirer ma demande » (le refus) sur une demande break-glass.
- Le demandeur est reconnu en comparant `sub` du jeton (l'identifiant que la Gateway transmet comme appelant) à `requestedBy`. Identité inconnue : les deux actions restent, le Broker décide. L'interface n'est pas une garantie : le refus serveur reste la seule.
- Tests : `SessionDecisions.test.tsx` (3), rouges avant ; contre-épreuve (comparaison neutralisée) : 2 échecs. Vitest 30 fichiers / 276 tests, `tsc` PASS.

## 2026-11-20 — L'Admin UI s'adapte au profil de l'appelant (ADR-0131)

- Choix du propriétaire (2026-11-20) : route de capacités et règle mixte — une page ou un onglet sans aucun droit est absent, une action non autorisée est grisée avec ce qu'elle requiert.
- Authorization : `POST /authz/v1/capabilities` (mTLS, `api-gateway` seul), 1 à 32 questions exactes ou par préfixe sur une lecture des politiques ; `domain.AllowsSomeUnder` (un `deny` couvrant tout le préfixe l'emporte ; un `deny` partiel non) ; `CheckAccess` factorisé (`decide`), comportement inchangé.
- Gateway : `GET /auth/me/capabilities`, catalogue fermé de 15 capacités liées aux ressources et actions que les services vérifient (Vault, Authorization, Broker, Recorders, Gateway).
- Admin UI : `shared/capabilities.tsx` (lecture une fois par jeton, fermée pour les actions, ouverte pour les pages quand on ne sait pas, bandeau si illisible), `GatedButton`, `app/tabAccess.ts`. Absents selon les droits : Accès privilégiés et ses onglets, Sécurité, l'onglet Enregistrements, le rapprochement des injections, les entrées de la palette. Grisés : enregistrer/épingler/approbation/renouveler/désactiver un compte, nouvelle demande, approuver/refuser, saisir le secret Vault, mettre fin à la session d'un autre ; « Ouvrir l'écran » réservé au demandeur. L'inventaire n'est plus demandé sans `accounts.list`, ni avant que les capacités soient connues.
- Preuves : Go — domaine 14 cas, service, HTTP, mTLS, Gateway (dont `503` ×4) ; processus réels (`TestMTLS_TheWholeProduct…`, sous-test ADR-0131) : administrateur, opérateur sur un compte, auditeur, et le Command Recorder refusé (`403`). Admin UI : 7 tests dédiés, Vitest 31 fichiers / 283 tests, `tsc` et build. Parcours navigateur simulés (`TestAdminUI_*`) mis à jour (capacités, demandeur) et verts. Contre-épreuves tuées : booléen de trop accepté, rôle ajouté, `can()` toujours vrai, pages toujours affichées, Gateway retirée des appelants (`503` sur processus réels).
- Limites : majorant (un refus compte par compte n'est pas vu) ; capacités lues une fois par jeton ; catalogue maintenu à la main ; bouton grisé non focalisable (explication dans `title` et `aria-description`).
- **Défaut antérieur repéré, non corrigé ici** : `GET /audit/secret-injections` appelle `POST /authz/v1/check-access` depuis la Gateway, alors que la règle mTLS d'Authorization refuse la Gateway sur cette route (`callers_test.go`). Sous mTLS, le rapprochement des injections répond donc `503`. Les tests de la Gateway utilisent un faux Authorization sans mTLS et ne le voient pas. Correctif proposé : poser la question exacte par `POST /authz/v1/capabilities`, ouverte à la Gateway, plutôt qu'élargir `check-access`.

## 2026-11-20 — CI Windows : la session du navigateur coupée avant sa première image, cause établie

- Symptôme (PR #234, #239, #240) : dans un test navigateur RDP, la page ouvre l'écran, puis « La session est terminée. » (`session_ended`) avant la première image. Le 13 novembre, la cause était inconnue.
- Cause, lue dans le journal `LocalSessionManager` exporté par le job (PR #240, fr-FR, 01:12:49 UTC) : authentification réussie (1149), **reconnexion à la session 4** laissée déconnectée par le test d'enregistrement précédent (25), puis événement 40 avec la raison **17**, `ERRINFO_CLOSE_STACK_ON_DRIVER_FAILURE` : le pilote d'affichage de la session ne s'est pas signalé à temps, et Windows a fermé. Les fermetures normales du client portent la raison `0x80004004`, les reconnexions la raison 5.
- Correctif : `freshWindowsSession` (`test/integration/rdp_windows_fresh_session_test.go`) demande, avant chaque test navigateur RDP, la déconnexion de toutes les sessions par le partage (`logoff-request`, le mécanisme de l'épreuve de déconnexion), attend `logoff-done.txt` (150 s au plus, sinon échec explicite) ; le test ouvre alors une session neuve au lieu de se reconnecter. Notepad, utilisé par le test du presse-papiers, est relancé à chaque ouverture de session (`HKLM\…\Run`). Sans `RDP_WINDOWS_SHARED` (exécution locale), rien n'est demandé.
- Le cas « cible perdue pendant `TestRDPWindows_Measure` » (PR #238, #239 : 2022 16 bpp « none ») est distinct et reste sans cause établie ; il n'est pas touché ici.

## 2026-11-20 — Rapprochement des injections : servi sous mTLS

- Défaut corrigé (repéré le 20 novembre, section ADR-0131 ci-dessus) : `GET /audit/secret-injections` demandait `POST /authz/v1/check-access` depuis la Gateway, que la règle mTLS d'Authorization lui refuse ; sous mTLS, la route répondait `503 authorization unavailable` à tous. Les tests de la Gateway utilisaient un faux Authorization sans mTLS et ne le voyaient pas.
- Test rouge sur processus réels (`TestMTLS_TheWholeProduct…`, sous-test « the secret-injection reconciliation is served over mutual TLS… ») : l'auditeur titulaire de `audit:secret-injections:all` recevait `503`, l'opérateur aussi. Le test donne maintenant `AUDIT_URL` à la Gateway, comme un déploiement.
- Correctif : la Gateway pose la question exacte par `POST /authz/v1/capabilities` (`askCapabilities`, partagé avec `GET /auth/me/capabilities`) ; `check-access` reste fermé à la Gateway, aucun droit n'est élargi. `accessDecisionRequest/Response` retirés (et leur entrée du test de contrat).
- Vert : l'auditeur reçoit `200`, l'opérateur `403`. Contre-épreuve (réponse d'Authorization ignorée) : l'opérateur reçoit `200`, le test sur processus réels et le test unitaire du refus échouent.

## 2026-11-20 — CI Windows : l'état de la machine capturé au moment où un test la perd

- Cas « B » du 13 novembre revenu sur les PR #238 et #239 (2022, 16 bpp, « none ») : la cible cesse de répondre pendant `TestRDPWindows_Measure/partial-frames` (frappe sans image, puis `reading X.224 connection confirm failed` jusqu'à la fin du job). Les notes demandaient, s'il revenait, la console de QEMU au moment de la perte ; l'étape de fin la prenait cinq minutes et plus après.
- `test/integration/testdata/rdp/windows/guest-state.sh OUTDIR NAME` : l'écran de la console VNC de QEMU (`vnc_snapshot.py`), le moniteur QEMU (`info status`, `info cpus`, par `socat`, `nc` ou `python3` dans le conteneur), `docker stats` et le processus QEMU, `uptime`, `free -m` et la fin de `dmesg` de l'hôte (OOM, KVM). Chaque partie est bornée et au mieux ; elle ne change rien dans la machine.
- `guest_state_test.go` (moteur RDP) : `windowsTarget` enregistre, pour chaque test Windows, un `t.Cleanup` qui appelle `RDP_WINDOWS_GUEST_STATE` quand le test échoue, trois captures au plus par job (`guest-state-N-<test>.png/.txt` dans le dump) — la première perte est celle qui compte, les échecs suivants n'en sont que la suite. Test hors Windows : nommage, plafond, et un programme qui ne répond pas est arrêté (`WaitDelay`) ; sans `WaitDelay`, un enfant du programme gardait la sortie ouverte et bloquait le test 30 s (rouge avant le correctif).
- L'étape « The virtual machine's screen and state » appelle le même script sur chaque job (`guest-screen.png`, `guest-screen.txt`) : un job vert prouve que la capture marche. L'accès au moniteur QEMU n'a pas pu être éprouvé hors CI.

## 2026-11-20 — ADR-0101, incrément 6 : le pipeline graphique dans un vrai navigateur

- Reprise du fil de la session « travail-en-cours » (passation du 20 novembre) : ADR-0101 fusionné jusqu'à l'incrément 5 (#194, #196 à #200), `SCREEN_RDPGFX` éteint par défaut ; restait la vérification en navigateur et l'enregistrement relu.
- Le proxy journalise, à la fermeture d'une session où le pipeline était proposé, si la cible l'a ouvert et combien de trames il a remises (`graphicsSummary`) : sans ce signal, un test navigateur passait aussi bien sur l'ancien chemin bitmap. Tests du moteur : le résumé d'une vraie session Windows 2022 rejouée (ouvert, n trames), et celui d'une cible qui n'ouvre jamais le canal.
- `TestScreenFlow_RDPGraphicsPipelineInAHeadlessBrowser` (CI Windows seulement) : session neuve, premier écran, touches dans Notepad qui changent le canevas, ligne du proxy exigée (ouvert, ≥ 1 trame), relecture complète par l'auditeur avec la dernière image clé à la taille montrée.
- Non exécuté hors CI : il faut Windows. La décision d'allumer `SCREEN_RDPGFX` par défaut revient au propriétaire, sur le résultat des cinq jobs.
- **Suite, même jour** : premier passage CI vert mais faux à l'œil — bureau noir, sans barre des tâches, Notepad coupé, sur 2019 comme sur 2022. Cause établie : après le redimensionnement demandé par la page (698 × 888), Windows envoie `ResetGraphics` et ne redessine que ce qui change ; le proxy repartait d'un framebuffer noir et ne recevait que le rectangle changé de la trame suivante. Correctif dans `pkg/rdp` (`RDPGraphicsCompositor.whole`) : la première trame après une remise à zéro porte toute la sortie. Test du compositeur rouge puis vert, contre-épreuve tuée ; le test navigateur exige désormais la barre des tâches.
- **Deuxième passage** : toujours en morceaux. Les images clés relues alternent 1280 × 800 et 698 × 888, toutes noires : les mises à jour du pointeur, par le chemin lent, portent la taille de la connexion, que `ResetGraphics` ne change pas, et chacune redimensionnait le framebuffer du proxy (noir). Correctif : `rdpGraphics.outputSize` leur donne la taille de la sortie du pipeline, sauf à une réactivation. Test du moteur rouge puis vert.
- **Troisième passage** : correctif validé sur quatre Windows — la barre des tâches est là (1 538 à 1 614 pixels clairs), 23 à 30 trames par le pipeline, capture `browser-graphics-3-whole.png` juste à l'œil (bureau, icônes, Notepad entier, horloge).
- **Cas « B » (cible perdue), première capture au moment de la perte** (même passage, 2022 32 bpp, hors pipeline graphique) : `TestRDPWindows_ExtendedKeys` échoue d'abord (« Notepad's last line is "OpenBastion café", want "/" » : la touche étendue n'est pas arrivée comme telle), puis toutes les connexions suivantes : `reading X.224 connection confirm failed`. `guest-state-*` dit : machine **en marche** (`VM status: running`), un vCPU à 100 % en continu (QEMU 109 %), hôte sain (8,6 Go disponibles, aucun OOM ni erreur KVM), console sur l'écran de verrouillage ordinaire. **Ce n'est pas un gel de la machine virtuelle** : la pile RDP de Windows accepte le TCP et ne répond plus à la négociation, pendant qu'un processeur tourne à plein. Prochaine mesure utile : le processus qui consomme ce processeur dans l'invité, et le journal `TerminalServices` à ce moment.
- **`SCREEN_RDPGFX` allumé par défaut** (décision du propriétaire, 20 novembre 2026) : `screenRDPGFXDefault = true` au proxy, `deploy/docker-compose` à `true`, `.agents/settings/project.yaml`, `docs/administration/session-recording.md`, ADR-0101. `SCREEN_RDPGFX=false` revient aux mises à jour bitmap pour tout le proxy. Demande ouverte : laisser l'utilisateur choisir le canal d'écran et les codecs de son flux (ADR à concevoir).

## 2026-11-20 — ADR-0132, incrément 1 : le profil d'écran d'un compte RDP

- Décisions du propriétaire : l'utilisateur choisit le canal d'écran et la profondeur (« Admin par compte + opérateur ») ; les codecs du pipeline ne se choisissent pas un à un, le protocole ne le permet pas (MS-RDPEGFX : seul le RemoteFX progressif s'écarte, au profit du RemoteFX classique que le proxy ne décode pas) — « Canal + profondeur d'abord ».
- Vault : `ScreenProfile` (canaux `graphics`/`bitmap`, profondeurs 16/32, défauts), validé ; colonne `screen_profile JSONB` (migration 009, idempotente), lue par `Get` et `List` (un profil stocké invalide est une erreur, jamais « tout permis ») ; `PUT /vault/v1/accounts/{id}/screen-profile` : politique `vault:account:screen-profile`, refus audité au mieux, RDP seulement, audit `vault.screen_profile_set` avant le changement, `null` retire le profil.
- Gateway : `PUT /vault/accounts/{id}/screen-profile`, profil seul pris du client (champs connus), auteur et rôles du jeton, budget d'actions de compte ; capacité `accounts.screenProfile` (ADR-0131). OpenAPI (`ScreenProfile`, `PrivilegedAccount.screenProfile`), `docs/api/README.md`, architecture des données, invariants.
- Preuves : domaine (validation, 8 refus), service (droit, audit en panne fermé, refus audité, invalide, non RDP, retrait, compte désactivé), PostgreSQL (aller-retour, `List`, retrait, compte inconnu), Gateway (corps forgé : acteur, rôle, clé d'hôte et champ inconnu écartés ; `null`), processus réels sous mTLS (administrateur 200, opérateur 403, invalide 400, compte SSH 400, lecture, retrait). Contre-épreuve : contrôle du droit retiré, le test du service échoue. Le test mTLS donne maintenant `AUDIT_URL` au Vault : sans lui, le Vault refusait à raison (`503`).
- Reste (incréments 2 à 4) : le choix de l'opérateur à `connect`, appliqué par le proxy ; l'Admin UI ; la vérification contre les cinq Windows.

## 2026-11-20 — ADR-0132, incrément 2 : le choix de l'opérateur, du navigateur au client RDP

- Gateway : `POST /sessions/{id}/connect` lit un corps facultatif `{"screen":{"channel","colorDepth"}}`. L'appelant reste celui du jeton. Un corps illisible ou un `screen` mal typé donne `400`, sans rien relayer.
- Broker : `domain.ResolveScreen` lit le profil du compte au Vault (`GET /vault/v1/accounts/{id}`, `screenProfile`). Un champ absent prend le défaut. Une valeur inconnue donne `400`, une valeur hors du profil `403`, un Vault muet `503`. Dans tous ces cas, aucun scope n'est émis et rien n'est demandé au proxy. Un choix pour VNC donne `400`. Le choix résolu est écrit à `session.connect` (`screen_channel`, `color_depth`) et passé au proxy (`EstablishSessionRequest.screen_channel`, `color_depth`, champs 11 et 12 ; le proxy SSH ne les lit pas, le test de contrat le dit).
- Proxy : `validScreenChoice` refuse avant tout ticket un choix inconnu ou hors RDP. `sessionScreen` donne à la session son propre codec (`RDPCodec.WithScreen`) et journalise ce qui est demandé ; avec `SCREEN_RDPGFX=false`, `graphics` devient `bitmap`, ce qui est journalisé aussi. Un codec qui ne sait pas appliquer le choix n'ouvre pas la session.
- `pkg/rdp` : `MCSClientSettings.ColorDepth`. 16 bpp se demande comme FreeRDP le fait pour `/bpp:16` (`postBeta2ColorDepth` 0xCA03, `highColorDepth` 16, sans `WANT_32BPP`). 0 et 32 laissent la demande identique à l'octet près. 8, 15, 24 et 33 sont refusés.
- Preuves : domaine (9 cas) ; service (10 cas : défauts, choix permis, interdit, inconnu, Vault muet, VNC ; ni scope ni proxy après un refus, choix au proxy et à l'audit) ; contre-épreuve : sans `ResolveScreen`, 7 cas sur 10 échouent. Gateway : choix relayé, appelant forgé écarté, 4 corps refusés. Proxy : ticket, codec de session distinct, plafond, 5 refus, codec incapable. `pkg/rdp` : octets de CS_CORE à 0, 16 et 32 bpp, 4 profondeurs refusées.
- Non éprouvé : l'effet sur un vrai Windows (16 bpp demandé, chemin bitmap choisi). Ce sera l'incrément 4, en CI Windows. Restent l'Admin UI (incrément 3) et cette vérification.

## 2026-11-20 — ADR-0100, incrément 1 : Kerberos dans `pkg/rdp`

- **Fait** : `pkg/rdp/kerberos.go`, avec `github.com/go-krb5/krb5` v0.1.0, épinglé. Il obtient les tickets AS et TGS auprès d'un KDC explicite, en TCP et en AES seulement, sans DNS. Il construit l'AP-REQ avec authentification mutuelle et sous-clé, vérifie l'AP-REP, et écrit les jetons d'enveloppe scellés de la RFC 4121. Rien n'est encore branché à CredSSP.
- **Prouvé** :
  - 31 refus, un fuzzer, 20 mutations tuées sur 21 ;
  - contre un vrai KDC MIT sous Docker (`KERBEROS_INTEROP=1`), le ticket est vérifié par un accepteur qui ne détient que la clé du service.
- **Défaut de la bibliothèque, trouvé par le fuzzer** : `DecryptMessage` panique sur un chiffré trop court. La longueur est maintenant bornée et la panique rattrapée.
- **`govulncheck`** : aucune vulnérabilité appelée. `GO-2026-5932` (`x/crypto` v0.58.0), non appelée, existait déjà sur `main`.
- **Reste** : CredSSP et SPNEGO (incrément 2), les champs du Vault (incrément 3), Windows dans un domaine en CI (incrément 4).

## 2026-11-20 — ADR-0132, incrément 3 : le profil et le choix d'écran dans l'Admin UI

- Comptes : bouton « Profil d'écran » sur un compte RDP seulement (capacité `accounts.screenProfile`, grisé sans elle). Il ouvre un dialogue (`ScreenProfileDialog`) qui énonce et bloque les erreurs que le Vault refuserait. « Retirer le profil » envoie `null` ; un refus du serveur reste affiché dans le dialogue.
- Sessions : sous « Ouvrir l'écran » d'une session RDP, deux listes (canal, profondeur), sur « Défaut du compte » par défaut. N'est envoyé que ce qui a été choisi (`Api.connectScreen(id, screen)`), et la reconnexion garde le choix. Rien n'est proposé pour VNC.
- Preuves : 6 tests Vitest (`screenChoice.test.tsx`). Contre-épreuves : choix jamais envoyé → 1 échec ; contrôle du défaut retiré → 1 échec. Suite Admin UI : 294 tests verts, construction verte.
- Vu dans un vrai Chromium, à 1400 px et à 390 px, contre la Gateway du sandbox. Celle-ci tourne sur le checkout principal, antérieur aux #244 et #246 : la capacité y est inconnue et le bouton reste grisé, comportement fermé attendu. La capacité, le compte RDP et la session ont donc été simulés par le script de capture. L'enregistrement réel du profil n'a pas été éprouvé dans le sandbox.
- Reste l'incrément 4 : « bitmap » et 16 bits, contre les cinq Windows, en navigateur.

## 2026-11-20 — ADR-0100, incrément 2 : CredSSP et SPNEGO avec Kerberos

- **Fait** : `CredSSPClientConfig.Kerberos`. L'échange passe alors par Kerberos seul, sans repli vers NTLM :
  - un NegTokenInit qui ne propose que Kerberos 5 ;
  - l'AP-REP vérifié, et les `mechListMIC` dans les deux sens ;
  - `pubKeyAuth` et `authInfo` sous le contexte Kerberos.
- **Refus des identifiants** : un KDC qui les refuse se dit `ErrTargetCredentialsRefused`, donc `target_auth_failed`.
- **Prouvé** :
  - un faux serveur CredSSP, dont les MIC sont signés par la bibliothèque, va jusqu'à `authInfo` dans quatre variantes ;
  - six refus ;
  - aucun octet n'est envoyé à la cible quand le KDC refuse ;
  - 7 mutations tuées sur 10, les trois survivantes équivalentes ;
  - le KDC MIT, avec la pré-authentification exigée, donne les codes 24 et 6 ;
  - l'échange CredSSP complet passe avec de vrais tickets du KDC MIT, le serveur du test n'ayant que la clé du service.
- **Limite** : la bibliothèque aplatit le KRB-ERROR en texte, et le code y est lu. Une autre forme de texte ne donne pas de code.
- **Reste** : les champs du Vault (incrément 3), Windows dans un domaine (incrément 4).

## 2026-11-20 — ADR-0132, incrément 4 : le choix d'écran contre les cinq Windows

- `TestScreenFlow_RDPScreenChoiceInAHeadlessBrowser` (CI Windows, étape « The screen choice in a headless browser ») : profil `bitmap` seul, `graphics` refusé (`403`), puis `bitmap` et `16` choisis dans la page (`cdpPage.choose`), écran ouvert, touches dans Notepad. Le test exige la ligne du proxy, 16 bpp retenus par la cible, aucun résumé du pipeline graphique, et une relecture complète à la taille montrée.
- Proxy : `the target opened the screen at N bpp (M asked)` à chaque ouverture RDP (rien de la cible ni du compte).
- Mesuré (run 44788536601) : 16 bpp choisis par la cible sur les cinq jobs, y compris « 2022, 32 bpp » ; 19 à 25 images relues, dont 5 à 7 clés, à 698 × 888. Captures `browser-choice-*.png` jugées à l'œil (2022, 32 bpp) : choix visible dans la page, bureau entier, Notepad, texte tapé. La dernière image clé relue précède la frappe : le texte est dans les images partielles qui la suivent.
- ADR-0132 achevée : profil au Vault (#244), choix borné au Broker et appliqué au proxy (#246), Admin UI (#248), vérification Windows (#250).

## 2026-11-20 — ADR-0100, incrément 3 : le royaume et les KDC du compte, du Vault au proxy

- **Fait** :
  - `PUT /vault/accounts/{id}/kerberos`, avec la colonne `kerberos JSONB` (`010_kerberos.sql`) ; l'audit précède le changement, et seuls le royaume et les KDC sont pris du client ;
  - le proxy demande `TERMSRV/<nom épinglé>` et passe par Kerberos seul quand le royaume est là ;
  - un nom épinglé qui est une IP ferme Kerberos au réglage, au ré-épinglage et à la remise du secret.
- **Prouvé** :
  - le Vault, de l'application à HTTP, et PostgreSQL réel ;
  - la Gateway ;
  - le proxy face à une vraie cible TLS : aucun octet CredSSP vers la cible si le KDC est muet, alors que la contre-épreuve voit NTLM arriver ;
  - 20 mutations tuées sur 21, la survivante ayant montré une branche redondante, retirée.
- **Décidé, renversable** :
  - le principal de service est dérivé du nom épinglé, il n'est pas stocké ;
  - l'utilisateur est un nom du royaume, sans `DOMAINE\`.
- **Limites** :
  - pas de formulaire dans l'Admin UI ;
  - les échecs Kerberos autres que le refus d'identifiants restent `target_unreachable`.
- **Base de test** : un conteneur `obpg-kerberos` à part, sur le port 55432, pour ne pas toucher à la base du sandbox.
- **Reste** : l'incrément 4, Windows dans un domaine Samba AD en CI.

## 2026-11-20 — ADR-0100, incrément 4 : Kerberos contre un Windows contrôleur de domaine

- **Fait** : le Windows de dockur devient son propre contrôleur de domaine (`prepare.sh DOMAIN=kerberos`, `openbastion.test`), dans un job CI à part. Le domaine a un utilisateur avec ses clés AES, `TERMSRV/rdp-windows.test` est posé sur la machine, et le NTLM entrant est refusé.
- **Prouvé en CI** (`TestRDPWindowsKerberos`) :
  - Kerberos seul est accepté par Windows, avec les tickets du KDC de Microsoft ;
  - le proxy entier ouvre la session de l'utilisateur (1280×800, ouverture annoncée par Windows) ;
  - contre-épreuve : NTLM est refusé par la même cible (`0x80090302`) ;
  - un mauvais mot de passe s'arrête au KDC (code 24) et ressort en `target_auth_failed`.
- **Décidé, renversable** : Windows contrôleur de lui-même plutôt que Samba AD.
- **ADR-0100 est mise en œuvre.** Restent un formulaire dans l'Admin UI et un code d'échec Kerberos à part.

## 2026-11-21 — ADR-0100 : le formulaire Kerberos de l'Admin UI

- **Fait** :
  - bouton « Kerberos » sur un compte RDP, sous la capacité `accounts.kerberos` (Gateway) ;
  - dialogue : royaume et un à quatre KDC, nom du ticket affiché, « Revenir à NTLM » ;
  - refus annoncés avant l'envoi : royaume, KDC, doublon, IP épinglée, utilisateur `DOMAINE\`.
- **Prouvé** : trois tests du parcours et quatre mutations tuées ; les 297 tests de l'UI passent.
- **Documenté** : `docs/administration/privileged-accounts.md` a une section Kerberos.
- **Non éprouvé** : dans un navigateur réel.

## 2026-11-21 — ADR-0100 : le code de fin `kerberos_failed`

- **Fait** : un code de fin d'écran de plus, `kerberos_failed` (code 15). Le moteur RDP le donne pour un compte Kerberos qui échoue, sauf si les identifiants sont refusés : ce refus reste `target_auth_failed`, et un compte NTLM qui échoue reste `target_unreachable`. L'Admin UI a un texte pour ce code.
- **Prouvé** : le numéro sur le fil, proxycore, le moteur face à une vraie cible TLS avec sa contre-épreuve NTLM, et un cas « KDC injoignable » contre le Windows contrôleur de domaine. Deux mutations tuées.
- **Décidé, renversable** : un code ajouté au contrat d'ADR-0071 ; aucun événement d'audit nouveau.

## 2026-11-21 — Correction : la chrominance AYCoCg du planar RDP 6.0

- **Corrigé** : `decodeRDP6AYCoCg` décale maintenant la chrominance de `CLL - 1` avant de la lire comme signée, comme NSCodec, FreeRDP et MS-RDPEGDI. Avant, le signe se perdait à partir de `CLL` 2.
- **Prouvé** : test rouge sur l'échantillon réel du fond d'écran bleu, qui sortait (107, 234, 0) et sort maintenant (3, 103, 219) ; cas existants et fuzzers inchangés.
- **Constat sur l'ancienne note** : la « rouge et bleu inversés » qu'elle évoquait n'en était pas une. FreeRDP range ses plans dans l'ordre B, G, R, et lit donc Cg, Co, Y ; la formule est la même que celle de NSCodec, sans inversion.
- **Non éprouvé** : on ne sait pas si les Windows de la CI envoient de l'AYCoCg à `CLL` 2 ou plus sur ce chemin.

## 2026-11-21 — ADR-0099, incrément 1 : la licence RDS complète, en mémoire

- **Fait** : `CompleteLicensing` mène l'échange complet de MS-RDPELE :
  - les clés, avec RC4 et le MAC ;
  - le défi de plateforme et sa réponse ;
  - la licence émise ou mise à niveau, gardée dans `LicenseCache` (en mémoire, une par cible et par utilisateur) ;
  - la licence présentée de nouveau, et oubliée si elle est refusée.
  Le proxy partage un cache entre ses sessions.
- **Vérifié** ligne à ligne contre le client de FreeRDP 3.15. Les exemples de MS-RDPELE n'ont pas pu être lus.
- **Prouvé** :
  - contre un hôte de licences du test, qui a ses propres clés : émission, présentation, mise à niveau, `VALID_CLIENT` après le défi, huit refus ;
  - un fuzzer ;
  - 12 mutations tuées sur 12, après deux trous refermés dans les tests.
- **Non éprouvé** : contre un vrai RDSH licencié (incrément 2, sixième cible CI).
- **Mode par appareil** : non pris en charge ; documenté.

## 2026-11-21 — CI Windows, cas « B » (cible perdue) : ce que disent les runs, et le pouls de l'invité

- **Mesure** sur les 20 jobs Windows en échec entre le 15 et le 20 novembre : 4 sont le cas B, une cascade où toutes les connexions suivantes échouent (runs 44633225741, 44639888735, 44719104004 ; le 44808411211 est autre chose, des sessions que Windows termine, sur une branche Kerberos). Les autres sont des tests navigateur isolés.
- **Points communs des trois cas B** :
  - tous sur Windows Server 2022, « session none » ;
  - tous pendant ou juste après `TestRDPWindows_ExtendedKeys` (Ctrl+Échap, puis la touche Windows : le menu Démarrer s'ouvre), dans le test lui-même ou dans `TestRDPWindows_Measure` qui le suit ;
  - la cible se tait en pleine session (0 octet à partir de « typing »), puis répond au TCP sans jamais répondre à X.224 ;
  - QEMU tient un cœur à 100 %.
- **Fait nouveau** : la boucle SYSTEM qui copie les journaux sur le partage toutes les 30 s s'arrête d'abord, 30 s à 2 min avant RDP :
  - 44719104004 : dernière copie à 10:37:42Z, `ExtendedKeys` commence à 10:37:46, la perte arrive vers 10:40 ;
  - 44633225741 : dernière copie à 23:11:05Z, Windows se tait vers 23:11:44 ;
  - un `logoff-request` reste sur le partage, jamais traité.
- **Conséquence** : le « OpenBastion café » qu'`ExtendedKeys` lit à la place de « /@€ » (vu aussi par la session « travail-en-cours ») est la copie périmée du test précédent, pas une touche étendue mal reçue.
- **Ajouté** pour le prochain cas B :
  - **pouls de l'invité** (`oem/rdp-setup.ps1`, tâche `OpenBastionGuestPulse`, priorité normale, processus en priorité haute) : toutes les 5 s, une ligne `OBPULSE` sur COM1, que QEMU écrit dans la sortie du conteneur (`-serial mon:stdio`), indépendante du partage et de RDP, ainsi que dans `rdp-events/guest-pulse.txt`. Elle donne les processus qui ont pris un cœur dans l'intervalle (en % d'un cœur, avec leur session), l'état de TermService, les connexions sur 3389, les sessions, la mémoire libre et l'âge de la dernière copie ;
  - **`guest-state.sh`** : les 36 dernières lignes du pouls (`docker logs`, sinon `/run/shm/qemu.pty`), et l'âge d'`export-status.txt` sur le partage ;
  - **trois tests qui attendent `kbd.txt`** (disposition du clavier, saisie Unicode, touches étendues) : quand la boucle n'a rien copié pendant leur attente, ils disent « l'invité ne copie plus, la cible se perd » au lieu d'accuser le clavier. Test unitaire et contre-épreuve.
- **Éprouvé hors Windows** :
  - le script analysé par le parseur de PowerShell (`pwsh`) : 0 erreur ;
  - le pouls exécuté 12 s sous `pwsh` Linux : la ligne se forme, et la boucle survit aux commandes absentes et à un COM1 refusé ;
  - `guest-state.sh` exécuté contre un faux conteneur.
- **Non éprouvé** : que Windows ouvre COM1 et que QEMU en rende la sortie. Un job vert le dira (lignes `OBPULSE` dans `guest-screen.txt`).

## 2026-11-21 — ADR-0099, incrément 2 : la licence RDS contre un Windows hôte de sessions

- **Fait** : une sixième cible Windows en CI. C'est un hôte de sessions avec son propre serveur de licences, en mode par appareil sur la machine de test.
- **Appris du vrai Windows**, quatre écarts que l'hôte de l'incrément 1, écrit d'après ma lecture de la spécification, ne montrait pas :
  - la clé est celle du dernier certificat de la chaîne ;
  - la chaîne finit par un bourrage de 8 + 4n octets ;
  - `flagsHi` est à ignorer ;
  - le certificat propriétaire doit être lu.
  Chaque refus de licence dit maintenant ce qui a échoué.
- **Prouvé** : la session s'ouvre sur un vrai hôte de sessions, à travers sa demande de licence réelle.
- **Non prouvé contre Windows** : l'émission et la présentation d'une licence. Pendant sa période de grâce, l'hôte ne licencie personne (« issued 0 », mesuré). Il faudrait un serveur de licences activé et pourvu de licences, et forcer la fin de la grâce est écarté.
- **Une fois** : des refus TLS de Windows (événement 139, `SEC_E_CERT_UNKNOWN`), alors que la cible était saine. Run 44905986307.

## 2026-11-21 — ADR-0133 : canal chiffré pour la saisie opérateur RDP/VNC

- **Décision** : la PR #260 retient le chiffrement pour le proxy (ECDH P-256 éphémère, HKDF-SHA-256, AES-256-GCM et données associées liées à la session, au jeton et au protocole) ainsi qu'une empreinte salée pour l'audit.
- **Frontière de confiance** : la Gateway relaie le ciphertext, mais sert aussi l'Admin UI. Une Gateway saine ne voit pas le mot de passe en clair ; une Gateway compromise peut servir une UI modifiée et le lire avant chiffrement. Ce n'est pas un chiffrement opaque contre la Gateway.
- **Périmètre** : le parcours A (credential Vault) reste distinct du parcours B (saisie opérateur). Aucun canal B SSH n'est défini.

## 2026-11-21 — ADR-0133, incrément 1a : empreinte salée et marqueur opérateur

- **Fait** : l'empreinte du mot de passe opérateur est salée partout (SHA-256(sel ‖ texte), sel aléatoire de 16 octets par saisie) : chemin commun (`InjectSecret`), marqueur SSH, audit SSH et audit du proxy écran.
- **Fait** : le Video Recorder accepte le marqueur `secret_paste_started` / `operator`, avec taille, sel et empreinte (protobuf, application, PostgreSQL `003_video_paste_events.sql`, mémoire). La Gateway le relaie et l'Admin UI l'affiche en relecture.
- **Correction** : la contrainte SQL exige désormais les colonnes non nulles ; le test PostgreSQL avait détecté qu'un `CHECK` seul laissait passer un marqueur sans empreinte lorsque la valeur était `NULL`.
- **Prouvé** : refus des marqueurs Vault avec empreinte et des marqueurs opérateur sans empreinte ou contenant le texte à la place ; aller-retour PostgreSQL réel ; 298 tests UI.
- **Reste (incrément 1b)** : canal chiffré du flux d'écran, jetons à usage unique et route interne du proxy. L'implémentation et la validation navigateur réelles du parcours complet restent donc partielles.
- **Intégration documentaire** : les changements de la PR #260 sont intégrés dans la branche de la PR #261 ; l'ADR SSH est renuméroté ADR-0134 pour éviter le doublon.

## 2026-11-21 — ADR-0134 : client SSH standard et step-up MFA lié à l’action

- **Proposé** : ADR-0134 décrit le parcours OpenSSH → SSH Proxy avec ticket à usage unique, puis le step-up `secret:inject` réalisé dans l’Admin UI par TOTP ou WebAuthn. Il complète ADR-0097 sans réécrire ses décisions acceptées.
- **Frontières clarifiées** : SSH client-proxy et SSH proxy-cible sont deux transports distincts terminés par le proxy ; HTTPS transporte le challenge/la preuve MFA et mTLS protège les appels internes. Le credential Vault n’est remis qu’au proxy propriétaire puis envoyé à la cible dans le flux SSH. Aucun chiffrement opaque de bout en bout client-cible n’est revendiqué.
- **Documentation alignée** : les deux phrases historiques de `docs/api/grpc/README.md` qui disaient que l’Admin UI n’était pas raccordée sont corrigées ; le contrat ADR-0097 §12 et le composant `SecretInjection` montrent déjà l’intégration.
- **Limites non levées** : WebAuthn réel en navigateur contre une cible SSH, course révocation/frappe, focus/invite masquée et copies résiduelles mémoire restent à prouver ou à accepter explicitement ; le parcours B reste interdit.
- Aucun code produit ni contrat API modifié par la contribution documentaire de la PR #261. Les tests runtime de cette contribution n’ont pas été relancés.

## 2026-11-21 — ADR-0134 : la recette du client SSH standard et du step-up WebAuthn

- **Inventaire** : les tests unitaires couvraient déjà l'essentiel (grant et challenge, concurrence, clé d'hôte, enregistrement exigé, shells multiples, révocation, purge). Manquaient un OpenSSH réel, une vraie cérémonie WebAuthn de bout en bout, les refus sur processus réels, et les preuves « rien dans les arguments ni dans le presse-papiers ».
- **`TestADR0134_OpenSSHAndAWebAuthnStepUpInARealBrowser`** (étape navigateur du job « Integration ») :
  - huit services réels ;
  - OpenSSH, avec le ticket donné par `SSH_ASKPASS` depuis un fichier 0600 et la clé d'hôte du proxy épinglée ;
  - un rôle strict enrôle sa clé dans l'Admin UI (Chrome, authentificateur virtuel CDP), puis saisit le secret avec elle, et la cible le reçoit à une invite masquée ;
  - refusés : ticket rejoué, ticket d'une session terminée, assertion rejouée, signature altérée, cérémonie annulée, session terminée entre challenge et clé (et OpenSSH coupé) ;
  - ni ticket ni credential dans les arguments de `ssh`, dans ce qu'il reçoit, ni dans les journaux de sept services ; zéro appel au presse-papiers ;
  - 20 s en local.
- **Contre-épreuves** (toutes échouent comme il faut) : ticket non consommé ; cible qui renvoie la saisie ; signature non altérée ; challenge non consommé **et** compteur ignoré. Chacun des deux derniers, retiré seul, laisse le rejeu refusé : deux verrous indépendants.
- **B03** : `TestMFAActionStepUp_EachFieldOfTheTupleIsBound`, chacun des cinq champs du tuple pris seul. Contre-épreuve : protocole retiré de la comparaison.
- **C04** : le test TOTP multi-processus vérifie en plus qu'aucun code du step-up ni le champ `totp_code` n'est dans les journaux. Pas de contre-épreuve : aucun service ne journalise le code, il n'y a rien à retirer.
- **Rapport** : la recette critère par critère est dans ADR-0134 §4 et §4 bis (57 sur 59). A06 dépend du déploiement. H08 (risques P1 d'ADR-0097) et le statut `Accepté` reviennent au propriétaire.
- **Défaut relevé** : après une fin de session, le détail ouvert dans l'Admin UI reste affiché « Active ». La saisie y est refusée (`409`).
- **Environnement local** : le Go du snap ne répondait plus depuis le redémarrage (snapfuse). Go 1.27.4, la version de la CI, est installé dans `~/sdk/go1.27.4`, et les contrats Protobuf sont régénérés avec `~/go/bin/buf`.
- **Statut** : ADR-0134 passe à `Accepté` le 21 novembre 2026, sur décision du propriétaire (« Oui », après la recette). Les risques P1 d'ADR-0097 (H08) restent ouverts et suivis dans `docs/security/known-limitations.md` ; ADR-0134 entre aux invariants (`.agents/architecture/invariants.md`).

## 2026-11-21 — CI Windows, cas « B » : la mise à jour automatique d'Edge fige l'invité

- **Le pouls (#258) l'a nommée**, deux fois sur deux, dans le job « 2022, 16 bpp, session none, fr-FR » de la #263 :
  - run 44925111235, première tentative : `MicrosoftEdgeUpdate` monte à 16:44:23 (50 à 61 % d'un cœur) ; son installeur `setup` prend 82 à 99 % à 16:44:33, l'instant même de la dernière copie sur le partage ; le noyau (`System`) prend 176 à 187 %, soit les deux cœurs, à 16:44:53 ; le pouls se tait à 16:45:24, et l'horloge de la console reste figée à 8:45 ;
  - seconde tentative (job 136920101317) : même suite, `MicrosoftEdgeUpdate` à 87 %, puis `setup` à 100 %, puis `System` à 148 %, à 17:22.
- **Ce qui s'accorde** :
  - Windows Server 2019 n'embarque pas Edge, et toutes les pertes relevées étaient sur 2022 ;
  - la perte tombe toujours au même moment de la séquence de tests (vers `ExtendedKeys` et `Measure`), parce qu'elle suit un délai depuis le démarrage, pas une touche envoyée.
- **Ce qui reste inconnu** : pourquoi l'installeur d'Edge pousse le noyau à saturer les deux cœurs jusqu'au gel (disque, Defender, pilote). On en retire le déclencheur, pas la cause profonde.
- **Correctif** (`oem/rdp-setup.ps1`, machine de test seulement) :
  - la mise à jour d'Edge est coupée : politique `EdgeUpdate` (`UpdateDefault=0`, `AutoUpdateCheckPeriodMinutes=0`), services `edgeupdate`, `edgeupdatem` et `MicrosoftEdgeElevationService` arrêtés et désactivés, tâches `MicrosoftEdgeUpdate*` désactivées ;
  - ce qui a été coupé est écrit dans `rdp-events/edge-update.txt` ;
  - le pouls donne aussi le chemin de l'exécutable le plus actif (`top-path`).
- **À juger** : l'absence de cas B sur plusieurs matrices Windows. S'il revient, le pouls et `top-path` nommeront le suivant.

- **Fait** :
  - l'empreinte d'un mot de passe de l'opérateur est salée partout : SHA-256(sel ‖ texte), avec un sel aléatoire de 16 octets par saisie. C'est le cas dans le chemin commun (`InjectSecret`), le marqueur SSH, l'audit SSH et l'audit du proxy écran ;
  - le Video Recorder accepte un marqueur `secret_paste_started` / `operator`, avec taille, sel et empreinte (protobuf, application, PostgreSQL `003_video_paste_events.sql`, mémoire). La Gateway le relaie et l'Admin UI l'affiche en relecture.
- **Trouvé en chemin** : la première contrainte SQL laissait passer un marqueur de l'opérateur sans empreinte, car un CHECK sur NULL passe. Le test PostgreSQL l'a vu ; les colonnes sont maintenant exigées NOT NULL.
- **Prouvé** :
  - chaque couche refuse un marqueur du Vault avec empreinte, et un marqueur de l'opérateur sans empreinte ou avec son texte à la place ;
  - aller-retour PostgreSQL réel ;
  - 298 tests de l'UI.
- **Reste** (incrément 1b) : le canal chiffré du flux d'écran, les jetons à usage unique et la route interne du proxy.

## 2026-11-21 — ADR-0133, incrément 1b : le canal chiffré du flux d'écran

- **Fait** :
  - le `HELLO` porte la clé ECDH P-256 de la session, et le message `InputPaste` arrive chiffré ;
  - la cryptographie : HKDF-SHA-256 lié au jeton et aux deux clés, puis AES-256-GCM lié à session, jeton et protocole ;
  - le relais prend le jeton avant de déchiffrer, puis suit le chemin commun d'ADR-0097 ;
  - le registre du proxy écran tient les jetons : une fois, 60 s, une session ;
  - route interne `POST /internal/v1/authorize-paste`, réservée au Broker, et RPC `ProxyControl.AuthorizePaste`.
- **Décidé, renversable** :
  - HKDF de `golang.org/x/crypto`, déjà dépendance du dépôt ;
  - `pkg/proxycore` passe à `go 1.26.0`. Les images se construisent depuis `go.work` (go 1.26.0).
- **Prouvé** :
  - sur le vrai relais : tapé une fois, puis quatre refus audités ;
  - 6 mutations tuées sur 6 ;
  - `-race`, fuzzer, test de contrat.
- **Trouvé en chemin** : le lecteur de proto du test de contrat lit un message jusqu'à la prochaine ligne qui commence par `}`. Un message vide sur une ligne (`{}`) avale donc le suivant. La réponse est écrite sur deux lignes, avec un commentaire.
- **Reste** : le Broker et la Gateway, puis l'Admin UI.

## 2026-11-21 — ADR-0133, incrément 2 : l'autorisation d'une saisie

- **Fait** :
  - routes publiques `secret-paste-step-up` et `secret-paste`, qui ne prennent que la preuve du facteur ;
  - Broker : `AuthorizeOperatorPasteWithStepUp`. Facteur pour `secret:paste`, relecture, consommation, jeton de 32 octets remis au proxy écran (60 s), audit, puis le même jeton au navigateur ;
  - pas de saisie pour SSH, qui n'a pas de flux d'écran.
- **Prouvé** :
  - VNC et RDP de bout en bout dans le Broker, six refus ;
  - la Gateway ne fait passer que la preuve ;
  - 3 mutations tuées sur 3 ; contrat.
- **Reste** : l'Admin UI (incrément 3).

## 2026-11-21 — ADR-0133, incrément 3 : l'Admin UI

- **Fait** : bouton « Saisir un mot de passe… » dans l'écran (capacité `secrets.paste`), champ masqué, facteur, chiffrement WebCrypto, envoi `InputPaste`.
- **Prouvé** : vecteur à réponse connue commun au Go et au navigateur ; le mot de passe ne part jamais vers l'API ; 4 mutations tuées sur 4.
- **Reste** : le parcours dans un vrai navigateur, contre le proxy réel.

## 2026-11-21 — Admin UI : le détail d'une session terminée ailleurs ne reste plus « Active »

- **Défaut relevé par la recette d'ADR-0134** : une session terminée ailleurs restait affichée « Active » dans son détail ouvert. Le Broker refusait bien ce qu'on lui demandait (`409`), mais la page ne le reflétait pas.
- **Correctif** : un `409` sur une action de la session affichée fait relire la session (`GET /sessions/{id}`). Sont concernés : le step-up et la preuve de la saisie du secret (`SecretInjection`, propriété `onConflict`), l'ouverture de l'écran, et les décisions (approuver, refuser, mettre fin). Si la session n'est plus active, son statut s'affiche, ses boutons d'action disparaissent et la page le dit (`sessions.detail.noLongerActive`). Un `409` qui ne tient pas au statut (une cible non épinglée, par exemple) laisse la session telle quelle et son message seul.
- **Preuves** : `SessionStaleStatus.test.tsx`, 3 cas (saisie refusée, écran refusé, `409` sans rapport avec le statut). Contre-épreuve : sans la relecture, les trois échouent. Suite de l'Admin UI : 301 tests verts, construction verte.

## 2026-11-21 — ADR-0133, incrément 4 : la saisie de bout en bout, trois défauts corrigés

- **Défauts** : la Gateway, la limite de lecture du proxy, puis sa lecture WebSocket rejetaient chacune un `InputPaste` ; aucune saisie n'aurait atteint une cible. Chacun est corrigé, avec son test unitaire et sa contre-épreuve.
- **Prouvé** :
  - sur processus réels (VNC, cible simulée ; TigerVNC réel en CI) : le mot de passe tapé ; trois refus audités (jeton inventé, autre session, rejeu) ; l'empreinte salée vérifiée ; rien en clair dans le stockage, l'audit ou les journaux ;
  - dans Chromium : le code du proxy ouvre ce que l'Admin UI a chiffré.
- **Reste** : un test unique navigateur et processus réels ; RDP dans un Windows réel.

## 2026-11-22 — ADR-0133, incrément 5 : la saisie d'un seul tenant, du bouton à la cible

- **Prouvé** : `TestScreenFlow_VNCInAHeadlessBrowser` enchaîne la connexion avec second facteur dans Chrome, le bouton de saisie, le facteur, et les touches reçues par la cible VNC (TigerVNC réel en CI). L'empreinte salée de l'enregistrement est vérifiée ; rien en clair dans le stockage, l'audit ou le journal du proxy. Contre-épreuve : sans le correctif de lecture du proxy, le test échoue.
- **Reste** : RDP dans un vrai Windows (décision du propriétaire).

## 2026-11-22 — ADR-0133, incrément 6 : la saisie RDP dans un vrai Windows

- **Décision** : un mot de passe de test inventé et sans valeur peut être tapé dans le Windows de CI (propriétaire, 22 novembre 2026).
- **Test** : `TestScreenFlow_RDPOperatorPasteInAHeadlessBrowser` (`windows-rdp.yml`). La page saisit le mot de passe dans Notepad ; recopié par le presse-papiers, il est vérifié ; l'empreinte salée de l'enregistrement est vérifiée. En CI seulement.

## 2026-11-22 — ADR-0116, incrément 1 : chaque ligne de session est signée

- **Fait** : HMAC-SHA-256 par ligne `sessions` sous `SESSION_METADATA_HMAC_KEY_FILE` (jamais dans PostgreSQL), révision par compare-and-swap, vérification à chaque lecture, migration 007 avec fenêtre de maintenance, historique `legacy_unverified` en lecture seule, refus des actions privilégiées sur une ligne non attestée. Compose : la clé tirée une fois par le job `pki`.
- **Prouvé** : chaque colonne protégée modifiée en SQL est vue (PostgreSQL réel) ; rotation, révisions monotones entre réplicas, balayages, legacy, migration ; contre-épreuves.
- **Limite** : le rejeu d'une ancienne ligne entière n'est pas encore détecté (incrément 2 : la tête dans l'Audit Service).
- **Sandbox** : un volume Base44 qui contient une session active, une expiration non auditée ou une dette envers le Vault empêche le Broker de démarrer (la migration le dit) ; terminer les sessions ou `down -v`.

## 2026-11-22 — ADR-0116, incrément 2 : la tête de chaque session dans l'Audit Service

- **Fait** : `session.metadata_attested` et `session_metadata_heads` dans une transaction ; routes internes réservées au Broker ; le Broker atteste chaque changement validé et ne le confirme qu'ensuite.
- **Prouvé** : suite, idempotence, refus (retour en arrière, fourche, saut), tête altérée refusée, tête vérifiable après archivage ; entre deux vrais processus, la tête suit l'expiration avec l'empreinte du signataire indépendant ; contre-épreuves.
- **Limite** : la lecture ne compare pas encore la ligne à la tête (incrément 3) ; le rejeu d'une ancienne ligne n'est donc pas encore refusé.

## 2026-11-22 — ADR-0116, incrément 3 : chaque lecture compare la ligne à sa tête

- **Fait** : `Get` compare la ligne à la tête de l'Audit Service, sans cache. Une ancienne ligne restaurée est refusée, une ligne altérée aussi, et une ligne d'une révision d'avance est réparée. Sans Audit Service, la lecture échoue fermée.
- **Prouvé** : huit cas sur PostgreSQL réel ; entre deux vrais processus, une sauvegarde remise en place est refusée par le vrai Broker ; contre-épreuves.
- **Reste** : la rotation (ré-attestation), les rôles PostgreSQL distincts, la mesure de la latence.



## 2026-11-22 — Clôture de vérification ADR-0113 / ADR-0119

- **Périmètre contrôlé** : façade `GET /audit/secret-injections`, autorisation Authorization, frontière mTLS Audit Service, projection JSON, pagination et états Admin UI. Aucun élargissement de la capacité `verify-chain` et aucun changement de contrat public.
- **Autorisation** : la Gateway exige le couple exact ressource `audit:secret-injections:all` / action `audit:secret-injections:read` ; les rôles sont ceux du jeton vérifié. Les politiques évaluent les deux dimensions conjointement (`Policy.Matches`) et refusent si l’une ne correspond pas. L’absence de politique renvoie `403` sans appeler l’Audit Service ; une panne Authorization renvoie `503`.
- **Frontière mTLS** : l’Audit Service admet `api-gateway` et `admin-cli` sur `GET /audit/v1/secret-injections`, mais seul `admin-cli` sur `GET /audit/v1/verify-chain`. Le test de règles ajoute un refus explicite de `api-gateway` sur `verify-chain` (ADR-0119).
- **Projection et audit** : le DTO ne contient que des métadonnées d’injection ; le test HTTP vérifie l’absence de credential, scope Vault, grant/preuve MFA et contenu tapé. La lecture porte `Cache-Control: no-store` et ne modifie pas la chaîne ; les tests de réconciliation couvrent aussi l’absence de mutation des archives.
- **Bornes et pagination** : plafond 500, validation du curseur canonique, ordre newest-first et pagination stable sont couverts côté Audit Service. Les tests Gateway ajoutés vérifient le relais du plafond 500 et du curseur, et le rejet d’une limite 501, d’un curseur non canonique et de paramètres forgés avant tout appel Authorization/Audit.
- **Admin UI** : les tests couvrent maintenant explicitement chargement, liste vide, erreur `503` sans diagnostic interne, refus `403`, pagination, couverture d’archives incomplète et avertissement `outcome_unknown` sans action de réinjection. `completed` est affiché comme « Terminé (audit) », sans prétendre prouver la réception intégrale par la cible.
- **Modifications de tests de cette clôture** : refus Gateway explicite sur `verify-chain` ; assertion d’absence des champs sensibles dans la projection ; tests de bornes/cursor Gateway ; tests UI chargement/vide/503.
- **Validations locales** : `go test ./services/access/authorization/... ./services/recording-audit/audit-service/... -count=1` et `go test -race` sur les mêmes modules : PASS ; `npm ci --ignore-scripts` (Admin UI : 147 paquets ; icônes : 51 paquets) : 0 vulnérabilité signalée par chaque audit npm ; build `@openbastion/icons` : PASS ; `npm test` Admin UI : PASS, 313 tests / 37 fichiers ; `npm run build` (TypeScript + Vite production) : PASS. Vite signale seulement un chunk JavaScript de production supérieur à 500 kB.
- **Validation non exécutée** : les tests Go de la Gateway n’ont pas pu compiler dans ce worktree car les artefacts Protobuf ignorés (`proto/recording/v1`) ne sont pas générés et `buf` n’est pas disponible sur LT209227. Aucun test Gateway n’est déclaré PASS sur cette machine ; la CI de la PR doit fournir cette validation.
- **État documentaire** : `docs/roadmap.md` reflète désormais les fonctionnalités livrées et distingue le suivi CI PostgreSQL restant ; `.agents/tasks/backlog.md` ne présente plus la façade comme un prototype à intégrer. Les deux index ADR contenaient déjà ADR-0113 et ADR-0119 : aucun changement d’index nécessaire. Les décisions acceptées ADR-0113 et retirée ADR-0119 ne sont pas réécrites.
- **Limites séparées** : les politiques historiques avec `action_pattern=*` restent à durcir pour compatibilité ; elles ne remettent pas en cause le contrôle conjoint des politiques nouvelles et ne sont pas un reliquat fonctionnel de la façade ADR-0113. Le parcours PostgreSQL 16 archive → redémarrage → relecture est documenté comme passé localement, CI à confirmer.


## 2026-11-22 — Audit ciblé P0 et clôture Admin UI ADR-0080

- **PR #277** : fusionnée dans `main`, commit `8185f50beabb57982393b98a6264b3edb4adc057`. Les 11 contrôles requis ont passé (Go, vet, gofmt, unit, race, Trivy, govulncheck/npm audit, Docker Compose full MVP, intégration processus réels, version SemVer, Admin UI et PostgreSQL 16) ; DCO passé. Branche distante et locale `docs/adr-0113-closure` supprimées, worktree de clôture retiré.
- **SI-02 reste le seul blocage technique majeur** : l'E2E TigerVNC + oracle X11 prouve la frappe Unicode et l'absence de frappe après acquittement de révocation ; une révocation déclenchée au milieu d'une frappe déjà en cours n'est pas encore prouvée.
- **ADR-0115** : `RLIMIT_CORE=0`, `PR_SET_DUMPABLE=0` et purge des buffers contrôlés sont livrés. Les copies Go/GC/TLS, chaînes immuables, swap et mémoire noyau restent hors garantie ; aucune promesse d'effacement complet.
- **ADR-0116** : incréments 1 à 4 livrés sur `main` : HMAC par ligne, tête indépendante Audit, comparaison à chaque lecture, réparation d'une révision d'avance, ré-attestation sous la nouvelle clé et séparation des rôles PostgreSQL. Le job Compose complet est dans la CI. Reste un benchmark de débit/latence sous concurrence et mTLS, non bloquant pour l'intégrité.
- **ADR-0133** : parcours de saisie opérateur VNC/RDP livré. `TestScreenFlow_RDPOperatorPasteInAHeadlessBrowser` passe dans cinq configurations Windows Server 2019/2022, dont clavier `fr-FR`, workflow Windows RDP run `44976798904`. Les limites Gateway compromise, chaîne JavaScript et focus visible restent dans le modèle.
- **SI-03** : test multi-processus `outcome_unknown` sans retry ; archivage PostgreSQL 16 → redémarrage Audit Service → réconciliation exécuté et passé dans le job PostgreSQL 16 du run CI `45023573283` (PR #277). La vérification manuelle de la cible reste obligatoire pour un résultat ambigu.
- **ADR-0080 — Admin UI** : `Sessions > Historique` et `Sessions > Enregistrements` sont raccordés aux routes Gateway. Tests ajoutés pour filtres texte/statut/protocole, curseurs aller/retour et avertissement de troncature. `SessionViews.test.tsx` : 10 tests passés. Suite complète Admin UI : **315 tests / 37 fichiers PASS** ; `tsc --noEmit` et build Vite production PASS. Le bundle JS principal fait 756,20 kB minifié (215,40 kB gzip) : avertissement Vite > 500 kB, non bloquant.
- **Dépendances/tests locaux UI** : `npm ci` Admin UI : 147 paquets, 0 vulnérabilité ; `npm ci` icônes : 51 paquets, 0 vulnérabilité ; build `@openbastion/icons` réussi. `make ui-test ui-build` PASS, y compris les contrôles de contraste et de couleurs de l’UI.


## 2026-11-22 — SI-02 : test déterministe de révocation sur frappe TigerVNC réelle (CI en attente)

- **Cible et oracle** : le job PostgreSQL démarre TigerVNC `X509Plain` avec un mot de passe PAM aléatoire de 128 caractères hexadécimaux ; une valeur de 4 Kio dépassait la limite pratique de l'authentification PAM TigerVNC et faisait échouer tous les parcours réels avant l'injection. `xev` reste l'oracle indépendant côté serveur X11 ; le test compte les événements `KeyPress` réellement reçus, pas les appels `Write` du proxy. La commande `--env`, exécutée dans le même step GitHub Actions que le démarrage, réutilise la variable `VNC_PLAIN_PASSWORD` exportée par le shell.
- **Course déterministe** : `gatedTCPRelay` transmet le flux TLS par tranches de 64 octets jusqu'à ce que l'oracle voie les premiers événements clavier, puis retient les octets chiffrés restants en mémoire. Le test attend la réponse d'injection, vérifie qu'un préfixe strictement partiel est arrivé, révoque la session et attend la fermeture du flux par le proxy. Le relais abandonne alors les octets non transmis.
- **Assertion cible** : après l'acquittement de révocation et la fermeture du relais, le test surveille pendant 250 ms que le nombre et la séquence des `KeyPress` X11 restent inchangés. Le test échoue si la cible a reçu la totalité des 128 frappes avant la révocation, si aucun octet n'était retenu, si le relais reste ouvert ou si un événement arrive après l'acquittement.
- **Limite de la preuve** : le relais est un instrument de test qui retient des octets TLS ; il ne déchiffre pas les credentials. Le résultat établit la coupure d'un flux réseau en cours et l'absence d'événement ultérieur sur cette cible TigerVNC, pas une garantie universelle pour tous les serveurs RFB ni une annulation des frappes déjà reçues. La réussite de l'intégration PostgreSQL CI est obligatoire avant de reclasser SI-02.
- **Correction après CI run `45078587682`** : le premier montage utilisait 4 096 caractères à la fois comme mot de passe PAM de la cible et comme secret injecté ; TigerVNC/PAM refusait l'authentification, faisant échouer les cinq scénarios sur cible réelle avant SI-02. Le montage utilise désormais un secret aléatoire de 128 caractères hexadécimaux (compatible PAM), masque sa valeur dans les logs, compare les frappes X11 au préfixe attendu et le relais ne lit que 64 octets par tranche, ce qui permet de retenir une partie du flux sans surdimensionner le mot de passe de connexion.
- **Validation locale** : `make build vet` : PASS ; compilation de `test/integration/...` sans exécution : PASS ; `go test -race -count=1 ./pkg/vnc ./services/proxy/rdp-vnc-proxy/internal/infrastructure ./services/proxy/ssh-proxy/internal/infrastructure` : PASS ; `bash -n test/integration/testdata/vnc/target.sh` : PASS ; parsing YAML `postgres.yml` : PASS ; `git diff --check` : PASS. `Xtigervnc` et `TEST_DATABASE_URL` ne sont pas disponibles sur LT209227, donc l'E2E TigerVNC réel attend la CI PostgreSQL.


## 2026-11-23 — SI-02 : correction de l'identité du demandeur dans le test réel

- **Échec observé** : le job PostgreSQL 16 du run CI `45121879161` démarre TigerVNC et exécute le parcours réel, mais `TestScreenFlow_VNCFromThePublicAPIToTheTargetAndBack_AcrossRealProcesses/SI-02` s'arrête sur `403` à la demande de step-up (`screen_flow_test.go:410`). Le test créait cette session avec le jeton `screen-operator` (`screen-ops`), alors que les politiques exactes `vault:account:screen_real_si02` et `secret:inject:account:screen_real_si02` appartiennent au rôle `screen-stepup`. Le refus Authorization était correct : le scénario utilisait la mauvaise identité.
- **Correction** : le parcours SI-02 crée, connecte, authentifie, injecte et révoque la session avec le jeton MFA enrôlé (`mfa.token`), comme le parcours d'injection de référence. Le jeton `screen-operator` n'est plus passé au helper ; aucune politique ni contrôle d'autorisation n'est élargi.
- **Échec CI indépendant** : le job Compose du même run a échoué pendant `make proto-tools`, lorsque `GOPROXY=direct` a subi `connection reset by peer` en résolvant `go.lsp.dev/pkg` (dépendance transitive de Buf). Le job Compose n'a pas commencé le parcours Compose. Les autres jobs de compilation/génération Protobuf du run ont passé ; cet échec réseau n'est pas attribué au code applicatif et doit être revalidé au prochain run.
- **État** : le correctif du test est en attente de validation par le job PostgreSQL 16 avec TigerVNC réel. Le test n'est pas clôturé et SI-02 reste P1 bloquant jusque-là.


## 2026-11-23 — SI-02 : le TLS record monolithique empêchait la course en milieu de frappe

- **Run** : CI #984, run `45132080281`, commit `8ce0a3f`. Les jobs sécurité, version, Trivy, Admin UI, tests Go `-race`, build/vet, Compose et intégration sans base sont PASS. Seul le job PostgreSQL 16 échoue dans `TestScreenFlow_VNCFromThePublicAPIToTheTargetAndBack_AcrossRealProcesses/SI-02` ; les étapes PostgreSQL, TigerVNC réel, oracle X11 et MFA sont PASS.
- **Échec exact** : `screen_flow_test.go:410: gave up waiting for the relay to buffer the remaining encrypted key events`. La session et l'injection sont autorisées, mais le relais ne voit pas d'octets TLS restants après le premier événement X11.
- **Cause racine** : `pkg/vnc.Session.TypeSecret` construisait les 128 paires `KeyEvent` du secret de 128 caractères puis les envoyait via un seul `tls.Conn.Write`. Les lectures TCP de 64 octets du relais fragmentaient un unique record TLS ; TigerVNC ne pouvait traiter aucun événement avant réception du record complet. Le relais ne pouvait donc pas établir le préfixe partiel requis, et la révocation n'était pas réellement concurrente avec une frappe déjà en cours.
- **Correction de production** : `TypeSecret` écrit au plus 16 paires down/up par lot (256 octets RFB), un lot par écriture TLS, avec vérification de `ctx.Err()` avant chaque rune et chaque lot. L'annulation issue de la révocation empêche l'émission des lots suivants ; le callback ferme la connexion si une écriture est bloquée. Chaque buffer temporaire de lot est effacé après l'écriture.
- **Test unitaire** : annulation déterministe déclenchée par la première écriture ; exactement un lot complet (16 paires) est observé et aucun lot suivant n'est envoyé.
- **Validations locales** : `GOWORK=$PWD/go.work go test -race -count=1 ./pkg/vnc` : PASS ; `GOWORK=$PWD/go.work go test -run '^$' ./test/integration/...` : PASS (compilation) ; `gofmt`, `git diff --check` : PASS. Le vrai E2E TigerVNC nécessite PostgreSQL et ne peut pas tourner sur LT209227.
- **État** : correction poussée en attente du prochain job PostgreSQL 16. SI-02 reste P1 ouvert jusqu'à preuve du préfixe partiel, de la rétention des lots TLS restants, de la fermeture du relais et de l'absence de frappe après acquittement.


## 2026-11-23 — ADR-0116 : attente déterministe du journal de rollback en intégration PostgreSQL

- **Échec CI** : le job PostgreSQL 16 du run `45144228708` échoue dans `TestPostgresFlow_ARolledBackSessionIsRefusedByTheBroker` après avoir reçu le `500` attendu, car la ligne `rolled back` n'est pas encore visible dans `broker.out`.
- **Cause** : `os/exec` copie stdout/stderr vers le `syncBuffer` du harnais via une goroutine. La réponse HTTP peut donc être observée avant que la copie du journal soit achevée ; l'assertion immédiate introduisait une course entre deux observations indépendantes.
- **Correction du test uniquement** : attendre jusqu'à deux secondes l'arrivée de la ligne de rollback avec `waitUntil`. Le statut HTTP `500`, le scénario de restauration de la ligne et l'exigence d'un diagnostic dans le journal restent inchangés ; aucun contrôle de production n'est affaibli.
- **Reproduction avant correction** : le test isolé et le test précédé de `TestPostgresFlow_AChangeOfASessionMovesItsHeadInTheAuditService` passent localement ; l'échec intermittent n'a pas été reproduit sur LT209227. Le commit de merge CI `0e6ba3b5a164` a également passé 20 exécutions isolées.
- **Validation après correction, avant push** : PostgreSQL 16 `obpg-kerberos`, base dédiée `openbastion_si02_repro` : test ciblé 20/20 PASS ; test ciblé sous `-race` 5/5 PASS ; `go vet ./test/integration/...` et `git diff --check` PASS. Le test n'a pas nécessité de purge de la base existante `openbastion`.


## 2026-11-23 — SI-02 clôturé en CI ; audit des politiques historiques `action_pattern=*`

- **SI-02** : PR #279 fusionnée dans `main` (merge commit `7e923795c7f6838b60d950b4807fc9e677539685`). Le run CI `45153071885` est entièrement vert ; le job PostgreSQL 16 confirme les étapes de démarrage TigerVNC réel avec oracle X11, intégration avec base et arrêt de la cible. Tous les contrôles requis sont PASS.
- **Inventaire des créations de politiques** : `POST /policies` accepte toujours l’omission de `actionPattern` comme `*` pour préserver les clients historiques (ADR-0114). L’Admin UI omettait systématiquement ce champ ; les seeds Base44 et plusieurs exemples administrateur faisaient de même. Les helpers d’intégration omettent volontairement l’action afin de conserver la couverture de compatibilité legacy.
- **Correction client** : le formulaire Admin UI exige désormais `actionPattern` et l’envoie explicitement ; les seeds Base44 séparent les droits d’administration Vault par action (`list`, `onboard`, `rotate`, `delete`, `pin`, `approval`, `screen-profile`, `kerberos`) et explicitent `session:create` / `recording:session:read` pour les autres politiques. Les exemples administrateur déclarent leur action. Le moteur et la compatibilité API ne changent pas.
- **Limite d’inventaire** : aucune route publique ne liste les politiques et aucune base PostgreSQL d’installation n’était connectée à LT209227. Les lignes réellement présentes restent non vérifiées ; aucune politique existante n’a été modifiée. `docs/security/legacy-action-pattern-inventory.md` fournit les requêtes SQL en lecture seule et une stratégie additive de réduction, à valider avec les propriétaires de rôles. Le seed ajoute les nouvelles autorisations explicites mais ne supprime pas les anciens wildcards d’une installation déjà initialisée.
- **Validation** : `make ui-test ui-build` PASS (37 fichiers, 315 tests ; TypeScript et Vite PASS), `bash -n deploy/base44/seed.sh` PASS, `git diff --check` PASS.


## 2026-11-23 — ADR-0116 : benchmark concurrent avec mTLS et deux Brokers

- **Périmètre** : le test à la demande `TestPostgresFlow_MeasureTheReadOfASession` utilise maintenant deux processus Session Broker réels, un Audit Service réel et PostgreSQL 16.15. Les échanges Broker → Audit et les appels de mesure vers les deux services utilisent mTLS TLS 1.3 ; les clients HTTP gardent leurs connexions persistantes. Le chemin Broker est appelé directement avec le certificat `api-gateway` pour isoler la route protégée par ce pair ; la lecture de tête seule utilise le certificat `session-broker`.
- **Protocole de mesure** : 20 requêtes d'échauffement par worker, 2 000 requêtes mesurées par endpoint et par niveau de concurrence (1, 8, 32, 64), trois passages complets. Les p50/p95/p99 et le débit rapportés dans ADR-0116 sont les médianes des trois passages ; aucun échec HTTP n'a été observé. Le test reste opt-in (`OPENBASTION_MEASURE=1`) et n'est pas un gate CI.
- **Résultat** : le Broker mesure p50/p95/p99 de 3,49/5,67/6,85 ms à concurrence 1 ; 8,79/13,09/23,27 ms à 8 ; 37,01/77,77/97,21 ms à 32 ; 59,19/134,69/194,76 ms à 64. Le débit médian observé est respectivement 265, 850, 773 et 925 req/s. La lecture de tête Audit seule mesure 1,57/2,59/3,23 ms, 4,05/5,64/7,34 ms, 9,93/25,54/38,91 ms et 18,50/65,34/101,39 ms ; débits 580, 1 891, 2 544 et 2 341 req/s.
- **Environnement** : LT209227, WSL2, noyau 6.18.40.1, 6 vCPU visibles, 5,8 Gio RAM ; deux Brokers et un Audit Service sur le même hôte, loopback, PostgreSQL 16.15 en conteneur sans limites CPU/mémoire configurées.
- **Validations** : benchmark exécuté trois fois (une passe puis `-count=2`) : PASS ; benchmark sous `-race` (sans réutiliser ses chiffres) : PASS ; tests PostgreSQL réels de progression de tête et de refus de rollback : PASS, puis PASS sous `-race` ; `go vet ./test/integration/...` et `make -o proto-gen build vet` : PASS ; test de mesure ignoré par défaut sans `OPENBASTION_MEASURE` : PASS ; `gofmt` et `git diff --check` : PASS. `buf` n'est pas installé sur LT209227 : le build workspace a utilisé les artefacts `*.pb.go` ignorés déjà générés dans le checkout principal ; aucune génération Protobuf n'a été effectuée dans ce worktree.
- **Limites** : le handshake TLS est amorti par les connexions persistantes ; aucun coût de handshake par requête n'est mesuré. Les processus sont sur le même hôte : aucun RTT inter-hôtes, équilibrage réel, cluster Kubernetes/Envoy, seconde réplique Audit ou charge de production. Les valeurs ne sont ni un SLO ni une capacité de production. La hausse de latence à 32 et 64 lecteurs appelle une analyse du pool SQL, de la contention et des ressources avant toute cible de capacité.
- **Suite** : refaire la mesure sur des hôtes distincts et profiler le chemin Broker/Audit sous concurrence ; ne modifier aucun invariant d'intégrité pour améliorer les chiffres.


## 2026-11-23 — ADR-0116 : diagnostic de contention des pools PostgreSQL

- **Méthode** : sur LT209227 (WSL2, noyau 6.18.40.1, 6 vCPU visibles, 5,8 Gio RAM), le test à la demande a été lancé avec deux Brokers réels, un Audit Service, PostgreSQL 16.15, mTLS TLS 1.3 et connexions HTTP persistantes. Une instrumentation temporaire (pprof sur loopback protégé par bearer aléatoire, profils block/mutex, `DB.Stats()` chaque seconde) a été ajoutée dans un worktree isolé puis entièrement retirée ; aucun endpoint pprof ni journal de pool n'est livré.
- **Profil de blocage** : à 32 lecteurs, `database/sql.(*DB).conn` cumule 24,06 s d'attente dans l'Audit Service (profil block total 109,45 s). Le chemin observé est `AuditService.SessionMetadataHead` → `PostgresStore.MetadataHead` → acquisition de connexion. Côté Broker, `SessionBrokerService.GetSession` attend surtout `AuditHTTPClient.MetadataHead` / `http.Transport.RoundTrip`. Pas de verrou applicatif dominant identifié dans le profil mutex.
- **Compteurs du pool** : sur une passe profilée, le pool Audit à 10 connexions atteint `WaitCount=7 669` et `WaitDuration=1 min 41 s` cumulées ; les pools Broker à 10 atteignent environ 700 et 500 attentes. `WaitDuration` additionne l'attente de plusieurs goroutines et peut dépasser le temps mural.
- **Plan SQL** : la lecture de `session_metadata_heads` utilise la clé primaire (`Index Scan`) ; l'essai d'une clé absente a pris environ 0,10 ms. Il s'agit d'un contrôle ponctuel, pas d'une caractérisation de toutes les requêtes.
- **Essais de pools** : trois passages par configuration, 2 000 requêtes par endpoint/niveau, p95 et débit médians. À concurrence 32, les pools Broker/Audit 10/10 donnent p95 83,09/28,14 ms et 725/2 296 req/s ; 10/20 donnent 46,63/10,92 ms et 1 262/4 723 req/s ; 20/20 donnent 47,13/10,83 ms et 1 264/4 870 req/s. À concurrence 64, 10/10 donne 156,65/70,15 ms et 790/2 098 req/s ; 10/20 donne 108,13/40,67 ms et 1 075/3 399 req/s ; 20/20 donne 97,87/25,98 ms et 1 258/4 871 req/s.
- **Interprétation** : la saturation du pool Audit est la cause dominante mesurée ; les pools Broker contribuent aussi à l'attente à 64 lecteurs. Passer Audit à 20 améliore nettement le résultat, mais le pool Audit atteint encore sa limite et attend. Passer les trois pools à 20 consomme jusqu'à 60 connexions pour les seuls deux Brokers et l'Audit Service du test. Sept services à 20 dépasseraient les 100 connexions PostgreSQL par défaut ; une valeur statique globale de 20 n'est donc pas retenue.
- **Décision** : aucun pool de production n'a été modifié. Conserver 10 par défaut jusqu'à la conception d'une limite configurable par service et d'un budget `somme(instances × max_open) + marge <= max_connections`, en tenant compte des réplicas et des outils. Évaluer PgBouncer comme option, sans mettre en cache la tête Audit ni réduire la vérification d'intégrité.
- **Limites et suite** : tous les processus sont sur le même hôte WSL2 ; les résultats ne sont pas des SLO. La reproduction entre hôtes est différée à la demande de l'utilisateur. Prochaine étape : concevoir le budget de connexions et la configuration de pool par service, puis ajouter des tests de bornes et d'intégration.


## 2026-11-24 — Refonte de l'Admin UI : audit validé, ADR-0137 proposé

- **Audit commité** : `docs/ui/audit-refonte-admin-ui.md` consigne le diagnostic validé par le propriétaire le 24 novembre 2026, avec les chiffres re-mesurés sur `2a177f47` : 7 destinations, 113 fichiers TS/TSX (16 525 lignes), 37 fichiers de tests (299 `it()`), `AppShell.tsx` 552 lignes, 18 capacités du catalogue ADR-0131, 40 cadres Figma dont 24 maquettes comparées.
- **ADR-0137 `Proposé`** : navigation adressable avec `react-router` (version exacte, peer dependency de `@openbastion/ui`, aucun routeur dans le package), `basename = import.meta.env.BASE_URL`, déclaration unique `app/navigation.ts`, table de routes avec 403/404 explicites, filtres en `searchParams`, rechargement → connexion → même URL. Amende l'ADR-0036 règle 1 et l'ADR-0073 ; effet à l'acceptation du propriétaire.
- **Ce qui n'est pas fait** : aucune dépendance ajoutée, aucun code applicatif modifié, aucun test exécuté pour un changement de comportement (il n'y en a pas) ; `git diff --check` seul contrôle mécanique. Les incréments 2 à 14 de l'audit restent à livrer. Risques principaux déclarés dans l'ADR : réécriture des tests de navigation, restitution de l'URL après connexion (jeton en mémoire), taille du bundle à mesurer à l'incrément 7.
- **Documents non corrigés volontairement** : `.agents/rules/frontend.md` règle 1 et l'invariant ADR-0036 de `.agents/architecture/invariants.md` (« à l'exécution React seulement ») restent vrais tant que la dépendance n'est pas ajoutée ; ils changent à l'incrément 7, pas avant.


## 2026-11-23 — ADR-0135 accepté : budget PostgreSQL par service et par cluster

- **État de départ** : les sept services PostgreSQL fixent `MaxOpenConns=10` et `MaxIdleConns=10`. Une instance de chaque service représente 70 connexions ouvertes au maximum ; les connexions inactives sont comprises dans ce plafond, elles ne s'y ajoutent pas et ne sont pas toutes ouvertes au démarrage.
- **Contexte mesuré** : le profilage et les essais de pools de l'ADR-0116 identifient la contention `database/sql` de l'Audit Service comme cause dominante. Les pools 10/20 puis 20/20 améliorent les p95 mesurés à 32/64 lecteurs, mais sept pools à 20 dépasseraient les 100 connexions PostgreSQL par défaut avant réplicas et réserve. Ces chiffres restent locaux à LT209227/WSL2 et ne sont pas des SLO.
- **Contrat proposé** : `DB_POOL_MAX_OPEN_CONNS` (défaut 10, 1–1 000) et `DB_POOL_MAX_IDLE_CONNS` (défaut `min(max_open,10)`, 0–max_open), parsés strictement par chaque `main.go`. Un manifeste par cluster calcule `Σ(max_instances × max_open_per_instance) + reserved_connections <= max_connections`. `max_instances` inclut HPA max, `maxSurge`, jobs et processus temporaires.
- **Exemple uniquement** : sept services × 10 + 20 connexions réservées = 90 sur un serveur configuré à 100, laissant 10 de marge. La réserve de 20 n'est pas imposée ; elle dépend de l'exploitation réelle.
- **Choix de sécurité** : validation statique en CI/déploiement ; pas de coordinateur dynamique, pas de réduction silencieuse, pas de cache de la tête Audit, pas de PgBouncer dans cette étape. Métriques `DB.Stats()` prévues pour éclairer les ajustements sans autoscaling du pool.
- **Aucun changement de code ni de défaut** : les sept pools restent à 10/10. L'ADR-0135 est `Accepté` avant implémentation. Le benchmark multi-hôte reste différé à la demande de l'utilisateur.


## 2026-11-23 — ADR-0135 : implémentation des pools PostgreSQL et du budget cluster

- **Configuration partagée** : nouveau module `pkg/dbpool` avec défauts 10/10, lecture stricte de `DB_POOL_MAX_OPEN_CONNS` (1–1 000) et `DB_POOL_MAX_IDLE_CONNS` (0–max_open, défaut `min(max_open, 10)`). Une variable présente mais vide, signée, avec espaces, non entière ou hors borne fait échouer le démarrage. Les sept services transmettent la configuration à `openPool`; les wrappers `OpenPostgres` historiques gardent le défaut 10/10 pour les tests et appels internes existants.
- **Intégrité et comportement inchangés** : `MaxIdleConns` reste inclus dans `MaxOpenConns`; les valeurs par défaut ne sont pas augmentées. Aucun cache de tête Audit, aucun changement aux vérifications ADR-0116 et aucun PgBouncer ajouté.
- **Budget de cluster** : `deploy/postgresql/capacity.yaml` donne l'exemple 7 × 10 + 20 réservées = 90 sur 100. Le validateur `tools/db-pool-budget` refuse les champs inconnus, doublons YAML, documents multiples, services absents/inconnus, bornes incorrectes, dépassements et débordements. Il vérifie également les valeurs par défaut d'injection des sept services dans les deux fichiers Compose. `make db-pool-budget-check` est un contrôle requis du workflow Go.
- **Déploiement Compose** : chaque service reçoit des variables hôte distinctes préfixées par son nom ; les noms communs `DB_POOL_MAX_*` sont utilisés dans le conteneur. Les valeurs Compose par défaut restent 10/10. L'exploitant doit synchroniser le manifeste avec ses overrides, HPA, `maxSurge`, jobs et clients temporaires : la CI ne peut pas lire les valeurs privées du cluster ni découvrir les réplicas Kubernetes réels.
- **Observabilité** : `GET /metrics` est ajouté aux sept services, explicitement dans leurs allowlists mTLS. Les métriques `openbastion_db_connections_*` et `openbastion_db_pool_wait_*` sont issues de `sql.DB.Stats()`, avec le seul label borné `service`; aucun DSN ni secret n'est publié. Sans base, le endpoint répond `503`.
- **Tests locaux finaux** : `make build vet test` PASS ; `make test GOFLAGS=-race` PASS ; `make proto-lint` PASS ; `make db-pool-budget-check` PASS ; `gofmt` et `git diff --check` PASS. Le parcours processus réels `GOWORK=$PWD/go.work go test ./test/integration/... -v -count=1 -timeout=900s` PASS (environ 10 min). Les sous-tests nécessitant Chrome, `TEST_DATABASE_URL` ou `COMPOSE_TEST` sont ignorés localement et restent couverts par les jobs dédiés de CI. Aucun test Windows ni benchmark multi-hôte n'a été lancé. PostgreSQL 16 dédié et parcours Docker Compose complet restent à valider par la CI.
- **Limites** : le contrôle CI vérifie les valeurs par défaut des Compose et le manifeste versionné ; les overrides de l'environnement réel et les plafonds HPA/maxSurge doivent être maintenus en cohérence par l'exploitant. Les métriques sont exposées sur les listeners internes mTLS ; aucun scraping Prometheus central n'est ajouté ici.
- **Benchmark multi-hôte** : non lancé, conformément à la demande de le différer.


## 2026-11-23 — ADR-0117/0122 acceptés ; état du backlog réaligné

- **Décision propriétaire** : ADR-0117 est accepté comme contrat fonctionnel et technique de référence de la file d’alertes de session ; ADR-0122 est accepté comme complément Zero Trust et d’intégration Gateway. L’Audit Service reste propriétaire ; les occurrences proviennent exclusivement d’événements sources dont l’émetteur mTLS et l’action sont explicitement autorisés. Les signaux absents restent désactivés.
- **Périmètre non encore livré** : outbox durable de détection, projection d’occurrences, API interne Audit, façade Gateway avec permissions distinctes, acquittement transactionnel dans la chaîne d’audit et raccordement Admin UI. L’acceptation des ADR autorise la conception et l’implémentation, elle ne vaut pas preuve de livraison.
- **Correction de suivi ADR-0111** : les marqueurs d’injection VNC/RDP et leur affichage dans la timeline Admin UI sont présents sur `main`, avec tests d’intégration de l’émission et de l’absence de fuite du secret ; la roadmap et le backlog ont été corrigés.
- **Correction de suivi SI-02** : la révocation en milieu de frappe est clôturée par la PR #279 et le run CI `45153071885` ; la roadmap ne la présente plus comme un blocage ouvert.
- **Correction de suivi ADR-0135** : les pools configurables, le manifeste de capacité, le validateur et les métriques ont été livrés par la PR #285 ; le seul suivi restant concerne le renseignement des capacités réelles lorsqu’un cluster existera et le benchmark multi-hôte différé.
- **Aucun code de file d’alertes n’est inclus dans cet incrément documentaire** ; il sera implémenté ensuite sous les contrats acceptés, sans créer de signaux synthétiques.


## 2026-11-23 — ADR-0117/0122, incrément backend initial de détection

- **Contrats** : ADR-0117 et ADR-0122 sont acceptés ; leurs en-têtes sont alignés sur les deux index.
- **Catalogue v1** : seuls `session-broker/session.breakglass_requested`, `ssh-proxy/session.secret_injection_failed` et `rdp-vnc-proxy/session.secret_injection_failed` sont activés. La sévérité `high` et les résumés sont décidés côté Audit Service. Les actions non déclarées, les émetteurs incorrects et les échecs d’injection annoncés avec `success=true` ne créent pas d’alerte.
- **Atomicité source/outbox** : `AppendWithDetection` insère l’événement signé et la référence de détection dans une transaction PostgreSQL, sous verrou consultatif dédié ; le plafond initial est 4 096. Le verrou protège cette transaction et les complétions du worker, sans prétendre rendre l’Audit Service multi-réplicas : les écritures ordinaires et les ancres restent à une seule instance. Une saturation refuse la transaction entière. Le magasin mémoire fournit le même contrat pour tests/développement uniquement.
- **Worker** : relit l’événement source, vérifie la chaîne, conserve la version du catalogue, puis écrit `session.alert.detected`, `session_alerts` et supprime l’outbox dans une transaction. Les erreurs conservent l’élément avec un délai de reprise ; les traitements concurrents sont idempotents et un append sur une tête de chaîne déplacée échoue fermé.
- **Données** : migration 005 (PR #297) crée l’outbox ; migration 006 (PR #298) ajoute la projection et les FK vers `audit_events` pour empêcher l’archivage d’une source non traitée. La projection ne copie ni secret, ni détail d’injection, ni commande brute, ni presse-papiers. `alert_outbox` reste exclusivement dédiée aux webhooks ADR-0057.
- **Tests ajoutés et exécutés** : règles positives/négatives, création de projection, événement de détection signé, rejeu sans doublon, deux workers concurrents, source altérée refusée et refus atomique lorsque la file est pleine. Sur PostgreSQL 16 réel, les tests prouvent la migration 005, la reprise depuis une nouvelle instance de service, l’atomicité de l’outbox, le traitement et le refus à saturation. `go test ./services/recording-audit/audit-service/... -count=1` : PASS ; même suite avec `-race` : PASS ; `go build` et `go vet` du module : PASS ; `git diff --check` : PASS. Trois mutations (allowlist mTLS, plafond outbox, vérification de chaîne) ont été tuées, 3/3.
- **Non livré dans cet incrément** : API de lecture/résumé/détail, Gateway, permissions, acquittement audité, Admin UI, métriques de file et readiness durable. Le mode mémoire n'est pas conforme au mode durable de production. Les signaux géographiques, horaires, comportementaux, volume et ML restent désactivés.


## 2026-11-24 — resets PostgreSQL des tests après la migration 005

- **Défaut détecté en CI** : les parcours `TestPostgresFlow` et les tests de chaîne d'audit tronquaient `audit_events` seuls. La migration 006 ajoute une FK de `session_alert_detection_outbox.source_event_id` vers `audit_events(id)` ; PostgreSQL refuse donc légitimement le `TRUNCATE` isolé.
- **Correction** : les resets concernés tronquent explicitement `session_alert_detection_outbox`, `session_alerts` et `audit_events` dans la même instruction. Le `PURGE` du workflow PostgreSQL inclut aussi les deux nouvelles tables. La FK et la protection contre l'archivage d'une source en attente restent inchangées.
- **Portée** : uniquement l'isolation et le nettoyage des tests ; aucun changement au comportement de production.


## 2026-11-24 — PR #298 réalignée sur l'outbox de la PR #297

- **Conflit résolu sans réécriture d'historique** : la migration 005 de `main` reste inchangée ; la projection `session_alerts` et les FK de rétention sont ajoutées dans la migration 006. Le catalogue conserve l'identifiant `v1` commun à l'incrément d'ingestion de la PR #297.
- **Atomicité** : le même verrou consultatif PostgreSQL (`731947201`) sérialise l'insertion source/outbox et la complétion du worker ; la complétion vérifie que la tête de chaîne n'a pas bougé avant d'ajouter `session.alert.detected`.
- **Tests** : les resets d'intégration détectent séparément `audit_events`, `session_alert_detection_outbox` et `session_alerts` pour rester compatibles avec une base fraîche ou partiellement migrée. Les tables présentes sont purgées ensemble afin de respecter les FK.
- **Périmètre restant** : aucune route publique de lecture/résumé/acquittement, permission Gateway dédiée, acquittement audité ou intégration Admin UI n'est ajoutée dans cette PR.


## 2026-11-24 — Lectures internes mTLS des alertes de session (ADR-0117/0122)

- **Périmètre** : l’Audit Service expose `GET /audit/v1/session-alerts`, `/summary` et `/{id}` sous mTLS. `CallerRules()` autorise uniquement `api-gateway` ; aucune identité utilisateur ni rôle n’est accepté par le service. La Gateway devra faire l’ABAC avant chaque appel.
- **Liste** : filtres stricts statut/sévérité/session/période, pagination keyset déterministe `(detected_at DESC, id DESC)`, limite 50 par défaut et 100 maximum, curseur opaque, query bornée et paramètres inconnus/dupliqués refusés.
- **Résumé** : compteurs des cinq sévérités calculés par une seule instruction SQL ; `durable=true` avec PostgreSQL et `false` en mémoire. Liste, détail et résumé sont `no-store` et ne renvoient jamais l’événement source ni ses détails.
- **Validations** : `make test` PASS (tous les modules Go) ; `make build vet` PASS ; `go test -race ./services/recording-audit/audit-service/... -count=1` PASS ; tests Audit Service avec PostgreSQL 16 PASS ; `TestContract_*` PASS ; `TestMTLS_TheWholeProductOverMutualTLS_AndItsAttackers_AcrossEightRealProcesses` PASS avec le Gateway autorisé et les identités Session Broker/admin-cli refusées ; `git diff --check` PASS. Deux mutations de sécurité ont été tuées : élargissement de l’allowlist mTLS à `mtls.Any`, et déclaration erronée du magasin mémoire comme durable.
- **Non livré** : façade publique Gateway, permissions `session-alerts:read`, acquittement audité, `session-alerts:acknowledge` et Admin UI.


## 2026-11-24 — ADR-0117/0122 : intégration de la file d’alertes dans l’Admin UI

- **Fait** : `Sessions > Alertes` consomme exclusivement les routes publiques de l’API Gateway (`GET /session-alerts`, `GET /session-alerts/summary`, `POST /session-alerts/{id}/acknowledge`). Aucun appel direct Audit Service ni accès implicite aux sessions associées.
- **Affichage** : résumé cohérent (non acquittées, critiques, élevées, durabilité), file de 50 éléments paginée par curseur, filtres statut/sévérité, sévérité serveur, état acquitté et acteur/date d’acquittement. Le compteur d’onglet reprend le résumé serveur. `durable=false` affiche explicitement que le mode mémoire n’est pas utilisable en production.
- **Acquittement** : confirmation explicite indiquant l’écriture signée et irréversible ; le client envoie uniquement `expected_revision`. Après succès, liste et résumé sont rechargés. Un `409` ferme la confirmation périmée et recharge les données sans retry ; `403` et `503` restent visibles dans la confirmation, sans prétendre que l’alerte est acquittée.
- **Sécurité** : aucune autorisation déduite des rôles affichés dans le jeton ; la Gateway et Authorization restent seules décisionnaires. Le contenu API est rendu comme texte React, les erreurs sont bornées par `ApiError`, et les appels utilisent `Api` (`Cache-Control: no-store` côté Gateway). La vue ne propose pas d’ouverture de session, car `session.read` reste une permission indépendante.
- **Tests** : chargement Gateway, filtres et curseurs, confirmation/annulation, payload `expected_revision`, rafraîchissement après succès, refus 403, conflit 409, indisponibilité 503 et résumé hostile rendu comme texte. Suite complète Admin UI : 38 fichiers / 323 tests après ajout des deux tests de sécurité/503 ; `tsc --noEmit` et build Vite production PASS ; contrôle contrastes et couleurs PASS ; `git diff --check` PASS. Vite conserve un avertissement de chunk principal supérieur à 500 kB (766,47 kB minifié, 217,92 kB gzip), non bloquant.
- **Non vérifié** : pas de capture navigateur réelle ni de test lecteur d’écran manuel dans ce worktree. Les tests automatisés couvrent les rôles et les messages accessibles ; une revue visuelle responsive reste souhaitable.
- **Reste** : les signaux comportementaux, géographiques et horaires sont toujours désactivés ; la détection ne dépasse pas le catalogue vérifié ADR-0117.


## 2026-11-24 — ADR-0138 accepté ; contrats Workflow / Approval proposés

- **Décision propriétaire** : ADR-0138 est accepté. La hiérarchie N+1 est administrée dans OpenBastion, distincte des annuaires ; un seul supérieur direct par utilisateur, graphe acyclique, révision globale monotone et instantané d'approbateur sur chaque demande.
- **Compatibilité ADR-0067** : `approvalRequired`, ticket et format `APPROVAL_TICKET_PATTERN`, permission `session-approve:account:{id}`, séparation des tâches, durée à partir de l'approbation, fenêtre et plafond par demandeur sont conservés. Le plafond existant reste partagé entre approbations ordinaires et break-glass ; le break-glass garde `breakglass-approve` et ne passe pas par N+1.
- **Contrats proposés** : `docs/architecture/workflow-approval-contracts.md` définit la frontière Gateway / Session Broker / Workflow / Authentication / Authorization / Audit, les routes REST et internes mTLS, les transitions, les événements signés et le modèle PostgreSQL. `docs/api/rest/openapi.yaml`, `docs/api/grpc/README.md`, `proto/workflow/v1/approval_workflow.proto`, `proto/authentication/v1/user_directory.proto` et `docs/architecture/data-architecture.md` portent les spécifications correspondantes.
- **Cohérence distribuée** : le Session Broker conserve la session, le plafond atomique existant et une outbox durable de dispatch vers Workflow ; le Workflow Service crée idempotemment l'affectation et garde l'instantané N+1. Les sessions sans affectation ne sont ni listées comme décidables ni connectables. Le dispatch est au moins une fois, protégé par une clé stable égale à l'identifiant de session.
- **Non livré** : aucun service Workflow, route, migration exécutable, génération Protobuf, code Go ou UI n'a été créé. Les nouveaux `.proto` sont des contrats ; `buf` et `protoc` ne sont pas installés sur LT209227, donc leur compilation/lint n'a pas été exécuté. L'OpenAPI a été parsé en YAML avec PyYAML et `git diff --check` passe.
- **Prérequis Authentication identifié** : le modèle canonique prévoit `users.disabled_at`, mais la migration et l'entité du Authentication Service MVP ne le portent pas encore. L'interface interne `UserDirectory.GetAuthorizationContext` doit retourner le statut actif dérivé de ce champ et les rôles actuels ; l'alignement du modèle et de l'implémentation est nécessaire avant Workflow.
- **Suite** : faire relire et valider les contrats (notamment la saga outbox, les états et les permissions) avant toute implémentation. Double validation, quorums, délégation, horaires, SLA et intégrations ITSM restent hors périmètre.

## 2026-11-24 — ADR-0138, premier incrément Workflow / approbation N+1

- **Décision et contrats** : ADR-0138 est accepté ; `docs/architecture/workflow-approval-contracts.md` fixe les responsabilités, routes publiques Gateway, routes internes mTLS, messages JSON/Protobuf, transitions, audit et schéma PostgreSQL avant le code.
- **Workflow Service** : nouveau service Go propriétaire de la hiérarchie N+1 OpenBastion et des demandes ordinaires. Les migrations 001/002 stockent la hiérarchie, sa révision, les demandes, l'approbateur instantané, les décisions et l'outbox d'audit. Les mutations de hiérarchie empêchent les cycles sous verrou transactionnel ; les décisions utilisent une révision attendue et sont idempotentes pour le même acteur.
- **Identité et autorisation** : Authentication expose `UserDirectory` sous mTLS et retourne uniquement existence, état actif (`users.disabled_at`) et rôles courants. Workflow relit ce contexte à la création, à la liste et à la décision ; il vérifie séparément `session-approve:account:{id}`. La relation hiérarchique ne confère aucun droit et aucun fallback d'approbateur n'existe.
- **Session Broker** : migration 008 ajoute `session_workflow_outbox`, écrite dans la même transaction que la session ordinaire `pending_approval` et le plafond commun. Le worker est at-least-once, avec bail et jeton de fencing ; il ne garde aucune transaction PostgreSQL pendant l'appel distant. Les décisions Workflow sont appliquées au cycle de vie Broker par CAS. Le break-glass conserve son flux et sa politique distincts.
- **Déploiement et capacité** : Workflow Service est inclus dans `go.work`, `make build/test/vet/test-postgres`, les images, les deux Compose, PKI/mTLS, PostgreSQL et les allowlists d'appelants. Il devient le huitième service PostgreSQL ; `pkg/dbpool`, le manifeste et le validateur couvrent huit services. L'exemple actuel représente `8 × 10 + 20 = 100` connexions sur 100 : il ne laisse aucune marge et doit être redimensionné avant d'ajouter des réplicas.
- **Preuves locales** : tests Session Broker et Workflow avec PostgreSQL réel, tests HTTP/Gateway/Authentication/Authorization, `-race` Session Broker/Workflow, `go vet`, contrat interne `TestContract`, validation YAML/OpenAPI, Compose avec valeurs de validation factices, `make db-pool-budget-check` et `git diff --check` passent. Aucun test Windows n'a été lancé.
- **Limites de validation locale** : `buf`/`protoc` ne sont pas installés, donc `make proto-lint` n'a pas pu être exécuté. Les tests `-race` de l'Audit Service ont rencontré dans la base locale un checksum déjà appliqué différent pour sa migration 005 ; aucune migration Audit n'est modifiée par cet incrément. Les jobs CI sur base propre doivent fournir la preuve correspondante.
- **Non livré dans cet incrément** : interface Admin UI de gestion de hiérarchie, workflow multi-étapes, quorum/double validation, délégation, fenêtres horaires, SLA et intégrations ServiceNow/Jira/Teams/Slack. Aucun commit, push ou PR n'est créé à ce stade.

## 2026-11-24 — ADR-0138 : intégration Admin UI hiérarchie N+1 et file d'approbation

- **Hiérarchie** : nouvel onglet `Accès privilégiés > Hiérarchie` dans `Accounts.tsx`, raccordé uniquement aux routes publiques Gateway. L'administrateur consulte le supérieur direct d'un identifiant opaque, peut affecter/remplacer ou supprimer la relation avec confirmation et `If-Match` dérivé de la révision lue, et consulte les subordonnés directs d'un supérieur avec pagination. Un `409` n'est jamais rejoué automatiquement ; les cycles et l'auto-référence sont refusés côté UI en première ligne et restent impérativement vérifiés par Workflow. La suppression explique qu'une demande future sans supérieur actif/autorisé échoue fermé.
- **Permissions** : le catalogue de capacités expose `approvalHierarchy.read`, `.manage` et `.reports`, avec prise en compte des autorisations ciblées par préfixe et des droits globaux `approval-hierarchy:all`. Ces capacités ne sont qu'un signal d'affichage ; chaque lecture/mutation est revalidée par la Gateway sur la ressource exacte. La relation ne confère aucun droit d'approbation.
- **File d'approbation** : l'onglet Demandes réutilise `PendingRequests` sous forme de tableau (session, type, demandeur, compte, début, justification, ticket, échéance, actions), avec recherche locale limitée aux 100 demandes chargées et indication de troncature. Les actions Approuver/Refuser sont réalisées sur place après confirmation explicite ; le demandeur ne voit aucune action sur sa propre demande, même si une réponse API anormale la retournait. Le serveur reste l'autorité de dernier recours.
- **Limites honnêtes de l'API** : la file ne présente que les demandes `pending_approval` que l'appelant peut décider ; les états expiré/refusé ne sont pas exposés par cette route. La recherche est locale à la page reçue, pas une recherche serveur. L'interface hiérarchique utilise des identifiants saisis manuellement : l'interface `UserDirectory` interne fournit uniquement le contexte d'autorisation et aucun endpoint public de recherche/profil utilisateur n'existe. Aucun profil LDAP/AD n'est exposé.
- **Contrats/documentation** : OpenAPI corrigé sur les réponses effectives (DELETE hiérarchie `200` avec révision, contraintes d'identifiants alignées sur le backend, schémas de liste/manager) et descriptions de disponibilité. Le champ Authorization `requires_approval` est documenté comme réservé et toujours false ; la résolution N+1 reste une responsabilité de Workflow Service. Backlog actualisé.
- **Tests ajoutés** : lecture/affectation avec `If-Match`, confirmation/annulation, consultation des subordonnés, refus 403, recherche locale, protection auto-approbation et décision confirmée. `make ui-test ui-build` PASS : 41 fichiers / 340 tests ; TypeScript, Vite, vérifications de contraste clair/sombre et contrôle des couleurs codées en dur PASS. Tests Go API Gateway (capabilités incluses) et Authorization PASS ; OpenAPI YAML et `git diff --check` PASS.
- **Avertissements/limites** : Vite signale toujours un chunk principal de 783,63 kB minifié (221,64 kB gzip), au-dessus du seuil de 500 kB ; pas de découpage de bundle dans cet incrément. Aucun parcours navigateur réel, test manuel lecteur d'écran ni scénario Compose E2E n'a été lancé. Les tests UI utilisent l'API simulée ; les tests backend Workflow/Session Broker/PostgreSQL de l'incrément précédent restent les preuves d'intégration disponibles.
- **État Git** : changements locaux non commités sur `docs/adr-0138-approver-hierarchy`. Aucun commit, push ou PR créé. Les worktrees et prototypes non suivis préexistants, notamment sous `.claude/worktrees/` et `web/nexus-rdp-prototype/`, ont été préservés.

## 2026-11-24 — ADR-0138 : E2E réel PostgreSQL + mTLS + Chromium + Admin UI

- **Nouveau test** : `test/integration/adr0138_workflow_approval_mtls_postgres_test.go` démarre sept processus indépendants : Audit, Authorization, Authentication, Vault, Workflow Service, Session Broker et API Gateway. Les communications internes sont mTLS avec une PKI générée par test ; le Gateway reste en HTTP côté public, comme derrière le reverse proxy TLS de production.
- **Bases isolées** : Workflow, Session Broker et Audit utilisent trois bases PostgreSQL dédiées et distinctes. Le test ne partage pas `schema_migrations` entre services. Les migrations et écritures restent dans les bases `adr0138_*_e2e_20261124` du conteneur de test `obpg` ; ces bases ne sont pas supprimées.
- **Scénario API et sécurité** : création de quatre identités (admin/approbateur, demandeur, nouveau supérieur), création des politiques par la Gateway, enregistrement d'un compte Vault exigeant une approbation, hiérarchie N+1, création d'une session avec un `approverUserId` forgé, dispatch durable par outbox, snapshot approbateur/révision, changement de hiérarchie après snapshot, lecture filtrée de la file, refus au nouveau supérieur et au demandeur, approbation par l'approbateur initial.
- **Scénario navigateur réel** : `findChrome` + `startHeadlessChrome` (profil temporaire isolé) pilote le vrai Admin UI servi par la Gateway. Le navigateur se connecte, consulte le supérieur, affecte le demandeur à l'administrateur avec confirmation et `If-Match`, recharge la file, ouvre Demandes, approuve après confirmation. Les assets JS/CSS sont servis par `/ui/` avec CSP same-origin. Aucun token, cookie ou stockage d'authentification n'est inspecté par le test.
- **Assertions PostgreSQL/audit** : la table Workflow confirme l'approbateur initial, la révision hiérarchique capturée et la décision finale ; l'outbox Session Broker est vide après dispatch ; les événements `workflow.approver_resolved`, `workflow.approval_requested` et `workflow.approval_decided` portent l'émetteur mTLS `workflow-service`, un `chain_key_id`, un hash SHA-256 de 32 octets et une version de hash récente ; `GET /audit/v1/verify-chain` répond 200.
- **CI** : `.github/workflows/postgres.yml` provisionne trois bases dédiées et définit `ADR0138_WORKFLOW_DATABASE_URL`, `ADR0138_BROKER_DATABASE_URL`, `ADR0138_AUDIT_DATABASE_URL`. `OPENBASTION_ADR0138_BROWSER_REQUIRED=1` rend Chrome et le build Admin UI obligatoires dans le job PostgreSQL ; la partie navigateur ne peut pas être silencieusement sautée en CI.
- **Validation locale** : `go test -race -v -run '^TestADR0138WorkflowApproval_MTLSPostgres$' -count=1` avec les trois DSN et `CHROME=/home/eldorplus/.cache/ms-playwright/chromium-1255/chrome-linux64/chrome` : PASS (20,23 s test, 31,38 s processus complet), navigateur requis. `make ui-test ui-build` : PASS, 41 fichiers / 340 tests ; build TypeScript/Vite PASS. Avertissements non bloquants : Vite signale le chunk principal 783,63 kB minifié.
- **Limites** : le test Chromium vérifie le parcours fonctionnel et les réponses API réelles, mais ne réalise pas de comparaison visuelle de maquette ni de test d'accessibilité automatisé complet. La chaîne d'audit est vérifiée par l'endpoint de vérification ; aucun ancrage périodique externe n'est attendu dans la fenêtre courte du test.
- **Environnement** : `docker compose -f deploy/base44/docker-compose.yml up -d --build` a été interrompu pendant le téléchargement initial de couches d'images, faute d'intérêt à attendre la reconstruction complète. Seul le service PostgreSQL Base44 démarré pour inspecter le volume a été arrêté ensuite ; ses volumes ont été conservés. Le PostgreSQL de test préexistant `obpg` est resté actif. Aucun Windows test lancé.
- **État Git** : modifications locales non commités sur `docs/adr-0138-approver-hierarchy`. Aucun commit, push ou PR. Les worktrees et prototypes non suivis préexistants ont été préservés.
- `go vet ./...` depuis `test/integration` : PASS. Parse YAML des workflows PostgreSQL, OpenAPI et Compose Base44 : PASS. `git diff --check` et contrôle `gofmt` du nouveau test : PASS.


## 2026-11-24 — ADR-0138 : compatibilité des parcours historiques d'approbation

- **Cause des échecs d'intégration** : après le raccordement Workflow, le Session Broker consulte Workflow Service pour composer la file des demandes ordinaires et break-glass. Trois anciens harnais démarraient le Broker sans ce service (`breakglass_discovery_test.go`, `breakglass_quota_test.go`, `mtls_flow_test.go`) ; leurs lectures de file échouaient donc en `503 upstream unavailable`.
- **Correction des harnais** : les parcours break-glass démarrent désormais un Workflow Service réel en mode mémoire de test, avec Authentication, Authorization et Audit, puis injectent son URL dans le Broker. Le parcours mTLS démarre le neuvième processus Workflow Service avec son identité PKI, ses appels sortants mTLS et son URL dans Broker/Gateway. Le comportement métier break-glass reste distinct de N+1.
- **Compatibilité approbation ordinaire** : `TestApprovalFlow_AnotherPersonApprovesWithATicket_AcrossNineRealProcesses` démarre Workflow Service, configure le supérieur direct depuis la Gateway, attend explicitement l'événement `approval.requested` (dispatch outbox asynchrone) avant les décisions et vérifie les refus du demandeur et d'un approbateur non affecté. Les assertions correspondent aux refus renvoyés par Workflow.
- **Délai de suite** : `make test-integration` passe de 300 à 900 secondes. L'exécution locale précédente avait terminé les scénarios jusqu'à la rotation mTLS, puis atteint exactement le timeout de cinq minutes du package ; le timeout était global à la suite, pas une attente infinie du scénario de rotation.
- **Validation déjà obtenue sur la base `origin/main` à jour** : `make build vet` PASS ; `make test` PASS ; `make ui-test ui-build` PASS (41 fichiers / 340 tests) ; le scénario historique d'approbation, isolé, PASS après raccordement Workflow et attente de dispatch. Le premier run complet d'intégration a confirmé les échecs des trois harnais manquants et le timeout global ; les corrections de ces harnais doivent être rejouées avant livraison.

- **Lectures de file** : le contrat est précisé dans `workflow-approval-contracts.md` : Workflow journalise `workflow.approvals.listed` pour chaque lecture, même vide ; sans audit, aucune page n'est servie (503). Le Broker conserve `session.listed` par session de la page fusionnée. Le test `pending_list_read_test.go` vérifie désormais explicitement ces deux niveaux d'audit.
- **Robustesse du harnais** : les probes de readiness `startService` et `startMTLSService` utilisent un timeout HTTP d'une seconde ; une connexion TCP qui n'aboutit pas ne peut plus immobiliser la suite jusqu'au timeout global Go. `TestSessionRead...` passe isolément en 10,3 s après ce durcissement.
- **Autres lecteurs de file** : `pending_list_read_test.go`, `session_action_test.go` et `session_rate_test.go` démarrent maintenant Workflow Service et lui fournissent l'identité réelle du demandeur. Les scénarios SessionAction et SessionRate passent isolément ; le scénario PendingListRead passe après alignement de l'attente d'audit avec le contrat Workflow.

- **Notification Slack d'une demande ordinaire** : le dernier harnais ADR-0074 démarre maintenant Workflow Service et affecte réellement un supérieur `change-manager` à la demandeuse. Le scope de la policy est `session-approve:account:<account>`, identique au contrat Workflow. Le dispatch outbox déclenche alors `approval.requested` et le format Slack ; le test ciblé passe en 9,68 s, y compris le cas où le canal ne répond plus.
- **Suite d'intégration complète** : le run local avec timeout 900 s a exécuté le package pendant 635 s ; tous les tests ont réussi sauf le test Slack ci-dessus, qui utilisait encore le parcours pré-Workflow. Après correction, ce test isolé est PASS. Les tests nécessitant `CHROME`, `TEST_DATABASE_URL`, les trois DSN ADR-0138 ou `BASE44_PREVIEW_URL` ont été ignorés localement selon leurs gardes explicites ; le job PostgreSQL CI configure les DSN ADR-0138 et exige Chromium. La suite complète n'a pas encore été rejouée après cette dernière correction.


## 2026-11-25 — ADR-0141, incrément 65 : DstBlt complet et première négociation d'ordre primaire

Le client RDP décode désormais le profil complet de `DstBlt` (`orderType=0x00`, index de négociation 0) : les cinq champs ont un état persistant par ordre, les champs omis réutilisent leur valeur précédente, et le drapeau de champ permet d'omettre l'octet final nul. Les coordonnées acceptent les valeurs absolues signées 16 bits ou les deltas signés 8 bits, avec refus de tout dépassement.

`TS_BOUNDS` ajoute un rectangle inclusif de clipping dont les composantes sont absolues, delta ou inchangées ; `TS_ZERO_BOUNDS_DELTAS` réutilise les bornes précédentes et n'est accepté qu'avec `TS_BOUNDS`. Les bornes inversées sont refusées. Le rectangle destination est intersecté avec le bureau et les bornes ; une intersection vide est un no-op sans frame. Les ROP3 admis sont exactement les quatre fonctions destination-only : BLACKNESS, DSTINVERT, DSTCOPY et WHITENESS. Tout autre ROP3 est refusé.

Confirm Active annonce uniquement `orderSupport[0]=1` ; les 31 autres octets restent nuls. Le lecteur TLS autorise DstBlt seulement après cet échange. Une réactivation réinitialise les champs et bornes de l'ancien partage puis restaure le même profil négocié. Les mises à jour DstBlt sans pixel visible commettent l'état protocolaire sans produire de frame inchangée.

**Ce que cela ne fait PAS :** aucun autre ordre primaire n'est annoncé. PatBlt/OpaqueRect, ScrBlt, les ordres Multi, les formes avec brosse, les caches bitmap, MemBlt/Mem3Blt, PolygonCB/EllipseCB, les glyphes et les ordres Fast-Path restent hors annonce et/ou hors décodage complet. Aucun cache hors écran n'est créé. Les scénarios Windows Server 2019/2022 restent exécutés exclusivement en CI ; aucune compatibilité RDP/RDS générale n'est revendiquée.

Validation de l'incrément 65 :
- **Test rouge sur la base `origin/main`** (`5b243ca5`) : le test de régression DstBlt avec coordonnées delta échoue avant implémentation (`ErrMCSConnection`) ; il passe avec le nouveau profil.
- `GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` : **PASS** — génération Protobuf, build de tous les modules, `go vet` de tous les modules, tests unitaires de tous les modules et `buf lint`.
- `go test ./... -count=1` dans `pkg/rdp` : **PASS** après ajout des tests de cache inter-PDU et de dépassement delta.
- `go test -race ./... -count=1` dans `pkg/rdp` : **PASS** ; `go vet ./...` dans `pkg/rdp` : **PASS**.
- `go test -race ./... -count=1` dans `services/proxy/rdp-vnc-proxy` : **PASS** (engine, infrastructure et interfaces).
- `FuzzParseRDPOrdersUpdate` : **PASS**, 91 389 exécutions en 5 s, 14 nouveaux cas intéressants ; seeds ajoutées pour les champs omis, coordonnées delta et bornes.
- Tests TLS : Confirm Active annonce DstBlt, la session lit/rend l'ordre, l'état de champs persiste entre deux PDU, la réactivation réinitialise le cache, et `DSTCOPY` est consommé sans frame inchangée.
- `gofmt` et `git diff --check` : **PASS**.
- Les tests Windows Server 2019/2022 ne sont pas exécutés localement conformément à la consigne ; ils restent obligatoires dans la CI de la PR. Aucune interopérabilité Windows/RDS réelle n'est revendiquée avant ce résultat.


## Incrément RDP — cache bitmap v2/v3 et MemBlt/Mem3Blt (PR #321)

- PR : https://github.com/openbastion/openbastion/pull/321. Commit fonctionnel : `ef292ee7ffe15fc2c65e25c14ea6fbcddb6f0d5f`. Branche : `feat/rdp-bitmap-cache-v2-v3`, basée sur `main` après PR #319 (`654faf358c7fb934d3fdb6389d430b26d9f4d3e0`).
- ADR-0142 accepté : le cache bitmap v2/v3 et MemBlt/Mem3Blt ne sont annoncés qu'en profil 32 bpp borné ; DstBlt reste disponible en 15/16 bpp, sans cache.
- Capabilities : `TS_BITMAPCACHE_REV2` (un cache, 256 entrées, sans persistance ni waiting list), `MemBlt`/`Mem3Blt` et `ORDERFLAGS_EX_CACHE_BITMAP_REV3_SUPPORT` avec `ORDERFLAGS_EXTRA_FLAGS`.
- Secondaires : Cache Bitmap rév. 2 brut/RDP6 avec ou sans `bitmapComprHdr`, rév. 3 `codecID=0` brut ; `orderLength + 13`, encodages unsigned 2/4 octets, références et dimensions strictement bornées. Les TS_FP_UPDATE_ORDERS utilisent désormais le même décodeur/état transactionnel que TS_UPDATE_ORDERS (le corps Fast-Path commence par `numberOrders`, sans champs de padding).
- Primaires : MemBlt ROP3 sans motif ; Mem3Blt ROP3 avec brosse `BS_SOLID`. Champs omis, coordonnées delta, bornes partagées, clipping, cache indexé par partage, ROP3 appliqué dans le framebuffer. `DSTCOPY` est consommé sans trame.
- Cache : 256 entrées, 16 Mio par bitmap, 32 Mio d'état commis par partage (64 Mio transitoires maximum pendant un PDU transactionnel) ; état cloné et commis seulement après décodage complet du PDU ; réinitialisation à la réactivation/fermeture. `Close()` reste capable d'interrompre une lecture bloquée ; le chemin actif efface son snapshot avant de sortir.
- Tests ajoutés : caches rév. 2/3, compression RDP6 avec/sans en-tête, MemBlt/Mem3Blt, clipping/deltas/champs omis, ROP3, limites mémoire, rollback atomique, capabilities par profondeur, réactivation, fermeture, TLS, TS_FP_UPDATE_ORDERS avec cache/MemBlt inter-PDU et fuzz.
- Correctif après échec Windows Server 2022 32 bpp : décodage des TS_FP_UPDATE_ORDERS Fast-Path, dont le corps `numberOrders + orderData` ne contient pas les deux champs de padding du Slow-Path ; le décodeur et l'état transactionnel de cache/ordres sont partagés. Les sessions ne sont plus interrompues lorsque Windows émet MemBlt/Mem3Blt en Fast-Path.
- Correctif du job PostgreSQL CI : le build de `gosu` utilise maintenant le pseudo-version Go immuable `v0.0.0-20261025094355-29b939aa5bd4` (commit source `29b939aa5bd4dc588af765b8248f6e39150d2565`) via le proxy Go et son checksum, au lieu d'un `git fetch` GitHub qui répondait HTTP 403. Build Docker PostgreSQL validé localement avec succès.
- Validation locale après le correctif Fast-Path : `GOTOOLCHAIN=go1.27.3 GOWORK=$PWD/go.work make build vet test proto-lint` PASS ; `go test ./pkg/rdp -count=1` PASS ; `go test -race ./pkg/rdp -count=1` PASS ; `go vet ./pkg/rdp` PASS ; `cd services/proxy/rdp-vnc-proxy && go test -race ./... -count=1` PASS ; `FuzzParseRDPFastPathOrdersUpdate` PASS (116 186 exécutions en 5 s, 72 nouveaux cas intéressants) ; `git diff --check` PASS.
- Les tests Windows Server 2019/2022 restent exclusivement en CI. Aucun test Windows exécuté localement.
## Incrément ADR-0137 — Accès, Sessions, Audit sur sous-routes

- Les onglets de `/access` (`resources|accounts|policies|requests|hierarchy`), `/sessions` (`live|history|recordings|alerts`) et `/audit` (`journal|reports|evidence|retention`) sont des sous-routes déclarées dans `app/navigation.ts` (`views`, capacité par onglet). L'adresse nue redirige vers le premier onglet ; un onglet inconnu est un 404 (aucune destination courante) ; un onglet sans capacité est un 403 qui la nomme (`ViewGate`). Les écrans restent utilisables seuls (`useRoutedView` : état local sans `view`/`onViewChange`).
- `ConfirmDialog` local supprimé : `AppConfirmDialog` de `@openbastion/ui` (Annuler/Travail en cours passés par l'appelant). Le composant restitue le focus à l'élément déclencheur à son démontage (Radix l'envoyait au bouton Annuler retiré).
- `Button`, `Badge`, `InlineNotice` des trois vues viennent directement de `@openbastion/ui` (`Alert`).
- Un onglet déclenche son changement à l'appui puis au focus : `toView` ne pousse qu'une entrée d'historique par adresse.
- Tests : `web/admin-ui/e2e/adr-0137-{access,sessions,audit}.spec.ts` (Playwright, pile en marche, 1 connexion par spec, la Gateway limite les connexions : 5 puis 1/min). Vitest : 369 tests.
- Pas encore fait : filtres en `searchParams`, sous-route `onboard`, `AppErrorBoundary` par route, migration de `GatedButton`/`Modal`/`AdminPage`.


## 2026-12-01 — ADR-0155 : clipping de MultiPatBlt

- **Décision** : ADR-0155 accepté et intégré dans `main` par la PR #349. Le présent incrément applique `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS` au profil `MultiPatBlt` déjà décodé, sans modifier la négociation, les champs pris en charge, les ROP, le style de brosse ou les autres ordres Multi*.
- **Décodage et clipping** : les bornes sont décodées immédiatement après les field flags et avant les champs de l'ordre. Le bloc fixe est revalidé après le champ de bornes variable pour empêcher une lecture hors limites sur un ordre tronqué. La liste `DELTA_RECTS` est entièrement décodée dans les coordonnées cumulatives d'origine avant toute intersection ; un rectangle invisible ne modifie donc pas la base du suivant. Chaque rectangle est ensuite intersecté avec les bornes explicites (si `TS_BOUNDS`) et le bureau, avant allocation des pixels.
- **Atomicité** : les erreurs de bornes, de champs fixes ou de liste delta renvoient l'état initial et aucune mise à jour framebuffer partielle. `TS_ZERO_BOUNDS_DELTAS` sans `TS_BOUNDS` est refusé ; un ordre sans `TS_BOUNDS` n'hérite pas des bornes mémorisées. Une liste valide entièrement invisible est consommée comme un no-op.
- **Tests ajoutés** : clipping partiel, élément invisible entre deux éléments visibles, coordonnées cumulatives non clippées, bornes absolues et delta, `TS_ZERO_BOUNDS_DELTAS`, non-héritage, rectangle de grande surface réduit à 1 pixel avant allocation, rollback sur bornes inversées/tronquées, bloc fixe tronqué après bornes, liste delta tronquée et no-op entièrement invisible. Un seed `FuzzParseRDPOrdersUpdate` couvre aussi `MultiPatBlt` avec bornes.
- **Validation locale** : `make build vet test proto-lint` PASS ; `make test GOFLAGS=-race` PASS (133,65 s) ; `go test ./pkg/rdp -count=1` PASS (11,378 s) ; `go test -race ./pkg/rdp -count=1` PASS (31,041 s) ; `go vet ./pkg/rdp` PASS ; 5 tests de premier niveau ciblés PASS ; `FuzzParseRDPOrdersUpdate` PASS (33 967 exécutions en 5,568 s, 6 nouveaux cas intéressants, 366 au total) ; `gofmt` et `git diff --check` PASS.
- **Contre-épreuves** : 2/2 mutations tuées. Retirer le clipping de `MultiPatBlt` fait échouer le test de coordonnées/clipping ; appliquer les bornes mémorisées sans `TS_BOUNDS` fait échouer le test de non-héritage.
- **Limites** : le profil `MultiPatBlt` reste strict et limité à 32 bpp, au masque complet de champs déjà accepté et à la brosse solide déjà supportée. Aucun nouveau ROP, motif, brush cache ou champ optionnel n'est ajouté. Aucun test Windows n'est lancé localement sur LT209227 ; l'interopérabilité Windows Server 2019/2022 reste une porte CI obligatoire de la PR.
- **Outillage** : `buf` v1.75.0 et les plugins Go Protobuf v1.36.4 / gRPC v1.5.1 ont été installés via `make proto-tools` dans l'environnement utilisateur, sans changement de dépendance du dépôt. Le script `scripts/check-architecture-deps.sh` n'existe pas dans ce checkout et n'a donc pas été exécuté.


## 2026-12-01 — Implémentation ADR-0156 en cours : MultiScrBlt

- Ajout de `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS` au profil strict `MultiScrBlt`, sans modifier l'index de négociation 17 ni l'annonce de capacité. `TS_ZERO_BOUNDS_DELTAS` sans `TS_BOUNDS` est refusé ; un ordre sans `TS_BOUNDS` n'hérite pas des bornes mémorisées.
- Décodage dédié de `DELTA_RECTS` conservant les coordonnées cumulatives d'origine, y compris les destinations négatives/hors bureau nécessaires au clipping. Les autres ordres continuent d'utiliser le décodeur strict inchangé.
- Clipping coordonné destination/source en arithmétique signée 64 bits : intersection avec les bornes explicites et le bureau, translation commune à gauche/haut si la source est négative, réduction commune à droite/bas si elle dépasse le bureau. Les entrées invisibles sont des no-op ; les entrées suivantes restent relatives à la géométrie cumulative non clippée.
- Tests ajoutés : clipping source gauche/droite/haut/bas, bornes absolues et delta, `TS_ZERO_BOUNDS_DELTAS`, absence d'héritage, rollback sur bornes inversées, rectangles delta après clipping, ordre et no-op entièrement invisible ; seed de fuzz avec bornes.
- Validation locale : `PATH=/home/eldorplus/go/bin:$PATH GOTOOLCHAIN=go1.27.3 make build vet test proto-lint` : PASS ; `PATH=/home/eldorplus/go/bin:$PATH GOTOOLCHAIN=go1.27.3 make test GOFLAGS=-race` : PASS (159,66 s) ; `go test ./pkg/rdp -count=1` : PASS ; `go test -race ./pkg/rdp -count=1` : PASS ; `go vet ./pkg/rdp` : PASS ; tests ciblés MultiScrBlt/PrimaryBounds : PASS ; `FuzzParseRDPOrdersUpdate` : PASS (45 222 exécutions en 5 s, 4 nouveaux cas intéressants, 371 au total) ; `gofmt` et `git diff --check` : PASS. Aucun test Windows n'est exécuté localement sur LT209227 ; les preuves Windows Server 2019/2022 restent requises en CI.

## 2026-12-01 — ADR-0156 accepté : clipping de MultiScrBlt

- Après intégration de l'ADR-0155 et de son implémentation dans la PR #350, le prochain incrément RDP proposé est le clipping `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS` de `MultiScrBlt`.
- Le contrat proposé préserve la reconstruction cumulative des `DELTA_RECTS`, la correspondance source/destination pixel à pixel, les copies avec recouvrement, l'ordre des entrées et l'atomicité du framebuffer.
- Il impose de clipper conjointement destination et source afin de ne jamais lire ni écrire hors du bureau, et de borner les tampons temporaires à la surface visible.
- ADR-0156 accepté explicitement le 01/12/2026 ; l’implémentation peut commencer. Le profil de négociation reste inchangé et non annoncé.


## 2026-12-02 — ADR-0156 : implémentation MultiScrBlt intégrée (PR #352)

- **Décision** : ADR-0156 est implémenté et intégré dans `main` par la PR #352 (`8ef4b5444d836bfe43d243267056f6ebe970e94a`). Le profil MultiScrBlt conserve son index 17 non annoncé et son unique ROP SRCCOPY.
- **Clipping** : `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS`, reconstruction cumulative non clippée des `DELTA_RECTS`, clipping conjoint source/destination et conservation de la correspondance pixel à pixel. Les coupes gauche/haut translatent source et destination ensemble ; les coupes droite/bas réduisent les deux dimensions. L'ordre des rectangles et les copies avec recouvrement sont préservés.
- **Atomicité et bornes** : validation complète avant rendu, rollback de l'état protocolaire et absence d'écriture partielle sur erreur. Les rectangles invisibles restent dans le budget de décodage ; les tampons sont bornés par la surface visible. Aucun héritage des bornes sans indicateurs explicites.
- **Correction CI** : le premier job Windows Server 2019 échouait dans le banc Docker FreeRDP (installation APT), sans échec du proxy. Après relance du job, le build FreeRDP et l'ensemble des étapes ont réussi. Un défaut distinct de réactivation après Deactivate All a été corrigé : le DPU reçu pendant la réactivation est désormais reconnu comme fin de session et non comme échange MCS/GCC malformé.
- **Validation locale** : `go test ./pkg/rdp -count=1`, `go test -race ./pkg/rdp -count=1`, `gofmt` et `git diff --check` : PASS. Le test ciblé Windows Server 2019 `TestRDPWindowsIsolation_Reactivation` passe en CI ; aucun test Windows exécuté sur LT209227.
- **CI GitHub** : Fuzz run `46860780627` PASS ; CI run `46860780597` PASS ; Windows RDP run `46860780599` PASS après rerun, y compris Windows Server 2019 16 bpp/session none et les profils Windows Server 2022.
- **Nettoyage** : branche distante et locale `feat/rdp-multiscrblt-clipping` supprimées ; worktree dédié retiré.


## 2026-12-02 — ADR-0157 accepté

- ADR-0157 « MultiDstBlt respecte les bornes de clipping RDP » est accepté explicitement le 02/12/2026.
- L'implémentation peut commencer en conservant l'index de négociation 15 non annoncé, les trois ROP destination-only existants, les limites de 45 rectangles / 395 octets, la reconstruction cumulative non clippée des `DELTA_RECTS`, le clipping sur bornes explicites puis bureau, et l'atomicité du framebuffer / état protocolaire.
- Les tests doivent couvrir les intersections partielles et vides, les rectangles invisibles dans la chaîne delta, les trois ROP, l'absence d'écriture partielle et le rollback. Tests Windows uniquement en CI.


## 2026-12-02 — ADR-0157 : implémentation MultiDstBlt

- **Décision** : ADR-0157 accepté ; implémentation en cours sur `feat/rdp-multidstblt-clipping` (PR #354).
- **Contrôle de protocole** : MultiDstBlt accepte uniquement les bits de contrôle Standard, TypeChange, Bounds et ZeroBoundsDeltas ; `TS_ZERO_BOUNDS_DELTAS` sans `TS_BOUNDS` est refusé. Les bornes absolues et delta utilisent le décodeur partagé et restent transactionnelles. L'ordre sans `TS_BOUNDS` ne réutilise pas les bornes précédentes.
- **Géométrie** : le décodeur spécifique à MultiDstBlt conserve les coordonnées signées hors bureau jusqu'à la reconstruction complète de `DELTA_RECTS`. Le clipping intervient ensuite contre les bornes inclusives explicites puis le bureau. Les rectangles invisibles ne produisent pas de rendu, mais restent dans le budget de décodage et leur géométrie non clippée reste la base des deltas suivants.
- **Isolation** : le décodeur permissif est distinct du décodeur strict partagé par MultiOpaqueRect et MultiPatBlt ; leurs profils et validations hors bureau restent inchangés. L'index de négociation 15 n'est toujours pas annoncé ; la whitelist ROP reste BLACKNESS, WHITENESS et DSTINVERT.
- **Atomicité** : les listes complètes sont décodées et validées avant création des rectangles framebuffer. Une erreur tardive renvoie l'état initial et aucune mise à jour partielle ; les bornes explicites valides sont commises même si tous les rectangles sont invisibles.
- **Tests ajoutés** : bornes absolues/delta/zero-delta, absence d'héritage implicite, bornes inversées, clipping gauche/haut/droite/bas du bureau, intersections partielles et vides, rectangle invisible suivi d'un delta visible, rollback tardif, trois ROP pixel par pixel et seeds fuzz dédiés.
- **Validation locale** : `make test` PASS (tous les modules Go) ; `make vet` PASS ; `make build` PASS ; `go test ./pkg/rdp -count=1` PASS ; `go test -race ./pkg/rdp -count=1` PASS ; fuzz `FuzzParseRDPOrdersUpdate` PASS (plus de 214 000 exécutions) ; `git diff --check` et `gofmt` PASS. Aucun test Windows exécuté localement.


## 2026-12-03 — ADR-0160 : relevé d'activité privilégiée, incrément 2 (Audit Service)

- **Décision** : ADR-0160 accepté le 3 décembre 2026 (#358 proposé, #359 accepté). Incrément 2 livré sur `feat/adr-0160-audit-report` : `POST /audit/v1/reports/privileged-activity`, interne, `admin-cli` et `api-gateway` seulement.
- **Ce que fait la route** : elle vérifie la chaîne et les archives dans une seule lecture, compte les agrégats de `[from, to)`, écrit `audit.activity_report.served` au nom du lecteur, puis répond. Une vérification impossible donne `503`, jamais un rapport partiel.
- **Défaut corrigé** : la lecture des archives ne rendait que les événements d'injection (suffisant pour ADR-0112). Un rapport sur des mois archivés aurait compté 2 événements au lieu de 7. Elle rend maintenant tous les événements vérifiés.
- **Écart de données constaté** : aucun événement de session du Broker ne porte `protocol`. La ventilation par protocole est donc entièrement `unknown` jusqu'à l'incrément 2 bis.
- **Mesures** (PostgreSQL 16 en Docker, WSL2) : 10 000 événements, rapport en 127 ms ; 100 000 événements, 1,42 s. 1 000 000 n'est pas mesuré. Le coût est celui de toute la chaîne, pas de la période.
- **Validation locale** :
  - tests de l'Audit Service, avec `-race` sur `application` et `interfaces`, et PostgreSQL réel en schéma isolé : PASS ;
  - test de contrats (`activityReportRequest` déclaré) : PASS ;
  - intégration `SecretInjection|Archiv|AuditChain|VerifyChain|SessionAlert` sur processus réels : PASS (97 s) ;
  - 8 mutations, 8 tuées.
- **Environnement** : dans un worktree neuf, `make proto-gen` est nécessaire avant les tests d'intégration. Sans lui, la Gateway ne compile pas (`proto/recording/v1` absent, fichiers `*.pb.go` hors de git).


## 2026-12-04 — ADR-0160 : incrément 2 bis (Session Broker)

- **Fait** : le Broker écrit `protocol` dans les détails de `session.create`, `session.connect`, `session.terminate` et `session.expire`, réussis ou refusés. Le relevé d'activité ventile désormais les nouvelles sessions par protocole. Les événements plus anciens restent sous `unknown`.
- **Décision renversable** : l'ADR ne nommait que `create` et `connect`. J'ai ajouté `terminate` et `expire`, que le rapport compte aussi.
- **Changement de port** : `AuditEmitter` exige `EmitEventWithDetails`. Le client HTTP réel l'avait déjà ; deux doubles de test l'ont reçu.
- **Validation locale** : tests du Broker PASS, 8 mutations sur 8 tuées, tests d'intégration sur processus réels (voir PR).

## 2026-12-04 — ADR-0160 : incrément 3 (Gateway, Authorization, seed)

- **Fait** :
  - route publique `GET /reports/privileged-activity?from=…&to=…`, sous `audit:activity-report:read` sur `audit:activity-report:all` ;
  - le lecteur est l'utilisateur du jeton ;
  - politique du seed pour `session-auditor` ;
  - contrat `ServedPrivilegedActivityReport` dans `openapi.yaml`.
- **Décisions renversables** :
  - plafond de 2 rapports simultanés dans l'Audit Service (`429 report_busy`, sans file) ;
  - refus de permission non écrits dans la chaîne (la Gateway n'a pas d'émetteur d'audit) ;
  - capacité d'interface reportée à l'incrément 4.
- **Validation locale** :
  - tests Gateway et Audit Service : PASS, `-race` compris ;
  - 15 mutations, 15 tuées ;
  - parcours mTLS sur neuf processus réels : PASS ;
  - tests de contrats : PASS.
- **Limite non traitée** : le relais Vite du sandbox (`apiPaths`) ne relaie pas `/reports`. L'Admin UI de l'incrément 4 devra l'ajouter.

## 2026-12-04 — ADR-0160 : incrément 4 (Admin UI)

- **Fait** : l'onglet « Rapports » d'Audit & conformité affiche le relevé d'activité privilégiée, sa couverture et son empreinte.
  - La capacité d'interface `audit.activityReport` est ajoutée (Gateway, UI, `openapi.yaml`).
  - Le bouton d'en-tête « Générer un rapport » ouvre l'onglet pour qui a la permission.
  - Le relais Vite du sandbox relaie `/reports`.
- **Décisions renversables** :
  - la période est saisie en jours UTC inclus, par défaut les 30 derniers jours ;
  - une fin dans le futur est ramenée 5 s avant l'horloge du navigateur ;
  - l'onglet sans permission dit laquelle manque, au lieu de disparaître : c'est un onglet d'un écran partagé, pas une page à part.
- **Validation locale** :
  - Vitest 385/385, build OK ;
  - Gateway : tests de capacités PASS ;
  - mTLS sur processus réels : PASS ;
  - 9 mutations UI, 9 tuées.

## 2026-12-04 — ADR-0160 : incrément 5 (bout en bout), ADR mis en œuvre

- **Fait** : le relevé d'activité privilégiée est prouvé sur processus réels.
  - Sous mTLS, sur neuf processus : une vraie session SSH est comptée exactement (`ssh` : 1 créée, 1 connectée, rien sous `unknown`). Empreinte recalculée, aucun identifiant dans la réponse, demi-permissions refusées, identités mTLS refusées.
  - Sur PostgreSQL réel : les mois archivés sont comptés. Une archive retirée ou un événement altéré donne `503`, sans rapport. La même empreinte revient après restauration.
- **Contre-épreuves** : 6 mutations de production, 6 tuées par ces tests.
- **Piège de test** : une période qui finit sur la seconde en cours peut être vide, ou incomplète. Le test attend la seconde suivante avant de demander le relevé.
- **Reste** : l'export CSV/PDF (incrément ultérieur) et la mesure à 1 000 000 d'événements.

## 2026-12-04 — ADR-0161 proposé : les lectures self-service du User Portal

- **Constat** : ADR-0075 (application `web/user-portal/`) est `Proposé` depuis le 6 novembre et suppose des contrats qui n'existent pas.
  - Un opérateur ne peut pas lister les comptes sur lesquels il peut ouvrir une session : `GET /vault/accounts` est une route d'administration.
  - Il ne peut pas non plus lister ses propres sessions : `GET /sessions` rend les décisions en attente, `/sessions/search` est une recherche d'audit.
- **Proposé** : ADR-0161, `GET /me/accounts` et `GET /me/sessions`.
  - Le catalogue est filtré par le Vault avec la décision exacte `session:create` de l'Authorization Service, par lots.
  - Les sessions sont celles du demandeur, et une ligne non attestée donne `503`.
- **Accepté** : ADR-0161 par le propriétaire le 4 décembre 2026 (« Accepté »). ADR-0075 reste `Proposé`.

## 2026-12-04 — ADR-0161 : incrément 2 (`GET /me/accounts`)

- **Fait** : le catalogue d'un opérateur.
  - Le Vault lit ses comptes actifs (quatre colonnes) et demande à l'Authorization Service la décision exacte `session:create`, par lots de 100.
  - La Gateway expose `GET /me/accounts`, sans paramètre.
- **Écart avec l'ADR** : la route interne est `/vault/v1/usable-accounts`, et non `/vault/v1/accounts/usable`. Sous le préfixe, elle relevait d'une règle d'appelants qui admet le Broker.
- **Mesure** : à 4 992 comptes actifs, le pire cas (50 lots) prend de 181 à 298 ms, et 1,42 s au premier appel.
- **Incident corrigé pendant les contre-épreuves** :
  - mon script sauvegardait les fichiers par nom de base, et deux fichiers s'appellent `usable_accounts.go` ;
  - la restauration a écrasé la version `application` par la version `interfaces` ;
  - le fichier, non encore commité, a été réécrit à l'identique, et les tests le confirment ;
  - les sauvegardes se font désormais par chemin complet.

## 2026-12-04 — ADR-0161 : incrément 3 (`GET /me/sessions`)

- **Fait** : un opérateur liste les sessions qu'il a demandées, les plus récentes d'abord, avec leur statut effectif.
  - Le Broker vérifie le demandeur et l'attestation de chaque ligne ; une ligne douteuse donne `503` à toute la page.
  - La Gateway revérifie le demandeur de chaque session relayée.
  - Migration 009 : un index `(requested_by, created_at DESC, id DESC)`.
- **Écart** : la route interne est `/sessions/mine`, sans `/v1`, comme les autres routes du Broker.
- **Piège rencontré** : le test de contrats prend toute table `map` à clés en snake_case pour une structure JSON interne. La liste des statuts de la Gateway est devenue un `switch`.
- **Validation locale** :
  - Broker sur PostgreSQL, Gateway, mTLS sur processus réels, contrats : PASS ;
  - 11 mutations, 11 tuées.

## 2026-12-04 — ADR-0161 : incrément 4 (bout en bout), ADR mis en œuvre

- **Fait** : `TestSelfService_EndToEnd_…`, sur processus réels, Broker sur PostgreSQL.
  - Le catalogue est égal, compte par compte, à la décision de création de session : une politique `deny` retire un compte, et la ressource sans l'action ne donne rien.
  - Chacun ne voit que ses sessions, demandes refusées comprises.
  - Une ligne altérée en base donne `503` à son demandeur seul. L'Authorization Service arrêté donne `503` sans liste.
- **Contre-épreuves** : 4 mutations de production, 4 tuées. Une cinquième était équivalente et a survécu (rôle sans politique `session:create`).
- **Reste pour le User Portal** :
  - ADR-0075, l'application `web/user-portal/`, toujours `Proposé` ;
  - aucune interface ne consomme encore `/me/accounts` ni `/me/sessions`.

## 2026-12-04 — ADR-0161 dans l'Admin UI

- **Fait** :
  - le formulaire de demande de session propose le catalogue de l'appelant (`GET /me/accounts`), et choisir un compte fixe son protocole ;
  - la saisie libre reste possible ;
  - un onglet « Mes sessions » (`GET /me/sessions`), adressable en `/sessions/mine`.
- **Décision renversable** : les écrans sont dans l'Admin UI, pas dans `web/user-portal/`, et ADR-0075 n'est pas tranché. Ils y seront repris s'il est accepté.
- **Validation locale** : Vitest 396/396, build OK, 7 mutations UI, 7 tuées.
- **Contre-épreuve d'abord survivante, puis corrigée** : une liste qui restait affichée quand une page suivante échouait. Le test ne couvrait que l'échec de la première page.
## 2026-12-04 — ADR-0075 accepté

- **Accepté** par le propriétaire le 4 décembre 2026 (« Accepté ADR-0075 et créer web/user-portal/ »).
- **Note à l'acceptation** ajoutée à l'ADR : ADR-0137 accepté, paquets partagés existants, contrats d'ADR-0161, aucun chemin `/portal/` servi.
- **Suite** : UP-01, les fondations de `web/user-portal/`.

## 2026-12-04 — ADR-0075 : UP-01, fondations de `web/user-portal/`

- **Fait** :
  - connexion par compte local et code à usage unique, jeton en mémoire seulement ;
  - coque partagée avec « Accueil » seulement ;
  - thème système, clair ou sombre ;
  - build sous `/portal/`, pas encore servi.
- **Piège npm** : `npm install` plante dans le résolveur de pairs (`Cannot read properties of null (reading 'edgesOut')`) avec les paquets `file:` qui déclarent des pairs. Contournement : partir du lockfile de l'Admin UI, ajuster la racine, puis `npm install`, qui élague. Le résultat est un sous-ensemble strict aux mêmes versions, et `npm ci` le reproduit.
- **Validation** : Vitest 9/9, build, audit npm PASS, `make ui-test` couvre les deux applications ; 7 mutations, 7 tuées.

## 2026-12-04 — ADR-0075 : UP-02, accueil et ressources du portail

- **Fait** :
  - l'accueil résume le catalogue de `GET /me/accounts` : le nombre de comptes, et ceux soumis à approbation ;
  - « Ressources » liste les comptes et permet d'y chercher sur le nom, l'identifiant et le protocole.
- **Garanties** :
  - une réponse hors contrat est rejetée entière ;
  - le texte du serveur n'est jamais affiché ;
  - le catalogue est lié au jeton qui l'a lu ;
  - la déconnexion et la fermeture de la page annulent la lecture en cours.
- **Validation** : Vitest 31/31 (22 pour UP-02), build OK ; 20 mutations, 20 tuées. Deux avaient d'abord survécu : une recherche sensible à la casse, et une réponse annulée qui s'affichait quand même ; les tests ont été renforcés.
- **Décision renversable** : pas de bouton de demande depuis la liste, qui viendra avec UP-03 et UP-04.
- **Reste** : la Gateway ne sert pas `/portal/`.

## 2026-12-04 — ADR-0075 § 7 : la Gateway sert `/portal/`

- **Fait** :
  - `NewPortalHandler` (dans `ui.go`), `WithPortal` et `USER_PORTAL_DIR` ;
  - même gestionnaire et mêmes en-têtes que `/ui/` ;
  - sans la variable, rien n'est servi ;
  - l'image Compose construit le portail, et `deploy/docker-compose` le sert.
- **Validation** :
  - tests de la Gateway OK, dont 4 nouveaux ;
  - étape `ui` de l'image construite en local : `index.html` sans script ni style en ligne ;
  - le parcours Compose vérifie `/portal/` (CI) ;
  - 6 mutations, 6 tuées.
- **Décision renversable** : pas de portail dans la prévisualisation Base44.
- **Limite** : aucun test de navigateur sur le portail servi par la Gateway.

## 2026-12-04 — ADR-0075 : UP-04, sessions du portail

- **Fait** :
  - rubrique « Sessions » : historique de `GET /me/sessions` (état, échéance, justification), filtre par état, pagination ;
  - connexion SSH avec ticket à usage unique affiché, jamais gardé ;
  - terminaison après confirmation nommée.
- **Garanties** :
  - page hors contrat rejetée entière ;
  - une requête par clic, aucune mutation rejouée ;
  - le ticket disparaît à son échéance, et quand on quitte la page.
- **Validation** : Vitest 66/66 (35 pour UP-04), build OK ; 24 mutations, 24 tuées après 5 tests ajoutés.
- **Incident** : la session s'est interrompue pendant la première passe de mutations, et une mutation est restée dans `sessions.ts`. Elle a été détectée par les tests et retirée. Le script restaure désormais chaque fichier dans un `finally`.
- **Décisions renversables** :
  - pas de création de session dans le portail (UP-03) ;
  - pas de bouton d'écran (UP-05) ;
  - la durée affichée est le temps restant, faute de date de début dans le contrat.

## 2026-12-04 — ADR-0075 : UP-03, demandes d'accès du portail

- **Fait** :
  - rubrique « Demandes » : formulaire sur le catalogue (`POST /sessions`) ;
  - « Mes demandes » avec les étapes de chacune, tirées de ce que l'API rend.
- **Garanties** :
  - une requête par clic, jamais rejouée ;
  - une réponse incertaine renvoie vers la liste ;
  - aucune date inventée ;
  - le protocole envoyé est celui du compte.
- **Validation** : Vitest 97/97 (31 pour UP-03), build OK ; 27 mutations, 27 tuées après 3 tests ajoutés. Le script de mutations restaure chaque fichier dans un `finally`.
- **Décisions renversables** : pas de break-glass, ni de saisie hors catalogue, dans le portail.

## 2026-12-04 — ADR-0075 : UP-06, approbations du portail

- **Fait** :
  - rubrique « Approbations », offerte à tous : la liste de ce que l'appelant peut décider (`GET /sessions?status=pending_approval`) ;
  - approuver ou rejeter, après une confirmation qui dit ce qui suit.
- **Garanties** :
  - page hors contrat rejetée entière, y compris la propre demande de l'appelant ;
  - une requête par clic, jamais rejouée ;
  - une réponse qui ne confirme pas la décision relit la liste.
- **Validation** : Vitest 125/125 (28 nouveaux), build OK ; 23 mutations, 23 tuées.
- **Écart** : un échec intermittent d'un test, pendant l'installation ou juste après, sans reproduction en 15 passes. Les délais des tests ont été relevés (requêtes 5 s, test 20 s). S'il revient en CI, noter quel test.

## 2026-12-04 — ADR-0162 accepté (visualiseur d'écran partagé)

- **Proposé** (#384) parce qu'UP-05 demandait de partager le client d'écran de l'Admin UI, ce qu'ADR-0075 ne permettait pas.
- **Accepté** par le propriétaire le 4 décembre 2026 (« Accepté »). ADR-0075 § 3 reçoit la ligne `web/packages/screen/`.
- **Suite** : incrément 1, le déplacement sans changement visible, validé sur Windows.

## 2026-12-04 — ADR-0162, incrément 1 : le paquet `@openbastion/screen`

- **Fait** : `web/packages/screen/` reçoit `protocol.ts`, `keys.ts` et `ScreenView` (le cœur de l'ancien `ScreenViewer`). Les textes sont passés par l'application, et le collage de secret par `renderPaste`. L'Admin UI garde `ScreenViewer` comme enveloppe (i18n, `OperatorPaste`, codes de fin) ; ses chemins d'import `./protocol` et `./keys` restent valides.
- **Mesuré** : Admin UI 397 tests (+1, le collage offert seulement avec une clé), User Portal 125 tests, `tsc` et `vite build` propres, étage `ui` de l'image construit. Mutations sur le code déplacé : 5 sur 5 tuées, après deux tests ajoutés (collage rendu par l'enveloppe ; sous-protocole comparé à la valeur littérale des services Go).
- **Échec intermittent** : un test de l'Admin UI a échoué une fois juste après le rebase (396 sur 397), sans que son nom ait été relevé ; il ne s'est pas reproduit en 10 exécutions complètes. Rien ne le relie au déplacement, mais rien ne l'en exclut : à surveiller en CI.
- **Non vérifié en local** : tests de navigateur d'écran et jobs Windows (CI seulement), pas plus que la prévisualisation Base44.
- **Écarts** consignés dans l'ADR : tests restés dans l'Admin UI, pas de construction du paquet.
- **Suite** : incrément 2, « Ouvrir l'écran » dans le portail.

## 2026-12-05 — ADR-0162, incrément 2 : l'écran dans le User Portal (UP-05)

- **Fait** : « Ouvrir l'écran » pour une session RDP ou VNC active de « Mes sessions ». `Api.connectScreen` est le seul appel du portail en `credentials: "same-origin"` (cookie `HttpOnly` d'attachement). `validScreenAttach` exige les trois clés, le protocole de la session, et le chemin `/sessions/{id}/screen` de cette session. L'écran est `ScreenView`, dans les mots du portail. Pas de collage de secret.
- **Mesuré** : User Portal 139 tests (+14), `tsc` et `vite build` propres ; Admin UI 397 tests inchangés. Mutations : 16 sur 16 tuées, après deux tests ajoutés.
- **Correction de test** : un test attendait le texte « Connexion à la cible… », affiché dès le rendu, alors que le socket s'ouvre dans un effet juste après ; sous charge, il lisait le socket trop tôt. Les tests attendent maintenant le socket lui-même.
- **Non vérifié** : l'écran du portail dans un vrai navigateur, contre la Gateway (incrément 3), et la prévisualisation Base44.

## 2026-12-05 — ADR-0162, incrément 3 : le portail dans un vrai navigateur

- **Fait** : `TestScreenFlow_VNCInAHeadlessBrowser` (`test/integration/screen_vnc_browser_test.go`) reçoit le sous-test « the same screen from the User Portal (ADR-0162) ». La Gateway sert aussi `/portal/` (`USER_PORTAL_DIR`) quand le portail est construit. Le requérant se connecte, ouvre l'écran depuis « Mes sessions », voit la première image et tape une touche que la cible reçoit. La page ne garde ni cookie lisible ni jeton. Terminer la session affiche « La session a été révoquée. » et « Rouvrir l'écran ». ADR-0162 est mis en œuvre ; la limite « aucun test de navigateur du portail » d'ADR-0075 est refermée.
- **Mesuré en local** (WSL, PostgreSQL `obpg`, Chromium de Playwright via `CHROME`, fausse cible RFB) : le test passe en 89,5 s, le sous-test du portail en 2,2 s. Contre-épreuve : un portail construit avec son `connect` en `omit` échoue (« La connexion à l'écran a été perdue »).
- **Deux corrections du test avant qu'il passe** : `innerText` applique les transformations CSS du titre, et une valeur rendue par `eval` est du JSON (`\u00c9`) ; le test lit `textContent` et décode (`evalString`).
- **Limite constatée** : quand l'écran prend fin, la liste du portail n'est pas relue ; la session reste « Active » jusqu'à « Actualiser » (consigné dans ADR-0075).
- ~~**Non vérifié en local** : le vrai TigerVNC (CI seulement) et la prévisualisation Base44, qui ne sert pas le portail.~~ **Clos pour Base44 par ADR-0185 (8 décembre 2026)** : la prévisualisation sert maintenant le portail via la Gateway ; la validation réelle est ajoutée à cet incrément. Le vrai TigerVNC reste vérifié en CI seulement.

## 2026-12-05 — ADR-0163 accepté ; incrément 2, l'activité d'un utilisateur dans l'Audit Service

- **Accepté** par le propriétaire le 5 décembre 2026 (« Accepté ADR-0163 »).
- **Fait** : `POST /audit/v1/me/activity`, appelant `api-gateway` seul. Il rend les événements dont l'utilisateur est l'acteur, et les `auth.login_refused` sous son nom exact, sur l'historique vérifié. Six champs par événement, sans détails ; 31 jours et 200 événements au plus, `truncated` au-delà ; la lecture n'écrit rien.
- **Mesuré** : sur 100 000 événements, 0,48 à 0,79 s par lecture, contre 1,94 s pour le relevé. Écrire ces 100 000 événements a pris 7 min 15 s ici. Tests de l'Audit Service verts, PostgreSQL compris. Mutations : 25 sur 26 tuées, une équivalente.
- **Limite** : chaque lecture vérifie tout l'historique ; sur une très grande chaîne, la vérification partagée et datée serait un ADR à part (ADR-0163, conséquences).
- **Suite** : incrément 3, `GET /me/activity` à la Gateway.

## 2026-12-05 — ADR-0163, incrément 3 : `GET /me/activity` à la Gateway

- **Fait** : `GET /me/activity?from&to`, sans permission, pour le seul utilisateur du jeton. La Gateway transmet son `sub` et son `username`, relit la réponse de l'Audit Service strictement, et la rend dans l'orthographe publique. Contrat dans `openapi.yaml` (`getMyActivity`).
- **Vérifié** : tests de la Gateway verts ; test de contrat interne vert. Mutations : 18 sur 19 tuées, une équivalente.
- **Non vérifié ici** : le parcours sur processus réels (incrément 6).
- **Suite** : incrément 4, le profil (route interne de l'Authentication et `GET /me/profile`).

## 2026-12-05 — ADR-0163, incrément 4 : le profil de l'appelant

- **Fait** : la route interne `GET /auth/v1/internal/users/{user_id}/profile` (appelant `api-gateway` seul), et `GET /me/profile` à la Gateway. Identité, rôles, TOTP enregistré ou non, dates des clés de sécurité ; ni secret, ni identifiant de clé. Un compte désactivé ou supprimé depuis le jeton reçoit `401`.
- **Vérifié** : tests de l'Authentication et de la Gateway verts, PostgreSQL réel compris ; test de contrat interne vert. Mutations : 30 sur 30 tuées.
- **Constaté** : PostgreSQL date une clé à son insertion (`created_at`), et ignore la date fournie par l'appelant ; le test le dit.
- **Suite** : incrément 5, les rubriques « Activité » et « Profil » du portail.

## 2026-12-05 — ADR-0163, incrément 5 : « Activité » et « Profil » dans le User Portal

- **Fait** : deux rubriques du portail. « Activité » lit `GET /me/activity` sur 7 ou 30 jours ; « Profil » lit `GET /me/profile`, en lecture seule. Les deux réponses sont validées strictement.
- **Vérifié** : Vitest 183/183 (44 nouveaux) ; `tsc` et build verts. Mutations : 19 sur 19 tuées.
- **Limite** : la période de l'activité finit 10 s avant l'horloge de la page (renversable).
- **Non vérifié ici** : un vrai navigateur sur une vraie pile ; c'est l'incrément 6.
- **Suite** : incrément 6, le parcours sur processus réels et le test en navigateur.

## 2026-12-05 — ADR-0163, incrément 6 : bout en bout ; ADR-0163 mise en œuvre

- **Fait** : `TestMeActivityAndProfile_EndToEnd_…` sur processus réels (Audit Service, Authentication sur PostgreSQL, Gateway), avec une partie dans un Chrome sans tête sur le portail construit.
- **Vérifié** : vert en local (WSL, PostgreSQL 16, Chromium de Playwright), sur le portail construit depuis `main`. Quatre contre-épreuves font échouer le test.
- **Conditions** : le test se saute sans `TEST_DATABASE_URL`. La partie navigateur se saute sans portail construit (`make ui-build`) ou sans Chrome.
- **Constaté** : une action de l'utilisateur n'apparaît dans « Activité » qu'au bout de 10 s, la marge d'horloge du portail (renversable).
- **ADR-0163** : mise en œuvre complète (#389 à #393).

## 2026-12-05 — ADR-0165 et ADR-0166 : `@openbastion/auth-ui` et Tailwind sur les tokens

- **Fait** : le paquet `web/packages/auth-ui/` (`AuthFlow`, `SecondFactor`, `EnrollWizard`, `CodeForm`, cérémonies WebAuthn déplacées de l'Admin UI). Il réalise la maquette fournie (`auth-ui-package`, `auth-standalone`) sur le contrat `/auth/login` et `/auth/mfa/*`. Le User Portal passe à `AuthFlow` : clé de sécurité, enrôlement, clé de secours. L'Admin UI utilise `SecondFactor`. Tailwind 4.3.5 par `@tailwindcss/postcss` dans les deux applications, avec le thème `design-tokens/tailwind.css` (`--*: initial`, chaque valeur un `var(--ob-…)`). 178 lignes `.second-factor-*` retirées de `styles.css`.
- **Vérifié** : `make ui-test ui-build` vert (Admin UI 408, portail 187), gardes de tokens vertes. Mutations : 5 sur 5 tuées dans les cérémonies, 5 sur 5 dans le thème, 2 contre-épreuves de compilation. Sur processus réels, avec le Chromium de Playwright (`CHROME`) et PostgreSQL (`obpg`), sont verts : ADR-0134 (enrôlement d'une clé virtuelle), écran VNC (Admin UI et portail), activité et profil du portail, collage opérateur.
- **Non vérifié ici** : `TestScreenFlow_RDPOperatorPasteInAHeadlessBrowser` s'est sauté (cible RDP absente) ; le sélecteur corrigé est le même que celui du test VNC vert. Une vraie clé matérielle. Le rendu visuel dans la prévisualisation Base44.
- **Constaté** : `make build` échoue sur cet hôte, faute de `buf` (`proto-gen`). C'est antérieur à ce changement. La garde d'ADR-0134 (« un rôle strict ne se voit pas proposer de code ») visait `#second-factor-code`, disparu : elle vise maintenant `input[name="code"]`.
- **Non repris de la maquette**, faute de contrat : passkey sans mot de passe, codes de récupération, confiance à l'appareil, push, détection SSO, nom d'appareil, verrouillage côté client.
- **Suite** : migration des classes `ob-*` (backlog § 2.4), une famille de primitives par PR ; puis le premier pas de l'Admin UI dans `AuthFlow` (annuaires, OIDC).

## 2026-12-06 — ADR-0167 : classes `ob-*` vers Tailwind, famille 1 (formulaires et actions)

- **Fait** : `Button`, `Input`, `Textarea`, `Label`, `Checkbox`, `Select`, `Switch`, `Slider`, `InputOTP`, `Form`, `FormField`, `FormDescription`, `RadioGroup`, `Toggle` et `ToggleGroup` sont écrits en utilitaires sur le thème des tokens. Ils portent `data-slot` (et `data-variant` pour `Button`). `cn` repose sur `tailwind-merge` 3.7.3. `styles.css` est découpée en `foundation.css`, `primitives.css` et `styles.css`, et l'entrée Tailwind se charge entre les deux dernières. 71 sélecteurs retirés de `primitives.css`, 2 de `styles.css` ; 24 réécrits en `[data-slot="…"]`. Il reste 137 classes `ob-*` sur 165.
- **Vérifié** : banc d'équivalence (hors dépôt) à 0 écart sur les builds avant et après.
  - Au repos : 69 relevés et 14 877 éléments pour l'Admin UI, 21 et 1 207 pour le portail.
  - En `:hover`, `:focus-visible` et `:active` forcés, et en `forced-colors` : 7 767 et 1 035.
  - Contre-épreuve : une mutation du fond de survol donne 68 écarts.
  - `make ui-test ui-build` vert (Admin UI 413, portail 187). Trois mutations de `cn` et des primitives sont tuées.
  - Navigateur sur processus réels, verts : ADR-0134, écran VNC, activité et profil, collage opérateur.
  - `docker build --target ui` vert.
- **Constaté** :
  - Tailwind écrit `[font:inherit]` après `text-*` ; d'où l'utilitaire `inherit-font`.
  - `tailwind-merge` retire `leading-*` devant `text-sm` ; d'où une exception dans `cn`.
  - Quatre bancs lancés en parallèle donnent de faux écarts (largeurs de colonnes) ; le banc se lance seul.
- **Non vérifié ici** : le second facteur, et les primitives absentes des écrans du banc (`Slider`, `RadioGroup` horizontal). Pour eux, l'équivalence tient à la conversion règle par règle et au test qui compile chaque classe.
- **Suite** : famille 2, les retours (`Alert`, `Notice`, `Badge`).

## 2026-12-06 — ADR-0167, famille 2 : retours ; banc fiabilisé

- **Fait** : `Alert` et `Badge` sont écrits en utilitaires ; ils portent `data-slot` et `data-tone`. `noticeClass` est exporté pour les quatre avis d'erreur dessinés en élément simple. 12 sélecteurs retirés de `primitives.css`, 5 réécrits dans `styles.css`. Il reste 126 classes `ob-*`.
- **Constaté** :
  - Les quatre avis portaient `ob-notice--error`, une classe sans règle : ils restent sans teinte, à l'identique. Les passer en `danger` est un choix visible du propriétaire.
  - Un `index.html` local non commité chargeait une police Google. Elle entrait dans les builds du banc, et rendait les largeurs de texte aléatoires : c'était le « faux écart en parallèle » noté pour la famille 1.
  - Le banc attend maintenant `document.fonts.ready` et deux images stables. Les références sont reconstruites depuis le commit de #394, sans police réseau.
- **Vérifié** : avec ce banc, la référence contre elle-même, la famille 1 (#395) et la famille 2 donnent 0 écart, au repos et en états forcés, pour l'Admin UI et le portail. Contre-épreuve : une couleur de badge modifiée donne 459 écarts. `make ui-test ui-build` vert (413 et 187 tests). Les quatre tests de navigateur Go sont verts.
- **Repris dans ce lot, depuis les modifications locales** : ADR-0142 « maquette » renuméroté ADR-0164, titres des pages, `go.work.sum`. Ne sont pas repris : les polices Google, bloquées par la CSP servie, et les classes de palette sur `<body>`, exclues par ADR-0166.
- **Suite** : la page de connexion commune (ADR-0168), puis la famille des surfaces.

## 2026-12-06 — ADR-0168 : une seule page de connexion pour l'Admin UI et le User Portal

- **Fait** :
  - `@openbastion/auth-ui` exporte `AuthShell`, la page de l'écran de référence : panneau de marque, langue, carte, aide et mentions. `AuthFlow` reçoit au premier pas `before` (fournisseurs OIDC et séparateur), `sources` (annuaires) et `remember` (identifiant retenu par l'application). Son en-tête suit les tokens de connexion, et non plus `warning`.
  - L'Admin UI s'en sert pour sa connexion (en deux temps) et pour son retour OIDC. Le portail s'en sert aussi, avec le panneau. Environ 500 lignes `login-*` sont retirées de `styles.css`.
  - L'accent se choisit par `data-portal` : bleu par défaut, orange sous `[data-portal="admin"]` (`--ob-palette-orange-*`). `check-contrast.mjs` vérifie 11 paires de connexion, par application et par thème.
- **Constaté** :
  - En thème sombre, la page n'était pas claire, contrairement à ce qu'annonçait `foundation.css`. Ses tokens reposaient sur les neutres que le thème sombre redéfinit, et les champs gardaient un fond blanc sous un texte clair.
  - Corrigé : neutres propres (`--ob-palette-login-neutral-*`), `color-scheme: light`, champs sur les tokens de connexion. Les captures en clair et en sombre ont été relues.
  - La garde qui compile chaque classe a trouvé `pt-32` et `pt-24`, absents de l'échelle des tokens.
  - Relevé par le propriétaire : au survol, l'action de l'Admin UI passait au bleu. Le survol était écrit `hover:`, et celui de la variante `primary` (`[&:hover:not(:disabled)]:bg-accent-strong`), plus spécifique, l'emportait ; `tailwind-merge` gardait les deux. Corrigé avec le même préfixe, pour l'action et pour les boutons fantômes de la carte ; deux gardes le vérifient.
  - Relevé ensuite : « Continuer », vide et survolé, devenait blanc. La règle `button:hover` de `styles.css` (élément et pseudo-classe) s'applique aussi aux boutons désactivés et l'emporte sur un utilitaire ; l'ancienne page la masquait par `.login-form button[type="submit"]`. Corrigé par `[&:hover:disabled]:` sur les boutons de la carte, mesuré dans le Vite du propriétaire (orange à 50 % au survol), avec une garde. Hors de la page, tout bouton désactivé et survolé garde ce défaut : antérieur, à traiter avec la migration de `Button`.
- **Vérifié** :
  - Banc d'équivalence, hors page de connexion : 0 écart au repos (69 et 21 relevés) et en états forcés (7 767 et 1 035). Le pointeur est remis à l'origine après la connexion ; sans cela, 24 faux écarts, tous des survols de lignes et d'onglets.
  - `make ui-test ui-build` vert : Admin UI 419 tests, portail 188.
  - Contre-épreuves : `border-warning` remis sur la carte fait échouer la garde ; l'orange 400 sur l'action principale fait échouer le contraste (2,26:1).
  - Navigateur sur processus réels, verts : ADR-0134, écran VNC (Admin UI et portail), activité et profil, collage opérateur, injection de secret.
- **Changé pour les tests** : la connexion de l'Admin UI passe par « Continuer ». Les tests Go l'appellent par `enterCredentials` (`cdp_test.go`), et les specs Playwright (`e2e/support.ts`) suivent.
- **Choix renversables** :
  - le badge « Administration » et le sous-titre « Console d'administration » ;
  - l'orange 700 du Tailwind d'origine (#C2410C) ;
  - le lien « Mot de passe oublié ? », retiré faute de route.
- **Suite** : l'annuaire et l'OIDC dans le portail (le paquet les accepte déjà), puis la famille des surfaces (ADR-0167).

## 2026-12-06 — ADR-0168 (suite) : l'annuaire dans le portail

- **Fait** : le portail lit `GET /auth/ldap`, comme l'Admin UI, et passe le choix à `AuthFlow` (`sources`). Le premier annuaire est choisi d'abord, et le compte local reste offert. L'annuaire est envoyé par son identifiant à `POST /auth/ldap/login` ; celui des variables `LDAP_*` (identifiant vide) part sans nom, comme dans l'Admin UI. Une réponse hors contrat, un refus ou `enabled: false` laissent le compte local seul.
- **Vérifié** :
  - Tests du portail : 192, verts trois fois de suite. Ils couvrent l'annuaire par défaut, le choix par identifiant, le compte local choisi, l'annuaire sans identifiant et les réponses hors contrat. La lecture des annuaires part sans jeton.
  - Contre-épreuve : la route forcée sur `/auth/login` fait échouer trois tests.
  - Un échec isolé de `screen.test.tsx` (« closes the screen… ») ne s'est pas reproduit, ni seul ni en trois passages complets.
- **Non vérifié ici** : la connexion par annuaire du portail dans un navigateur, sur processus réels, contre un vrai annuaire. La route est celle de l'Admin UI, couverte côté serveur.
- **Écarté, à décider** : l'OIDC dans le portail. La Gateway n'a qu'une URL de retour (`OIDC_REDIRECT_URL`, vers `/ui/oidc/callback`). Il faut un ADR : soit une seconde URL de retour liée à l'état, soit un retour commun qui renvoie vers l'application d'origine.
- **Non repris** : les deux `index.html` locaux du propriétaire, avec leurs polices Google et leurs classes de palette sur `<body>`. Les polices sont bloquées en production par la CSP de l'invariant d'ADR-0036 (`style-src 'self'`), et chargées en développement seulement. Les classes de palette sont exclues par ADR-0166. L'alternative serait des polices hébergées par l'application, sous licence OFL : c'est une dépendance nouvelle, et un rendu visiblement changé, à décider par le propriétaire.

## 2026-12-06 — ADR-0169 proposé : l'OIDC dans le portail

- **Fait** : ADR-0169 rédigé (`Proposé`), sans code. Il prévoit une seconde URL de retour, facultative, par fournisseur (`OIDC_PORTAL_REDIRECT_URL`, `portal_redirect_url`). L'application est enregistrée dans la tentative (`application` à `start` et à `callback`). L'échange se fait avec l'URL de retour de la tentative, et un rappel venu de l'autre application est refusé. `GET /auth/oidc` reçoit `applications`, et l'audit enregistre `application`.
- **Constaté en lisant le code** : l'URL de retour sert à l'autorisation et à l'échange (`oidc_provider.go`) ; la tentative ne dit pas pour quelle application elle a été ouverte.
- **Choix révisé** : j'avais d'abord recommandé un retour commun qui renvoie vers l'application d'origine. Je l'ai écarté : il ajoute un saut qui porte le code, il oblige la Gateway à lire la tentative sans la consommer, et il change l'URL déjà déclarée chez les fournisseurs.
- **Suite** : mise en œuvre après le go du propriétaire. Les tests à écrire sont listés dans l'ADR.

## 2026-12-06 — ADR-0169 accepté et mis en œuvre : l'OIDC dans le portail

- **Fait** : ADR-0169 `Accepté` (« Accepté » du propriétaire). Authentication Service : `StartOIDCFor`/`FinishOIDCFor`, l'application dans la tentative (migration `011`, `application TEXT NOT NULL DEFAULT 'admin-ui'`), l'URL de retour choisie par l'adaptateur (`OIDCConfig.PortalRedirectURL`), `ErrUnknownApplication` (`400`), `ErrNotOffered` (`404`), `application` dans `auth.login`. Gateway : `application` admis à `start` et `callback` (deux noms, sinon `400`), gardé dans la liste `GET /auth/oidc`. Portail : les boutons des fournisseurs offerts au portail, la page `/portal/oidc/callback`. Contrat `openapi.yaml`, documentation d'administration et de déploiement.
- **Écart trouvé en route** : la Gateway reconstruit `GET /auth/oidc` champ par champ (`id`, `label`) ; sans changement, `applications` y aurait été perdu et le portail n'aurait jamais rien offert. Corrigé et testé.
- **Correction de l'ADR** : il disait que les refus OIDC (`auth.login_refused`) nommeraient l'application ; ces refus ne sont pas audités aujourd'hui. Point 6 corrigé ; reste au backlog.
- **Limite** : le bout en bout suit les redirections de Dex en HTTP, pas dans un navigateur réel ; l'Admin UI n'envoie toujours pas `application` (le défaut `admin-ui` vaut pour elle).

## 2026-12-06 — `533ff962` corrigé sur place (connexion : SSO, verrouillage)

- **Constat** (mesuré) : le commit poussé sur la branche de #400 ne compilait pas (`Clock` absent d'`@openbastion/icons`, étape `mfa-verify` inexistante) ; 154 tests du portail et 29 de l'Admin UI échouaient ; un « @ » devenait obligatoire, ce qui fermait la porte à `operator`, `auditor` et aux comptes d'annuaire ; le verrouillage côté client (4 échecs, 30 s) ne se levait qu'au rechargement ; textes et couleurs (`amber-*`) écrits dans le paquet ; commit non signé.
- **Choix du propriétaire** : « Corriger sur place ». Gardé : la secousse au refus, une attente visible. Réparé : l'attente est celle du `429` de la Gateway (`Retry-After`), sans compteur client ; aucune étape SSO ni domaine codé en dur ; identifiant libre ; textes des applications, tokens d'assurance, animation en token (`--ob-motion-shake`). La correction de `repository-structure.md` est gardée.
- **Choix renversables** : la secousse respecte `prefers-reduced-motion` ; l'Admin UI lit maintenant `Retry-After` (`ApiError.retryAfter`), comme le portail.

## 6 décembre 2026 — rsync à travers le proxy SSH (ADR-0082, accepté)

- **Fait** : le proxy SSH accepte le côté serveur de rsync (`rsync --server [--sender]`), dans une grammaire fermée. La cible exécute une ligne canonique, chaque mot entre apostrophes. Le début est enregistré avant que la cible démarre ; la fin (statut, durée, octets du flux) avant que le client reçoive le statut.
- **Vérifié** :
  - tests unitaires et fuzzing de la grammaire ;
  - ordre au niveau du codec ;
  - 19 mutants tués sur 20, le survivant équivalent et dit ;
  - `transfer_flow_test.go` sur huit processus ;
  - `make test-rsync-interop` : un vrai sshd OpenSSH sur Debian bookworm (rsync 3.5.0) et Alpine 3.21 (rsync 3.5.2), client rsync 3.2.8 ; vert en local en 17 s.
  - Contre-épreuve : sans l'acceptation, l'envoi échoue (statut 255).
- **Mesuré** : un delta de 7 045 octets pour un fichier de 1,9 Mo modifié en tête.
- **Limites** : ni nom, ni taille, ni empreinte par fichier ; chemins ASCII ; pas de politique par compte. Pas encore testés : la reprise, les très gros fichiers, la révocation en plein transfert.
- **Renversable** : la liste des options admises, et l'apostrophe autour de chaque mot de la ligne canonique.

## 6 décembre 2026 — CI Windows : l'attente de la cible dit sa phase et s'arrête sur une machine morte

- **Constat** : pendant l'installation, chaque sonde RDP échoue pareil (« reading X.224 connection confirm failed ») : dockur publie 3389 dès la première seconde. Le job « session host » du 6 décembre a pris 51 min au lieu de 10 à 13 ; je l'ai annulé en le croyant bloqué, il était lent. Les journaux de dockur n'étaient pas gardés sur annulation : on ne sait pas où ces minutes sont passées.
- **Fait** :
  - l'attente (`windowsTarget`, `windows_wait_test.go`) lit, entre deux sondes, l'état du conteneur, sa dernière ligne de sortie, l'espace occupé par `storage` (ISO puis disque virtuel) et la dernière copie de l'invité dans le partage ; elle les écrit chaque minute dans le journal du test ;
  - elle s'arrête tout de suite si le conteneur n'est plus `running`, et si rien n'a bougé pendant `RDP_WINDOWS_STALL` (15 min ; 16 Mio de croissance comptent pour un progrès). Le plafond de 90 min reste ;
  - sans état du conteneur (pas de docker, hors CI), l'attente est celle d'avant ;
  - les trois jobs gardent les journaux de Windows, l'écran de la machine et le journal de dockur (horodaté) sur annulation et dépassement de délai (`if: always()`).
- **Vérifié** : six tests unitaires ; cinq mutations de la décision, toutes tuées. Pas encore vu sur un vrai job : la prochaine exécution Windows le dira.
- **Renversable** : 15 min de calme, le pas de 16 Mio, une sonde des signaux toutes les 10 s.
- **Pas fait** : relancer une installation bloquée. **Suite** : mettre l'ISO en cache (ADR-0171).

## 6 décembre 2026 — ADR-0171 rejetée : l'ISO de Windows n'est pas mise en cache

- **Mesuré** sur le job 2022 fr-FR de #404, avec l'attente instrumentée de #403 : le téléchargement de l'ISO prend environ 1 min (de 0 à 4,8 Go entre 10:16:35 et 10:17:44 UTC), et l'attente complète de la cible 6 min.
- **Décidé** : #404 fermée sans fusion, sur l'accord du propriétaire. Une minute par job ne justifie ni le script, ni l'action, ni 5 Go de cache. ADR-0171 est consignée au statut `Rejeté`, avec la mesure.
- **Reste ouvert** : les attentes de 50 à 90 min observées le même jour ne viennent pas du téléchargement. Les journaux de dockur gardés sur annulation (#403) le diront. Le redimensionnement RDP instable en CI Windows est au backlog (3.1).

## 6 décembre 2026 — CI Windows : Windows démarre d'abord, le reste pendant son installation

- **Mesuré** sur les jobs réussis du 6 décembre : l'installation de Windows prend environ 6 min. Avant elle, chaque job de la matrice passait environ 3 min sur FreeRDP contre FreeRDP, plus la mise en place de Go. Après elle, PostgreSQL, Node et la construction des services passaient avant les tests.
- **Fait** :
  - dans les trois jobs, Windows démarre juste après `prepare.sh` ;
  - Go, FreeRDP contre FreeRDP, PostgreSQL, Node et la construction (contrats, services, Admin UI, binaires de test compilés sans rien exécuter) tournent pendant l'installation ;
  - FreeRDP contre FreeRDP ne tourne plus que dans le job 32 bpp, une fois par exécution au lieu de cinq.
- **Attendu, pas encore mesuré** : 3 à 5 min de moins par job de la matrice. Les jobs de la PR le diront.
- **Renversable** : le choix du job 32 bpp pour FreeRDP.

## 6 décembre 2026 — transferts de fichiers dans le portail (ADR-0170, accepté)

- **Fait** : le panneau du ticket SSH du portail donne les commandes `sftp`, `scp` et `rsync`, sur l'hôte et le port du ticket, et dit ce qui est gardé d'un transfert. Sous un écran RDP ou VNC, une ligne dit qu'il n'y a pas de transfert. Aucun contrat nouveau.
- **Vérifié** : 199 tests Vitest du portail ; quatre contre-épreuves détectées ; construction et `tsc` propres.
- **Constaté** : un premier passage de la suite a vu un test échouer, juste après les contre-épreuves, puis trois passages verts de suite. Le test en cause n'a pas été identifié : instabilité possible, à surveiller.
- **Écart** : `rsync` figure dans le panneau, alors que la décision § 6 d'ADR-0170 l'écartait. ADR-0082 a été livré le même jour.
- **Reste** : l'incrément 3, un vrai `sftp` avec un ticket obtenu comme le portail l'obtient.

## 6 décembre 2026 — ADR-0170, incrément 3 : les commandes du portail marchent telles qu'écrites

- **Fait** : `portal_transfer_browser_test.go`. Dans le portail construit, dans Chrome, le test clique sur « Se connecter » et lance chaque commande du panneau telle qu'elle est écrite, avec le ticket affiché : `sftp`, `scp` dans les deux sens, `rsync`. Il passe par le vrai proxy SSH jusqu'à une cible réelle.
- **Vérifié** : vert en local en 11,5 s. Les fichiers arrivent intacts, un ticket servi n'ouvre pas de seconde connexion, et l'auditeur relit chaque transfert sans aucun contenu.
- **Contre-épreuve** : `scp -p` au lieu de `scp -P` dans le portail fait échouer le test.
- **Conditions** : en CI, le job PostgreSQL. Le test se saute sans portail construit, sans Chrome, ou sans `sftp`, `scp` ou `rsync`. Ports 19591 à 19599.

## 6 décembre 2026 — CI Windows : éléments immuables en cache, constructions répétées retirées (ADR-0171, accepté)

- **Mesuré** sur un job réussi de #406 (2022, 16 bpp) :
  - `go install buf` prend 3 min 15 s à chaque job, mais derrière l'installation de Windows ;
  - chaque étape navigateur relance `make build ui-build`, soit environ 20 s × 4 étapes, sur le chemin critique ;
  - « What Windows logged » attend toujours 45 s.
- **Fait** :
  - l'ISO 2022 est en cache, vérifiée par son SHA-256 épinglé à l'entrée comme à la sortie (le travail de #404 repris). ADR-0171 passe de `Rejeté` à `Accepté` sur demande du propriétaire, mesure à l'appui ;
  - `buf` et les deux greffons protoc sont en cache, sous leurs versions épinglées ;
  - les étapes navigateur et l'étape d'enregistrement réutilisent ce que l'étape « Build while Windows installs » a construit ;
  - « What Windows logged » attend la première copie de Windows qui suit le début de l'étape, 45 s au plus.
- **Vérifié** : les cinq tests de `iso.sh` repassent ; le YAML se charge.
- **Non mesuré** : le gain de l'ISO en cache (petit, peut-être nul). Il faut une exécution manuelle qui écrit le cache, puis une qui le lit.
- **Renversable** : la clé des outils Protobuf (version de Go et versions épinglées), l'attente de la copie de Windows.

## 6 décembre 2026 — Redimensionnement RDP instable : le diagnostic d'abord

- **Constat** : dans les trois échecs de `TestRDPWindows_Resize`, Windows a envoyé les capacités du canal d'affichage, puis chaque disposition a trouvé le canal fermé (0 ou 1 envoyée, 27 à 35 retenues).
- **Hypothèse, non prouvée** : Windows ouvre le nouveau `DisplayControl` avant de fermer l'ancien ; `pkg/rdp` refuse le second canal du même nom (ADR-0095 §3), et il ne reste aucun canal ouvert. Les journaux RDP que Windows exporte ne le disent pas : 400 événements ne couvrent qu'environ 3 min, loin de l'échec.
- **Fait** : à la fermeture d'une session qui peut redimensionner, le proxy écrit combien de fois le canal d'affichage s'est ouvert, ses capacités, les dispositions envoyées et retenues, et les canaux refusés (`displaySummary`). `TestRDPWindows_Resize` donne le même résumé à l'échec.
- **Vérifié** : un test unitaire ; `go vet` et les tests du moteur sont verts.
- **Suite** : au prochain échec, lire ce résumé. Un `DisplayControl` refusé confirme l'hypothèse, et la correction viendra avec un amendement d'ADR-0095 §3.
- **Premier résumé lu** (CI de cette PR, job 146119477109) : `TestScreenFlow_RDPResizeInAHeadlessBrowser` échoue avec un canal ouvert une fois, une disposition envoyée, aucune retenue, aucun `DisplayControl` refusé. Windows a reçu la demande et ne l'a pas appliquée en 60 s : l'hypothèse ne vaut pas pour ce motif. Aucun correctif n'est tenté sans mesure de plus.

## 6 décembre 2026 — CI Windows : prototype de l'image de base clonée (ADR-0173, proposé)

- **Fait** :
  - la cible Windows a deux modes de plus, `base` et `clone` (`prepare.sh`, `WINDOWS_IMAGE`). La base s'installe sans certificat, avec un mot de passe tiré puis jeté ; elle efface les fichiers de réponse et laisse une tâche de démarrage (`run-setup.ps1`). Au démarrage d'un clone, cette tâche prend sur le partage le certificat RDP, son mot de passe et celui de l'utilisateur, tirés pour cette seule exécution, les retire du partage et les pose ;
  - `image.sh` empaquette le stockage (disque creux et état de dockur, sans l'ISO) en une image `FROM scratch`, et le déroule ; il refuse une référence non épinglée par empreinte ;
  - le dépôt privé `openbastion/iso-windows` construit et pousse l'image (`build.yml`). Un nouveau job `clone` du workflow Windows la tire par l'empreinte de `base-image.ref` et lance `make test-rdp-windows` sur le clone.
- **Mesuré** (exécution 47658758576) : la construction prend 15 min, dont 8 min 20 s d'installation, 1 min 20 s d'empaquetage et 3 min 40 s de push. L'image fait 4,1 Go compressés, en trois parties.
- **Vérifié** : deux tests de `image.sh` (disque restitué entier et creux, sans l'ISO ni `tmp/` ; référence non épinglée refusée) ; la mutation de `--sparse` à l'empaquetage est détectée.
- **Mesuré** (job `clone` 146140981416 et job de la matrice 146140982384, même commit, 2022 16 bpp) :
  - la cible est prête 4 min 50 s après le début du job, contre 8 min 40 s quand Windows s'installe : 3 min 50 s de moins ;
  - l'image est tirée et déroulée en 96 s (8,8 Go) ;
  - `make test-rdp-windows` est vert sur le clone.
  - Le clone présente d'abord le certificat de l'image, refusé, puis celui de l'exécution.
  - Le paquet n'était lisible qu'après l'ajout d'`openbastion/openbastion` sous « Manage Actions access » ; sous « Codespaces access », ghcr répond « manifest unknown ».
- **Renversable** : la taille des parties (1,9 Go), le niveau de zstd (6), le job `clone` séparé de la matrice.

## 6 décembre 2026 — CI Windows : le clone étendu à la matrice (ADR-0173, accepté)

- **Décidé** : ADR-0173 passe en `Accepté`, sur le go du propriétaire du 6 décembre 2026, après la mesure du prototype (#412).
- **Fait** :
  - dans la matrice, les cibles sans session et au clavier en-US clonent l'image de leur version si `base-image.ref` en épingle une (une ligne par version) : 2022 en 16 et 32 bpp, et 2019. Le job `clone` séparé du prototype disparaît ;
  - la session console et le clavier fr-FR restent installés, comme Kerberos et l'hôte RDS ;
  - `run-setup.ps1` pose les 32 bpp au démarrage du clone ;
  - `prepare.sh` accepte 2019 et 32 bpp pour le clone, et refuse le reste ;
  - le job échoue si le clone laisse un secret sur le partage ;
  - `openbastion/iso-windows` construit une image par version, 2022 et 2019 chaque semaine, et mesure l'empreinte de l'ISO téléchargée.
- **Vérifié** : trois tests de `prepare.sh` et un test de `base-image.ref` ; les neuf contre-épreuves sont détectées (base qui garde le certificat, clone qui le laisse dans `oem/`, profondeur absente, mot de passe fixe, console clonée, mot de passe dans `oem/`, version inconnue, référence par étiquette, version épinglée deux fois).
- **Non vérifié** : l'intérieur du disque n'est pas analysé ; le mot de passe aléatoire de la construction peut y subsister dans des blocs libérés, sans usage puisque chaque clone pose le sien.
- **Mesuré dans la matrice** (exécution 47674094446, comparée aux jobs installés de 47661246535 ; une mesure par cible). Le test trouve la cible prête :
  - 2022 en 16 bpp : 99 s plus tôt ;
  - 2019 : 123 s plus tôt ;
  - 2022 en 32 bpp : 117 s plus tard, avec un nettoyage du disque de 134 s contre 78 s ailleurs.
  - Le gain est plus petit que celui du prototype (3 min 50 s), qui ne construisait rien. Un clone démarre en 1 min environ, mais le téléchargement (110 à 120 s), puis la construction du code (140 à 230 s), passaient avant le test : la construction est devenue le chemin critique.
  - Corrigé : le clone est désormais tiré, déroulé et démarré en arrière-plan pendant la construction. Le nouveau gain reste à mesurer.
- **Mesuré après correction** (exécution 47680445239) : le job n'attend plus le clone après la construction (0 s partout). Du début du job au premier test RDP réussi :
  - 2022 en 16 bpp : 5 min 42 s, contre 8 min 40 s installée ;
  - 2022 en 32 bpp : 6 min 24 s, contre 8 min 32 s ;
  - 2019 : 5 min 06 s, contre 10 min 39 s.
  - Les jobs console et fr-FR, toujours installés, mettent 7 min 00 s et 7 min 16 s dans la même exécution.
- **L'isolation qui échouait sur les clones en 16 bpp** (4 jobs sur 7) : la cause est une course entre connexions successives du banc. Les journaux de Windows montrent la session remplacée (code 5) quand `Reactivation` se connecte 70 ms après la fermeture d'une autre connexion. Chaque connexion d'isolation attend désormais 5 s après la précédente (`windowsSettle`) ; un test et sa contre-épreuve vérifient l'attente. Ni le clone ni `pkg/rdp` ne sont en cause.
- **Renversable** : le critère « sans session, en-US » ; la reconstruction hebdomadaire des deux versions.

## 6 décembre 2026 — `pkg/rdp` dit comment une lecture a échoué

- **Constat** : pendant le diagnostic d'ADR-0173, un « malformed or unsupported MCS/GCC connection exchange » nu masquait une connexion que Windows avait remplacée. `readRDPServerUpdatePacket`, qui lit le flux d'images, rendait toute erreur de lecture sans rien en dire. `readTPKTPacket` gardait l'erreur, mais avec son texte brut : adresses et ports de la cible. Les étapes de la séquence (capacités, licences, canaux, finalisation, réactivation) jetaient l'erreur.
- **Fait** : une lecture qui échoue reste `ErrMCSConnection`, et dit comment par un nom d'un vocabulaire fixe : connexion fermée par la cible, coupure au milieu d'un paquet, réinitialisation, délai dépassé, fermeture de ce côté, annulation, alerte TLS, ou « the read failed ». L'erreur d'origine reste joignable par `errors.Is`, mais son texte n'est jamais imprimé. Chaque étape dit ce qu'elle lisait. Un refus (en-tête ou longueur) garde ses propres mots. Le moteur ne change pas : l'opérateur voit toujours `target_unreachable`, et le détail ne va qu'aux journaux.
- **Vérifié** : quatre tests (`TestRDPReadFailure_*`). Les six contre-épreuves sont détectées : texte brut imprimé, premier octet nu, erreur d'origine perdue, refus renommé, ancien format de `readTPKTPacket`, délai non nommé. Les suites de `pkg/rdp` et du proxy passent ; les 33 modules compilent et passent vet.
- **Renversable** : les mots du vocabulaire.
- **Constaté sur la CI de cette PR** : le flux d'images coupé dit maintenant « the read timed out ». Sur le clone 2022 en 32 bpp, `TestRDPWindowsIsolation_Reconnect` a échoué deux fois de suite : Windows y envoie des ordres de dessin Fast-Path (code 0), que le lecteur propre au test refusait, car il n'accepte que les bitmaps. Ce lecteur sert à relever les notifications d'ouverture de session ; il compte désormais ce qu'il ne dessine pas, comme il le faisait déjà pour les PDU slow-path inconnues, et un paquet malformé reste refusé (un test et sa contre-épreuve).

- **Tentative 2 de la CI de cette PR (exécution 47701428927)** :
  - Sur le clone 2022 en 16 bpp, `TestRDPWindowsIsolation_Reconnect` a échoué : la seconde connexion reçoit sa notification d'ouverture de session et un écran, puis le flux se termine par un « EOF » brut. Ce texte venait du lecteur propre aux tests d'isolation (`readSlowOrFastPathPacket`), qui rendait l'erreur sans la nommer. Il la nomme désormais avec le même vocabulaire que le codec, et un délai dépassé reste lu comme un silence par ses appelants. Test : `TestRDPWindowsIsolation_TheReaderSaysHowAReadEnded`. La contre-épreuve (retour brut sur la première lecture) est détectée. La cause de la fermeture n'est pas établie.
  - Sur le clone 2019, la cible présente le certificat épinglé dès 21:36, mais `rdp-ready.txt` n'arrive jamais en 67 min ; le job est annulé à 22:42. La boucle d'export copie bien vers le partage (dernière copie à 5 s), donc `run-setup.ps1` s'est arrêté entre la pose du certificat et l'écriture de `rdp-ready.txt` : au redémarrage de TermService, ou sur une erreur, qui l'arrête puisque `$ErrorActionPreference` vaut `Stop`. Son journal (`C:\OEM\run-setup.log`) n'est pas exporté : la cause reste inconnue. Le premier relevé montre aussi l'horloge de Windows en avance d'environ 8 h (« last copy -7h59m »), corrigée ensuite. L'attente ne s'arrête pas d'elle-même, parce que le pouls de la machine bouge toujours. Le 32 bpp a de nouveau manqué l'enregistrement scellé en 30 s.

## 6 décembre 2026 — rsync : révocation en plein transfert et reprise (ADR-0082)

- **Vérifié** sur un vrai sshd OpenSSH, Debian (rsync 3.5.0) et Alpine (rsync 3.5.2) :
  - un envoi de 24 Mio ralenti, coupé par la terminaison de la session, s'arrête 6 à 13 ms après ;
  - la cible garde environ 3 Mio (`--partial`) ;
  - une nouvelle session reprend en envoyant 22,0 Mo au lieu de 25,2 ; le SHA-256 est le bon.
- **Défaut corrigé** : la fin d'un transfert coupé n'était pas enregistrée (contexte de session annulé). Elle l'est maintenant : `cut by the end of the session`, avec la durée et les octets du flux. Test rouge d'abord.
- **Reste** : les très gros fichiers ; une limite de débit propre au proxy.

## 7 décembre 2026 — rsync : très gros fichiers, mémoire du proxy (ADR-0082)

- **Vérifié** sur un vrai sshd OpenSSH (Debian, rsync 3.5.0) :
  - 2 Gio incompressibles envoyés en 37,7 s (57 Mo/s) puis récupérés en 40,1 s (54 Mo/s), en local (WSL) ; SHA-256 juste des deux côtés ;
  - la mémoire résidente maximale du proxy passe de 16 à 22 Mio ; la croissance est de 6 Mio pour 256 Mio comme pour 2 Gio.
- **Contre-épreuve** : une limite abaissée à 1 Mio fait échouer le test.
- **Coût en CI** : environ 110 s de plus et 6 Gio de disque, dans le workflow d'intégration. `RSYNC_LARGE_BYTES` règle la taille.
- **Reste** pour ADR-0082 : une limite de débit propre au proxy, qui serait une décision nouvelle.

## 7 décembre 2026 — débit d'une session SSH borné par le proxy (ADR-0172, accepté)

- **Fait** : `SSH_SESSION_MAX_BYTES_PER_SECOND`. Un seau à jetons par sens, pour tous les modes, enregistré avant tout relais. Une valeur invalide arrête le proxy. Absente, rien ne change.
- **Vérifié** sur OpenSSH réel, à 2 Mio/s :
  - 16 Mio en 7,29 s et 7,27 s (minimum 7 s) ;
  - une révocation coupe en 6 à 7 ms ;
  - un shell répond en 166 ms.
  - Unitaires et mutations : 8 sur 9, le survivant dégénéré.
  - Contre-épreuve : sans le limiteur, 1,07 s et 0,31 s, le test échoue.
- **Constaté** : en mode shell, le proxy ne transmet pas le statut de sortie de la cible (`ssh` finit en 255, avec ou sans limite). Défaut à part, noté au backlog.

## 7 décembre 2026 — le clone Windows dit où il s'arrête, et son attente est bornée (ADR-0173)

- **Constat** (#414, exécution 47701428927) : le clone 2019 a présenté le certificat épinglé dès 21:36, puis n'a jamais écrit `rdp-ready.txt`. Le pouls de la machine bougeait toujours, si bien que l'attente ne s'arrêtait pas d'elle-même : le job a tourné 67 min avant d'être annulé. Le journal de `run-setup.ps1` restait dans `C:\OEM` : personne ne pouvait le lire.
- **Fait** :
  - `run-setup.ps1` écrit son journal dans `rdp-events`, que la boucle d'export copie vers le partage, et que la CI garde quand un job échoue. Il y note chaque étape, l'état du service après son redémarrage, et l'erreur qui l'arrête (`trap`).
  - `prepare.sh` écrit `RDP_WINDOWS_CLONE=1` pour un clone. Un clone qui présente le certificat sans être prêt arrête l'attente au bout de 10 min (`readyWatch`, `RDP_WINDOWS_READY_GRACE`), compté depuis la première présentation. Une installation complète n'est pas bornée ainsi.
  - Les deux images de base sont reconstruites depuis ce changement, et leurs empreintes épinglées dans `base-image.ref`.
- **Vérifié** : `TestReadyWatch_*` (deux tests) et `TestWindowsPrepare_*`. Trois contre-épreuves sont détectées : un compte qui repart à zéro quand le certificat disparaît, une borne appliquée aussi à une installation, et `RDP_WINDOWS_CLONE` écrit pour une base.
- **Pas fait** : la cause de l'arrêt du clone 2019 reste inconnue ; le prochain échec la dira.
- **Renversable** : le délai de 10 min.

## 7 décembre 2026 — la CI ne rejoue pas la vérification pour la documentation seule (ADR-0174)

- **Demande du propriétaire** : ne pas faire tourner la CI pour `docs/`, `.agents/` et `NOTES_SANDBOX.md`.
- **Fait** :
  - un job `Changes` classe le diff (`ci-scope.sh`) ; tout ce qui ne s'établit pas vaut changement de code ;
  - les sept workflows requis ne tournent que pour du code ;
  - un job `Documentation` garde `make license-check`, le seul contrôle qui lit ces fichiers ;
  - la porte `Required checks` exige, pour la documentation seule, que les sept soient ignorés et `Documentation` réussi.
- **Vérifié** : 29 cas de classement sur un vrai dépôt git, la porte dans ses deux voies contre chaque résultat, mutations 13 sur 15 (les deux survivantes sont des refus redondants).
- **Décidé à ma place, renversable** : `make license-check` reste lancé pour la documentation seule (il lit `docs/api/rest/openapi.yaml` et `.agents/`) ; `README.md` et les autres Markdown hors de ces trois emplacements font toujours tourner toute la CI.

## 7 décembre 2026 — le statut de sortie d'un shell revient au client

- **Défaut corrigé** (constaté pendant ADR-0172) : en mode shell, le proxy ne rendait pas au client le statut de sortie de la cible, donc `ssh` finissait toujours en 255.
- **Fait** : à la fin de la sortie de la cible, le proxy attend son statut, 2 s au plus, et le rend au client (`exit-status`), comme sshd.
  - Une cible qui ferme sans statut n'en donne pas, et le proxy n'en invente pas.
  - Une session coupée n'en donne pas non plus : la coupure ferme la connexion vers la cible, et l'attente s'arrête aussi sur le contexte.
  - Une cible tuée par un signal donne 128 + n, comme `golang.org/x/crypto/ssh` le calcule.
- **Vérifié** :
  - unitaires, test rouge d'abord : statuts 0, 1, 7 et 255 rendus ; aucun statut inventé ; coupure pendant l'attente, terminée en 0,21 s ; attente bornée à 2 s ;
  - sur OpenSSH réel (`TestRsyncInterop_TheProxyBoundsEachSessionsRate`) : `exit 0` et `exit 7` font finir `ssh` en 0 et en 7 ;
  - contre-épreuve : sans le correctif, `ssh` finit en 255 et le test échoue ;
  - mutations : 4 sur 5 tuées. La survivante retire la garde sur le contexte, que la fermeture de la connexion couvre déjà.

## 7 décembre 2026 — ADR-0168 accepté ; contrats serveur des sept éléments de connexion (ADR-0175 à ADR-0181, proposés)

- **Demande** : « Accepté ADR-0168. Tu dois reprendre ces éléments avec contrat serveur » : passkey sans mot de passe, codes de récupération, « faire confiance à cet appareil », notification push, détection SSO par domaine, nom d'appareil, verrouillage côté client.
- **Fait** (conception seule, aucun code) :
  - ADR-0168 passe en `Accepté`.
  - Sept ADR `Proposé`, un par élément, avec leur contrat dans `docs/api/rest/openapi.yaml` (routes marquées « Planifié ») et leurs tables (migrations 012 à 015 prévues).
  - `known-limitations.md` (passkeys) et le backlog (section 2.1) renvoient à ces ADR.
- **Choix faits à la place du propriétaire, renversables** :
  - chaque élément est désactivé par défaut ;
  - rien ne passe un rôle strict autrement que par WebAuthn (ADR-0065) : codes de récupération, appareil de confiance et approbation sont refusés à ces rôles ; la passkey vérifiée par l'utilisateur les satisfait ;
  - l'enrôlement d'une passkey garde le code d'administrateur (ADR-0062, ADR-0066) ;
  - la notification reste dans l'application (interrogation toutes les 10 s), sans Web Push ni service externe ;
  - la détection par domaine n'impose rien et ne cherche aucun compte ;
  - le verrou porte sur l'identifiant saisi, qu'un compte existe ou non ; passkey et appareil de confiance le passent.
- **Vérifié** : le contrat se lit en YAML (66 chemins), `make license-check` passe. Aucun test : il n'y a pas de code.
- **Reste** : le go du propriétaire sur chaque ADR, puis un lot de mise en œuvre par ADR (ordre proposé dans le backlog).

## 7 décembre 2026 — ADR-0175 à ADR-0181 acceptés

- **Décision du propriétaire** : « Ces ADR, acceptés », après l'explication sur les passkeys synchronisées. ADR-0175 à ADR-0181 passent en `Accepté`, dans les deux index, et les descriptions « Planifié » d'`openapi.yaml` disent `Accepté`.
- **Tel qu'accepté** : les passkeys synchronisées sont admises (ADR-0176), avec leurs drapeaux `BE`/`BS` gardés et montrés. Les refuser aux rôles stricts, ou exiger une attestation et une liste de modèles, reste possible par un ADR de plus.
- **Reste** : la mise en œuvre, un lot par ADR, dans l'ordre du backlog (0175, 0181, 0180, 0177, 0176, 0178, 0179).

## 7 décembre 2026 — ADR-0175 mis en œuvre : chaque clé porte un nom, son titulaire la renomme

- **Livré** : colonne `name` (migration `012_device_names.sql`) ; le nom donné à `POST /auth/mfa/webauthn/enroll/confirm` (`deviceName`, facultatif) ; `GET /auth/me/devices` et `PATCH /auth/me/devices/{id}` par la Gateway, routes internes réservées à son certificat ; `auth.device_renamed` écrit à l'audit avant le renommage ; champ « Nom de la clé (facultatif) » dans l'assistant de `@openbastion/auth-ui` (Admin UI et portail) ; liste et renommage dans `Profil` du portail ; nom cité dans `openbastion-cli mfa keys`.
- **Choix renversables** : l'identifiant public d'une clé est une empreinte (`k_` + 16 octets de SHA-256 en base64url), pas l'identifiant WebAuthn ; le renommage n'est que dans le portail (l'Admin UI n'a pas de page personnelle) ; `Zl` et `Zp` sont refusés en plus de `Cc` et `Cf` ; un retour à la ligne en fin de nom est retiré comme un espace.
- **Écart avec l'ADR** : le budget de requêtes de `/auth/me/devices` est celui de l'adresse, comme pour toute route `requireAuth` ; l'ADR disait « de l'utilisateur ». Écrit dans l'ADR.
- **Preuves** : Authentication (application, interfaces, dépôts mémoire et PostgreSQL réel), Gateway (lecture stricte : 15 réponses hors contrat donnent `503`), Vitest (Admin UI 421, portail 216), `test/integration` `TestWebAuthnFlow` sur processus réels. Cinq contre-épreuves, chacune attrapée.
- **Non testé** : l'affichage de la CLI (sa commande exige le mTLS ; le format n'a pas de test unitaire).
- **Suite** : ADR-0181 (verrou d'identifiant tenu par le serveur).

## 7 décembre 2026 — ADR-0181 mis en œuvre : le serveur verrouille un identifiant après trop d'échecs

- **Livré** :
  - table `login_failures` (migration `013_login_failures.sql`), en mémoire et en PostgreSQL ;
  - verrou par identifiant saisi, qu'un compte existe ou non, gardé en HMAC sous une clé dérivée de `TOKEN_SIGNING_KEY_HEX` ;
  - un mot de passe faux (local ou d'annuaire) et un second facteur faux comptent un échec ; au seuil, tout est refusé (`429`, `Retry-After`, `{"error":"locked"}`), même un bon mot de passe, même un défi obtenu avant le verrou ; l'annuaire n'est plus interrogé ;
  - remise à zéro à la connexion réussie ; `auth.identifier_locked` écrit au début d'un verrou ;
  - `openbastion-cli auth unlock` (route `POST /auth/v1/lockout/clear`, `admin-cli`, écrite à l'audit avant) ;
  - `LOGIN_LOCKOUT_THRESHOLD` (défaut 10, `0` désactive), `LOGIN_LOCKOUT_WINDOW` et `LOGIN_LOCKOUT_DURATION` (défaut 15 min chacune), bornés ; refus de démarrer hors bornes.
- **Actif par défaut.** Les tests `TestClientAddress_*` éprouvent le budget par adresse en échouant sur un même identifiant : leur Authentication Service désactive le verrou (`LOGIN_LOCKOUT_THRESHOLD=0`), qui a ses propres tests.
- **Choix renversables** :
  - la clé dérivée de la clé de signature, plutôt qu'un secret de plus ;
  - la migration 013 au lieu de 015 ;
  - le compte remis à zéro au début d'un verrou ;
  - le code d'enrôlement faux qui compte ;
  - les fenêtres de 1 min à 24 h.
- **Écarts avec l'ADR**, écrits dans sa section « Mise en œuvre » : la passkey et l'appareil de confiance ne passent pas encore le verrou (ADR-0176 et 0178 non livrés) ; un identifiant sans compte est nommé en clair dans l'audit de son verrou, comme dans `auth.login_refused`.
- **Preuves** :
  - Authentication : application, dépôts en mémoire et en PostgreSQL réel (deux réplicas au seuil posent un seul verrou), interfaces HTTP ;
  - CLI ;
  - `test/integration` `TestLoginLockout` sur processus réels, à travers la Gateway ;
  - toute la suite d'intégration sans base.

  Onze contre-épreuves, chacune attrapée.
- **Instabilités vues en local, sans lien avec le lot** :
  - `TestPostgresFlow_TheOperatorIsToldWhyASessionCannotStart…/the_Vault_down_at_connect` répond `create: 503` 2 fois sur 4 sur `main` aussi : la session est créée juste après le redémarrage d'Authorization ;
  - `TestBreakGlass_AnEmergencyAccessWithoutARecorder…` a manqué un événement une fois, puis est passé seul ;
  - l'échec OIDC « refuse de démarrer » est l'artefact WSL connu.
- **Suite** : ADR-0180 (détection SSO par domaine).

## 7 décembre 2026 — ADR-0180 mis en œuvre : un domaine déclaré oriente l'identifiant vers son fournisseur OIDC

- **Livré** :
  - domaines par fournisseur : `OIDC_DOMAINS` (variables) et `"domains"` (entrée `oidc` de `IDENTITY_PROVIDERS_FILE`) ; minuscules ASCII, Punycode, deux étiquettes au moins, sans joker, 32 au plus par fournisseur, aucun en double ; sinon refus de démarrer ;
  - `POST /auth/discover` par la Gateway (budget de requêtes par adresse, corps reconstruit, réponse relue strictement) vers `POST /auth/v1/discover` (certificat `api-gateway` seul) : `{"method":"oidc","provider":"<id>"}` ou `{"method":"password"}`, sans lecture de base, sans journal ni audit ;
  - `loginHint` sur `/auth/oidc/start`, transmis comme `login_hint` (256 octets au plus, sans caractère de contrôle) ;
  - `AuthFlow` prend `discover` ; l'Admin UI et le portail l'appellent quand ils listent un fournisseur.
- **Choix renversables** :
  - la requête prend `application` : un fournisseur sans URL de retour pour le portail n'y est pas proposé ;
  - l'OIDC n'est pas imposé au domaine (point 5 de l'ADR, décision laissée au propriétaire) ; mais la page part chez le fournisseur dès la réponse `oidc` : un compte local nommé comme une adresse d'un domaine déclaré ne se connecte plus par mot de passe **depuis la page** (l'API l'accepte toujours) ;
  - une orientation qui échoue (`503`, réseau) mène au mot de passe ;
  - la page ne demande rien sans fournisseur listé.
- **Preuves** :
  - Authentication : application (correspondance exacte, pas de sous-domaine, signe kelvin, application, bornes), interfaces HTTP, fichier des fournisseurs ;
  - Gateway : corps reconstruit, `400` avant le service, réponse hors contrat `503`, budget de requêtes et non de connexion, `loginHint` borné ;
  - Vitest : Admin UI 424, portail 218 ;
  - `test/integration` `TestSSODiscovery` sur processus réels : refus de démarrer, orientation identique avec ou sans compte, connexion par mot de passe toujours ouverte, `login_hint` dans l'URL du fournisseur, l'identifiant tapé absent des deux journaux.

  Dix-huit contre-épreuves (seize Go, deux `AuthFlow`), chacune attrapée. Une première version du cas « signe kelvin » ne testait rien : corrigée, puis éprouvée par la mutation `strings.ToLower`.
- **Suite** : ADR-0177 (codes de récupération).

## 7 décembre 2026 — ADR-0177 mis en œuvre : des codes de récupération à usage unique, jamais pour un rôle strict

- **Livré** :
  - `MFA_RECOVERY_CODES` (`on`, `off` ou vide ; désactivé par défaut) ; `on` sans second facteur, ou une autre valeur, arrête l'Authentication Service ;
  - dix codes de 80 bits, rendus une fois en quatre groupes de quatre caractères base32 de Crockford, gardés en HMAC-SHA256 lié au compte (clé HKDF de `MFA_SECRET_KEY_HEX`), table `mfa_recovery_codes` (migration `014`) ;
  - génération par le titulaire, dans le portail : `POST /auth/me/recovery-codes/start` puis `POST /auth/me/recovery-codes` sur preuve fraîche du facteur détenu (TOTP ou clé), audit avant de rendre ;
  - à la connexion : le défi annonce `recovery` à côté d'un facteur détenu quand il reste un code ; `POST /auth/mfa/recovery/verify` ; « Utiliser un code de récupération » dans l'écran partagé du second facteur (Admin UI et portail) ;
  - `recoveryCodes` (nombre restant, date) dans `GET /auth/me/devices` ; `mfa reset` efface les codes, fonction active ou non.
- **Choix renversables** :
  - `recovery` n'est jamais annoncé dans un enrôlement ni sans code restant ;
  - la preuve de génération porte sur les facteurs détenus ; une preuve fausse compte au verrou d'ADR-0181 dans un espace `recovery-proof` par compte (qui expire, `auth unlock` ne le lève pas) ;
  - la Gateway traduit le `401` amont des routes de génération en `403`, pour que le portail ne le prenne pas pour une session expirée ;
  - le code est consommé avant l'audit de la connexion (perdu si l'audit refuse) ;
  - génération dans le portail seulement ; le profil lit `/auth/me/devices` deux fois (clés et codes).
- **Écarts avec l'ADR**, écrits dans sa section « Mise en œuvre ».
- **Preuves** :
  - Authentication : application, dépôts en mémoire et en PostgreSQL réel (douze consommations simultanées d'un même code : une seule réussit), interfaces HTTP, règles d'appelant ;
  - Gateway : corps reconstruits, réponses hors contrat `503`, budget de connexion, `401` → `403` ;
  - Vitest : Admin UI 430, portail 231 ;
  - `test/integration` `TestRecoveryCodes` sur processus réels : refus de démarrer, génération à travers la Gateway (jeton seul refusé, preuve fausse `403`), connexion par un code tapé en minuscules avec espaces, rejeu refusé, audit, remise à zéro, aucun code dans les journaux.

  Vingt-six contre-épreuves : quatre ont d'abord survécu (empreinte non liée au compte, défi d'un autre compte compté, `O` lu comme `0`, rôle devenu strict pendant la preuve), attrapées après ajout de tests ; une est équivalente (sans le contrôle du code TOTP, le pas 0 d'un code faux est toujours refusé par le compare-échange).
- **Instabilités vues en local, sans lien avec le lot** : sous une charge de 15 sur 6 cœurs, la suite Vitest de l'Admin UI dépasse le délai de 5 s sur un test différent à chaque passage (routage, sessions, écran) ; chacun passe seul.
- **Suite** : ADR-0176 (passkey sans mot de passe).

## 7 décembre 2026 — ADR-0182 mis en œuvre : un worktree et une microVM sbx par agent, `make help` exhaustif

- **Livré** (étapes 7 à 9 de la procédure sbx du propriétaire, corrigées) :
  - kits sbx `kits/openbastion-backend/` et `kits/openbastion-frontend/`, au format v3 réel (la procédure en avait un autre, refusé par `sbx`) ; Go, buf et les greffons protoc, ou Node, aux versions de la CI ; liste réseau fermée ; périmètre d'écriture dans `CLAUDE_ALLOWED_PATHS` ;
  - `.claude/hooks/check-scope.sh` et `.claude/settings.json`, désormais suivis par git ; le hook ne fait rien sans `CLAUDE_ALLOWED_PATHS` ;
  - `tools/sbx/sbx-env.sh` et `tools/sbx/sbx.mk` : `make up-backend|up-frontend BRANCH=…`, `clean-*`, `ssh-*`, `sbx-list`, `sbx-status`, `sbx-logs`, `sbx-names`, `sbx-check-tools` ;
  - `make help` (et `make` seul) liste les 53 cibles ; `make help-check` refuse une cible sans description ou hors `.PHONY` ; `run-workflow-service` ajoutée à `.PHONY` ;
  - `make agent-tooling-test` dans le job `Changes` de la CI.
- **Défauts de la procédure corrigés** :
  - le hook laissait passer : le motif `\t|\r` lisait les lettres t et r comme séparateurs, un heredoc le faisait sortir en 1 (Claude Code ne bloque que sur 2), `python3 -`, `bash -s`, `git clean -fd`, `git reset --hard` passaient ;
  - trouvés en l'intégrant : `printf | grep -q` sous `pipefail` (SIGPIPE, shellcheck SC2337), une entrée vide laissée passer, et un lexer quadratique (54 s pour 40 Kio) qui ferait dépasser le délai du hook, donc laisser passer l'appel ;
  - la charge de travail `claude` n'a ni Go ni Node ; `GOPROXY=direct` (Makefile) demande les domaines des modules dans la liste réseau ;
  - une même `BRANCH` pour les deux rôles, `sbx ls -a` et `sbx ports` inexistants, `SHELL` global.
- **Choix renversables** :
  - une commande de plus de 16 Kio hors heredoc est refusée par le hook ;
  - `make` seul affiche l'aide au lieu de la version ;
  - les worktrees plutôt que `sbx run --clone` ;
  - un script bash testé plutôt que des `define` de make ;
  - le compte de la catégorie 15 de l'index des ADR, périmé (8 pour 11), corrigé à 12.
- **Preuves** :
  - banc du hook, 46 cas ; la version de la procédure en échoue 19 ;
  - banc de `sbx-env.sh`, 28 cas, faux `sbx` et vrai dépôt git ;
  - 16 contre-épreuves, chacune attrapée : 10 sur `sbx-env.sh`, 2 sur `help-check`, 2 sur les versions des kits, la borne de 16 Kio, l'entrée sans `tool_name` ;
  - shellcheck propre (avertissements) ;
  - essai réel dans sbx 0.55.0 : `make build` réussi dans la sandbox backend, Vitest de l'Admin UI dans la sandbox frontend (428 sur 430, les deux échecs étant des délais de 5 s sous une charge de 9 sur 6 cœurs).
- **Non testé** : `make test` dans une sandbox ; `ssh-*` et VS Code Remote-SSH ; les cibles `up-*` contre le vrai `sbx` (les sandboxes d'essai ont été créées par `sbx run` directement, avec les mêmes arguments).
- **À faire par le propriétaire** : son `main` local contient des versions non commitées de `.gitignore`, `Makefile`, `.claude/` et `kits/` ; elles entrent en conflit avec la version fusionnée et sont à abandonner avant `git pull`.
- **Suite** : ADR-0176 (passkey sans mot de passe).

## 7 décembre 2026 — ADR-0176 mis en œuvre côté serveur : une passkey, son utilisateur vérifié, connecte sans mot de passe

- **Livré** (serveur, Gateway, CLI ; l'interface suit dans un lot à part) :
  - `WEBAUTHN_PASSKEY_LOGIN` (`on`, `off` ou vide ; désactivé par défaut) ; une autre valeur, ou `on` sans `WEBAUTHN_RP_ID` et `WEBAUTHN_ORIGINS`, arrête l'Authentication Service ;
  - enrôlement par les chemins existants avec `kind: "passkey"` (`/auth/mfa/enroll`, `/auth/mfa/webauthn/keys/add`) : identifiant résidant et vérification de l'utilisateur exigés, UP et UV exigés dans la réponse ;
  - connexion : `POST /auth/passkey/start` puis `POST /auth/passkey/verify`, dans le budget de connexion par adresse ; rôles stricts compris ; compte local, compte d'annuaire relu par le compte de service (`Lookup`, OpenLDAP et AD), compte OIDC refusé ; audit `auth.login_passkey` avant le jeton ;
  - migration `015_passkeys.sql` : `kind` (sous `CHECK`), `backup_eligible`, `backed_up` sur les clés ; table `passkey_challenges` ;
  - `backupEligible` et `backedUp` dans `GET /auth/me/devices` ; genre de chaque clé dans `openbastion-cli mfa keys`.
- **Choix renversables** :
  - plafond de 10 000 connexions par passkey en cours (`503`, `Retry-After: 60` au-delà) ;
  - `kind: "passkey"` alors que la fonction est désactivée : `404` ; genre inconnu : `400` ; les deux avant de toucher au défi ;
  - les deux routes internes refusent un champ inconnu, en plus de la reconstruction par la Gateway ;
  - un compte d'annuaire est désactivé par `userAccountControl` (bit 2 ; illisible = désactivé), `pwdAccountLockedTime` ou `nsAccountLock` ; un annuaire qui n'est plus configuré refuse le compte ;
  - un refus nomme le compte quand l'assertion désignait une clé connue ;
  - le magasin en mémoire refuse, comme la contrainte PostgreSQL, un genre de clé inconnu.
- **Écarts avec l'ADR**, écrits dans sa section « Mise en œuvre ».
- **Preuves** :
  - Authentication : service (`passkey_test.go`, neuf tests), dépôts en mémoire et en PostgreSQL réel (défi pris une fois à huit en parallèle, plafond, expiration, genre et drapeaux), routes HTTP (strictes, `404`, `401` uniforme), filtre LDAP et désactivation ;
  - Gateway : corps reconstruits, budget, refus relayé, genre relayé, drapeaux relus ;
  - `test/integration` sur processus réels avec un authentificateur logiciel (UV, BE, BS) : `TestPasskeyFlow_APasskeySignsInAlone_WhatIsNotOneIsRefused`, contre un vrai OpenLDAP `TestPasskeyFlow_ADirectoryAccount_IsReadAgainFromARealOpenLDAP` (sortie du groupe, entrée supprimée, annuaire arrêté → `503`), contre un vrai Samba AD `TestPasskeyFlow_AnADAccount_IsFoundByItsGUID_AndRefusedOnceDisabled`.

  Vingt contre-épreuves : seize tuées — dont le nom de l'action d'audit et la désactivation lue dans AD, qui ont d'abord survécu et sont attrapés depuis l'ajout d'un test ; quatre équivalentes : chacun des trois contrôles UV est doublé par go-webauthn (la session exige UV), et la comparaison de l'identifiant relu dans `Lookup` est déjà garantie par le filtre de la recherche.
- **Limites** : l'Admin UI et le portail ne proposent pas encore la passkey (ni bouton de connexion, ni choix du genre à l'enrôlement, ni badge « synchronisée ») ; la décision d'exiger ou de refuser les passkeys synchronisées reste au propriétaire.
- **Suite** : l'interface d'ADR-0176 (`@openbastion/auth-ui`, Admin UI, portail).

## 9 décembre 2026 — ADR-0175 à 0185 : état vérifié, tests de 0178 et 0179 complétés

- **Rattrapage du journal** : depuis la dernière entrée, `main` a reçu l'interface d'ADR-0176 (PR openbastion/openbastion#433), ADR-0183 et 0184 (#435), ADR-0185 (#440), ADR-0178 (#441) et ADR-0179 (#442). Les onze ADR 0175 à 0185 sont au statut `Accepté` et livrés ; chaque ADR a maintenant sa section « Mise en œuvre » ou sa trace d'implémentation, le backlog et `openapi.yaml` le disent.
- **Tests ajoutés** (aucun changement de comportement, hors le correctif ci-dessous) :
  - Authentication Service, routes HTTP : `login_approvals_http_test.go` (quatre tests) et `trusted_devices_http_test.go` (trois) ; service : `login_approval_race_test.go` (deux interrogations qui se chevauchent sur une approbation ne donnent qu'un jeton) ;
  - Gateway : `login_approvals_test.go` (cinq tests : application et adresse tirées par la Gateway, budget, `Retry-After`, lecture stricte de la liste, décision confinée au compte du jeton) ;
  - processus réels : `TestTrustedDevice_ASecondFactorSparedOnlyForItsAccount_UntilItsHolderRevokesIt`, `TestLoginApproval_TheOpenSessionApprovesByTypingTheNumber_OnceAndForItsAccountOnly`, `TestLoginApproval_OffTheChallengeOffersNoApproval_AndTheRoutesAre404` (ports 19510–19512 et 19520–19524).
- **Correctif** (Gateway, `login_approvals.go`) : la liste des approbations ne vérifiait que la première valeur JSON de la réponse interne, puis relayait le corps entier ; une seconde valeur (`{"number":"42"}`) serait arrivée telle quelle à la session qui approuve. Toute donnée qui suit est maintenant un `503`. Rouge mesuré avant le correctif.
- **Preuves** : `go test -race ./...` vert pour Authentication (219 tests de premier niveau, sans `TEST_DATABASE_URL`) et Gateway (212) ; `make build vet` vert ; les trois scénarios ci-dessus et les scénarios voisins (codes de récupération, verrou, découverte SSO, passkey sans annuaire, contrats) verts sous `-race`. Onze contre-épreuves, onze tuées. Celle qui retire la prise atomique de l'approbation a d'abord survécu : la suppression du défi la masquait dans tout test séquentiel. Elle est tuée depuis l'ajout du test de chevauchement, qui bloque les deux interrogations aux bons endroits.
- **Écart trouvé** : ADR-0181 §5 dit qu'un mot de passe juste avec un appareil de confiance de ce compte passe le verrou ; le code refuse l'identifiant verrouillé avant tout (`LoginWithTrustedDevice`). Plus strict que l'ADR, pas plus faible. Écrit dans ADR-0178, ADR-0181, `docs/administration/login-lockout.md` et `docs/security/known-limitations.md`.
- **Choix renversables** : désactivée, la liste des approbations répond `503` par la Gateway, et l'interface l'interroge quand même ; c'est documenté dans `openapi.yaml`, sans être changé.
- **Non vérifié dans cette session** (pas de Docker) : les variantes OpenLDAP et Samba de la passkey (ADR-0176) et la prévisualisation Base44 (ADR-0185, test joué par aucun workflow de CI).
- **Suite** : l'appareil de confiance comme sortie du verrou (ADR-0181 §5).

## 10 décembre 2026 — ADR-0181 §5 : l'appareil de confiance passe le verrou d'un identifiant

- **Fusion** : PR openbastion/openbastion#444 fusionnée (`a24c904`) à la demande du propriétaire. La suppression de sa branche distante a été refusée depuis le sandbox (`403` du proxy, par l'API comme par `git push --delete`) ; elle a pourtant disparu ensuite, et le push suivant l'a recréée pour la PR openbastion/openbastion#445.
- **Livré** : pendant un verrou, le bon mot de passe avec un appareil de confiance vivant du compte que l'identifiant nomme (local, ou compte de cet annuaire), hors rôle strict, donne le jeton (`second_factor: trusted_device`, `identifier_locked: true`). Le cookie est retrouvé par son empreinte avant toute vérification (`TrustedDeviceRepository.TrustedDeviceOwner`, mémoire et PostgreSQL, colonne déjà unique : pas de migration). Tout autre cas reçoit la réponse du verrou, la même.
- **Choix renversables** : une connexion par cette sortie ne remet pas le compte des échecs à zéro ; un mauvais mot de passe derrière un appareil vivant du compte compte un échec et s'écrit `auth.login_refused` ; derrière tout autre cookie, rien n'est vérifié ni compté ; pour un annuaire, la liaison au compte se vérifie à l'usage de l'appareil.
- **Preuves** : `lockout_trusted_test.go` (cinq tests ; rouge mesuré sur `origin/main` dans un worktree : le titulaire refusé, l'échec non compté, le compte d'annuaire refusé), `trusted_device_owner_test.go` (mémoire et PostgreSQL 16 réel), sous-test de `TestTrustedDevice_…` à travers la Gateway. Authentication : 225 tests de premier niveau sans base, 236 avec `TEST_DATABASE_URL`, `-race` vert ; `make build vet` et `make test` verts. Huit contre-épreuves, huit tuées ; la neuvième a montré un contrôle redondant avec la liaison au compte de `UseTrustedDevice`, retiré.
- **Non vérifié** : le parcours d'annuaire contre un vrai OpenLDAP ou Samba (Docker absent) ; il est couvert par un annuaire simulé.

## 10 décembre 2026 — ADR-0186 : les refus d'une connexion fédérée sont écrits à l'audit

- **Constat** : un retour OIDC refusé (`state` inventé ou rejoué, code refusé, jeton qui ne vérifie pas, identité sans rôle…) n'écrivait rien à l'audit ; ADR-0169 §6 l'avait laissé « sujet à part ». Rouge mesuré : trois tests de service sur quatre, et `TestPostgresFlow_FederatedLoginWithOIDC_…` sur processus réels (aucun refus dans l'audit).
- **Livré** (ADR-0186, `Accepté` par le propriétaire le 10 décembre 2026) : `auth.login_refused` pour chaque refus d'un retour, au mieux et dans le budget des refus (ADR-0064 §5) ; nom `oidc` avant la tentative, `oidc:<fournisseur>` après, nom du compte pour une identité sans rôle ; `reason` d'une liste fermée de huit ; une application de retour inconnue est écrite `unknown`. Ni code, ni `state`, ni jeton, ni réponse du fournisseur.
- **Choix renversables** : le nom commun `oidc` pour les retours forgés (un seul budget, qu'une rafale peut épuiser) ; une collision de nom à la création du compte reste une erreur, pas un refus écrit ; pas d'adresse client dans le refus.
- **Preuves** : `oidc_refusals_test.go` (quatre tests), sous-tests de `TestPostgresFlow_FederatedLoginWithOIDC_…` (PostgreSQL 16 réel : exactement deux refus sous `oidc` pour un rejeu et une forgerie, un sous `oidc:<sub>`). Quatorze contre-épreuves, quatorze tuées. Authentication `go test -race ./...` vert avec `TEST_DATABASE_URL` ; scénarios OIDC, Entra, découverte SSO, fournisseurs multiples, liaison d'émetteur et audit verts sous `-race`.

## 10 décembre 2026 — ADR-0187 : SeaweedFS n'expose que S3, le Video Recorder n'a de droits que sur son bucket

- **Constat** (binaire officiel SeaweedFS 4.56, options du profil `recording`) : l'identité S3 du Recorder (`Admin`) crée et supprime des buckets (`200`, `204`) ; plus grave, master (9333), volume (8080) et filer (8888) écoutent sur l'adresse réseau du conteneur et leurs API ne demandent aucun identifiant : `DELETE /buckets/openbastion-recordings?recursive=true` sur le filer, depuis une autre adresse, supprime tous les enregistrements (`204`). En Compose, tout service du réseau `internal` le pouvait.
- **Livré** (ADR-0187, `Accepté` par le propriétaire le 10 décembre 2026) : `-ip=127.0.0.1 -ip.bind=127.0.0.1 -s3.ip.bind=0.0.0.0` ; entrée `deploy/docker-compose/seaweedfs-start.sh` qui crée le bucket par `weed shell` sur la boucle locale (existant accepté, deux minutes au plus, `SIGTERM` transmis) ; identité S3 `Read`/`Write`/`List` sur le seul bucket ; `S3_CREATE_BUCKET=false` ; santé = bucket présent. Mêmes changements dans `deploy/base44`.
- **Preuves** : sur le binaire 4.56, la même sonde avant/après (avant : création et suppression permises, ports joignables ; après : `HEAD` 200, création 403, suppression 403, bucket toujours là, six ports refusés, mauvaise clé 403) ; entrée éprouvée (création, redémarrage, `SIGTERM` en 11 s, nom invalide refusé, HOME non inscriptible). Sous-test ajouté à `TestCompose_AVNCSession…`.
- **Non vérifié ici** : la pile Compose elle-même (pas de Docker) ; la CI la joue.
- **Choix renversables** : boucle locale plutôt que `security.toml` (JWT, mTLS gRPC) ; le Recorder garde la suppression d'objets de son bucket (WORM : à décider).

## 10 décembre 2026 — ADR-0188 : le mot de passe superutilisateur PostgreSQL ne quitte plus son conteneur

- **Livré** (ADR-0188, `Accepté` par le propriétaire le 10 décembre 2026) : `deploy/docker-compose/postgres-start.sh` lance l'entrée de l'image, attend le serveur définitif (TCP), puis crée ou met à jour le rôle et la base du Video Recorder par la socket locale ; santé = témoin écrit après cette étape (base détenue par un autre rôle ou erreur : non sain). Le job `video-recorder-db-init` et son script sont retirés ; aucun autre service ne reçoit `PG_SUPERUSER_PASSWORD`.
- **Preuves** : sur PostgreSQL 16 local, avec une émulation de l'entrée de l'image — création, changement de mot de passe au redémarrage (l'ancien refusé), `SIGTERM` sans arrêt anormal, sain sans profil d'enregistrement, base usurpée → non sain, serveur arrêté avant d'être prêt → l'entrée s'arrête. `TestComposeRecordingDatabaseUpgradeOnExistingVolume` vérifie en CI qu'aucun service hormis `postgres` ne reçoit le mot de passe et que la mise à jour crée le rôle.
- **Non vérifié ici** : l'image réelle et la pile Compose (pas de Docker).
- **Choix renversable** : une erreur sur ce rôle rend toute la pile indisponible (plus strict qu'avant).

## 10 décembre 2026 — ADR-0189 : PostgreSQL n'accepte du réseau que TLS, chaque service le vérifie par son nom

- **Constat** : les huit `DATABASE_URL` du Compose portaient `sslmode=disable` (limite d'ADR-0033). Rôles, preuves SCRAM, requêtes et résultats passaient en clair sur le réseau interne, et aucun service ne vérifiait à qui il parlait.
- **Livré** (ADR-0189, `Accepté` par le propriétaire le 10 décembre 2026) :
  - identité `postgres` dans l'autorité interne (`mtls.PostgreSQL`, `pki.StandardServices`), copiée par `pki.sh` dans `/pki/postgres` (uid 999, clé 0600) ;
  - serveur en `ssl=on`, TLS 1.3 minimum ;
  - `deploy/docker-compose/postgres/pg_hba.conf` : socket locale `trust`, `hostssl` en `scram-sha-256`, tout `host` sans TLS rejeté ;
  - services en `sslmode=verify-full&sslrootcert=/pki/ca.pem` ;
  - `postgres-start.sh` envoie `SIGHUP` quand le certificat ou la clé ont changé (contenu, propriétaire, mode), puis sont restés stables pendant un relevé de 60 s ;
  - `postgres` dépend de `pki`.
- **Preuves** :
  - PostgreSQL 16 local avec le certificat d'`openbastion-pki` :
    - `lib/pq` en `verify-full` : TLS 1.3 ;
    - `disable` : refus « no encryption » ;
    - autre autorité : refus ; autre nom : refus ;
    - `pg_isready` : toujours vrai.
  - Renouvellement, mesuré au numéro de série servi :
    - le certificat renouvelé est servi ;
    - une copie tronquée garde l'ancien ;
    - une clé rendue plus tard est rechargée.
  - Contre-épreuves :
    - sans la boucle, l'ancien certificat reste servi ;
    - avec une empreinte du contenu seul (mutant), la clé rendue plus tard n'est jamais rechargée ;
    - sans `postgres` dans `StandardServices`, `TestStandardServices_AreTheWholeDeployment` échoue.
  - Sous-test Compose : `pg_stat_ssl` sans connexion en clair, sonde sans TLS refusée et `verify-full` acceptée, renouvellement par un nouveau passage de `pki`.
- **Non vérifié ici** : l'image réelle et la pile Compose (pas de Docker), ni la présence du binaire `openssl` dans l'image PostgreSQL, que le sous-test utilise.
- **Choix renversables** :
  - Base44 reste en clair ;
  - pas de certificat client : le rôle se prouve encore par mot de passe ;
  - le relevé toutes les 60 s.

## 10 décembre 2026 — ADR-0190 : un service se sonde par son propre binaire, sous son identité

- **Constat** :
  - `session-broker` et `command-recorder` n'avaient pas de sous-commande `probe` (« unknown flag: --port ») ;
  - leurs conteneurs Compose n'avaient donc aucun contrôle de santé ;
  - la Gateway n'attendait pas le Broker, et le proxy SSH, qui exige l'enregistrement, n'attendait pas un Recorder prêt ;
  - la limite « sondes du kubelet » renvoyait à des sondes `tcpSocket`, avec une décision ouverte d'ADR-0010 (port de santé distinct).
- **Livré** (ADR-0190, `Accepté` par le propriétaire le 10 décembre 2026) :
  - sous-commande `probe` pour ces deux binaires ;
  - `healthcheck` Compose : `/healthz` pour le Broker, `/readyz` pour le Recorder ;
  - ordre de démarrage : le Recorder attend `pki`, PostgreSQL, Authorization et Audit ; le proxy SSH attend un Recorder prêt ; la Gateway attend un Broker sain ;
  - en Kubernetes, la même commande en sonde `exec`, et aucun port de santé sans mTLS.
- **Preuves** :
  - sous-test de `TestMTLS_TheWholeProductOverMutualTLS_…`, la sonde de chacun des huit services internes contre le service vivant :
    - rouge avant pour les deux services ;
    - vert après ;
    - échec sous l'identité `admin-cli` pour les huit ;
    - mutant (Broker sondé sous l'identité de l'Audit Service) tué ;
  - `TestCompose_EveryInternalServiceIsProbedUnderItsOwnIdentity` (hermétique) : rouge sur l'ancien fichier Compose, pour ces deux services exactement ; vert après.
- **Non vérifié ici** : la pile Compose réelle (pas de Docker) ; un vrai kubelet (aucun manifeste dans le dépôt).
- **Choix renversables** : `/readyz` plutôt que `/healthz` pour le Recorder ; Base44 garde ses tests de socket.

## 10 décembre 2026 — ADR-0191 : un `allow` n'accorde le break-glass que s'il le nomme

- **Constat**, mesuré sur processus réels : un administrateur crée par la Gateway un `allow` sur `*` (ou `breakglass*`, ou `breakglass-*`) pour le rôle `dba` et obtient `201`. Un DBA ouvre ensuite une session break-glass `active`. Seule la convention de nommage séparait l'urgence du reste (limite « À décider » de `known-limitations`).
- **Livré** (ADR-0191, `Accepté` par le propriétaire le 10 décembre 2026) :
  - un `allow` n'accorde `breakglass:…` que si son motif commence par `breakglass:`, et `breakglass-approve:…` que si son motif commence par `breakglass-approve:` ; la convention `breakglass:*` d'ADR-0009 reste valable ;
  - la création refuse (`400`) un `allow` qui couvrirait le break-glass sans le nommer ;
  - l'évaluation (`decide()`, et `AllowsSomeUnder` pour les capacités) ignore pour lui un tel `allow` déjà stocké ;
  - un `deny` n'est pas concerné.
- **Preuves** :
  - tests unitaires (application, HTTP) : rouge avant, vert après ; 11 mutations sur 11 tuées (une survivait d'abord : le joker final non exigé ; le cas d'un motif exact `breakglass` la tue) ;
  - `TestBreakGlass_AnEmergencyAccessWithoutARecorder_…`, sur processus réels : rouge sans le correctif (`201` aux créations, puis une session break-glass) ; vert avec (`400`, puis `403`) ;
  - la Gateway de ce test n'avait pas `AUTHORIZATION_URL` : les routes de politiques répondaient `502`, c'est corrigé ;
  - `TestMTLS_…` crée maintenant sa politique interdite sur `vault:account:*`, pour que le refus de l'ADR-0191 ne masque pas le contrôle par identité.
- **Limites** :
  - une politique `*` déjà en base perd le break-glass à la mise à jour ; le démarrage d'Authorization la nomme dans son journal (un avertissement par politique ; mesuré sur le vrai binaire avec PostgreSQL, deux mutations tuées, et `WildcardAllows` éprouvé sur une vraie base) ;
  - `breakglass:account:*` reste permis ;
  - le refus porte sur la ressource, pas sur l'action ;
  - les préfixes sont en double des constantes du Broker.
- **Choix renversables** : le refus selon la ressource seule, plutôt que selon l'action ; les préfixes `breakglass:` et `breakglass-approve:`, plutôt que `…:account:`.

## 10 décembre 2026 — ADR-0192 : une archive d'audit se vérifie hors ligne

- **Constat** :
  - le point 10 d'ADR-0032 promettait un outil de vérification hors ligne d'une archive (« incrément suivant ») : il n'existait pas ;
  - seul l'Audit Service en marche, avec sa base, relisait les archives ;
  - cette lecture ne comparait pas les ancres couvertes par une archive à ses événements (couverture comptée, ni MAC ni hash vérifiés).
- **Livré** (ADR-0192, `Accepté` par Bony Kiss le 10 décembre 2026) :
  - `audit-service verify-archive --anchors … --dir … [--archive …]`, clés lues dans `AUDIT_CHAIN_KEY_HEX` et `AUDIT_CHAIN_PREVIOUS_KEYS_HEX` ;
  - sans base ni réseau, en lecture seule (`ReadAnchorFile` ne crée rien) ;
  - une archive se vérifie sans les précédentes ;
  - une seule fonction, `verifyArchive`, sert au service et à l'outil, et contrôle les ancres couvertes.
- **Preuves** :
  - tests d'application sur de vrais fichiers : succès, destruction de janvier, huit attaques refusées ;
  - cinq forgeries de détenteur de clé refusées en boîte blanche ;
  - 11 mutations sur 11 tuées (quatre survivaient d'abord : trois tests ajoutés, un contrôle redondant retiré) ;
  - deux mutations de la sous-commande tuées ;
  - vrai binaire sur des fichiers en lecture seule : sortie 0 pour le cas sain, sortie 1 pour une archive réécrite et pour une clé étrangère ;
  - processus réels avec PostgreSQL : les archives du vrai service se vérifient avec la clé seule, et une copie réécrite est refusée (sortie 1) ; rouge sans la sous-commande ;
  - les tests existants de l'archivage passent inchangés.
- **Limites** :
  - le détenteur de la clé peut toujours forger un ensemble cohérent ;
  - la partie encore en base relève de `verify-chain` ;
  - en mode « une seule archive », l'absence d'une autre archive n'est pas signalée ;
  - le préfixe « archiving refused » des refus.
- **Choix renversables** : une sous-commande plutôt qu'un binaire à part ; la sortie texte, une ligne par archive.

## 10 décembre 2026 — ADR-0193 : un break-glass accordé doit une revue, faite par une troisième personne (incrément 1)

- **Constat** : la limite d'ADR-0011, « pas de revue obligatoire après l'incident ». Deux complices obtenaient une session qui peut tourner sans enregistrement, et rien ne disait qu'une revue manquait.
- **Livré** (ADR-0193, `Accepté` par Bony Kiss le 10 décembre 2026) :
  - **La dette.** Tout break-glass accordé doit une revue : approuvé, ou créé sous `BREAKGLASS_APPROVAL=disabled`. La dette est écrite par l'octroi même. Elle est sous le MAC de la ligne (ADR-0116), en fin facultative de la forme canonique : une ligne sans dette s'encode comme avant, et rien n'est ré-attesté. Migration `010_breakglass_review.sql`, additive.
  - **La revue.** `POST /sessions/{id}/review` (`outcome` `justified`|`unjustified`, `note` de 256 octets au plus). Elle se fait une fois la session terminée ou expirée, par ni le demandeur ni l'approbateur, avec la politique `breakglass-review:account:{id}` (action `session:review`). Elle est auditée (`session.breakglass_reviewed`) avant d'être enregistrée, et une seule fois (comparaison-échange).
  - **La file.** `GET /sessions?status=breakglass_review` montre à chacun ce qu'il peut revoir ; chaque session servie écrit `session.listed`.
  - **La Gateway** ne relaie que la conclusion, sous l'identité vérifiée. Un champ inconnu donne `400`.
  - **Authorization.** `breakglass-review:` rejoint les préfixes qu'un `allow` doit nommer (ADR-0191). Une note datée est ajoutée à ADR-0191 et à ADR-0011.
- **Preuves** :
  - Broker : domaine, application, magasins mémoire et PostgreSQL 16 réel, HTTP ;
  - Gateway, Authorization (rouge sans le préfixe : 2 tests) ;
  - sous-test sur huit processus réels : rouge sans la route de la Gateway (`404`), vert avec. `CLIENT_LOGIN_BURST=20` est ajouté à ce test, où six personnes se connectent maintenant depuis une même adresse ;
  - 26 mutations sur 26 tuées. Deux survivaient d'abord : un test de couverture qui sautait les changements sans effet (corrigé), et une re-vérification redondante de la file PostgreSQL (retirée) ;
  - un test fige l'empreinte et le MAC d'une ligne sans dette, calculés par le code d'avant.
- **Limites** :
  - pas d'alerte de retard (incrément 2 : `BREAKGLASS_REVIEW_DUE_HOURS`, `session.breakglass_review_overdue`) ni d'écran (incrément 3) ;
  - la revue est une déclaration ;
  - les break-glass d'avant ne doivent rien ;
  - une dette effacée en SQL rend la ligne invérifiable mais la fait sortir de la file ;
  - pas de quorum ;
  - la capacité `sessions.reviewBreakGlass` n'est pas encore dans `/auth/me/capabilities` (incrément 3, avec l'écran).
- **Choix renversables** :
  - la note dans l'audit seulement ;
  - aucune revue avant la fin de la session ;
  - aucun blocage d'une nouvelle demande par une revue en retard ;
  - le relecteur distinct de l'approbateur ;
  - le filtre `status=breakglass_review` sur `GET /sessions` plutôt qu'une route à part.

## 10 décembre 2026 — ADR-0193, incrément 2 : une revue de break-glass en retard se voit

- **Constat** : depuis l'incrément 1, un break-glass accordé doit une revue, mais rien ne signalait une revue qui ne venait pas ; il fallait consulter la file.
- **Livré** (ADR-0193 §7, `Accepté`) :
  - `BREAKGLASS_REVIEW_DUE_HOURS` (72 par défaut, de 1 à 720, pas de valeur « désactivé », hors bornes : arrêt au démarrage ; le délai est annoncé au démarrage) ;
  - à chaque balayage (`SESSION_EXPIRY_SWEEP_SECONDS`), une réplique réclame l'alerte d'un break-glass terminé depuis plus longtemps que le délai et toujours sans revue (`FOR UPDATE SKIP LOCKED`), écrit `session.breakglass_review_overdue` (sans acteur ; `requestedBy`, `approvedBy` s'il existe, `dueHours`), la note, puis prévient le webhook (`breakglass.review_overdue`) ; une fois par session ;
  - une alerte réclamée et pas écrite (audit indisponible, réplique arrêtée) est reprise au balayage suivant par la même réplique, ou après la grâce de 30 s par une autre ; personne n'est prévenu avant que l'alerte soit dans l'audit ;
  - la session est relue avant l'écriture : revue entre-temps ou invérifiable, rien n'est écrit ;
  - migration `011_breakglass_review_overdue.sql` : deux colonnes de comptabilité **hors du MAC**, comme `expiry_audited` ; une ligne invérifiable est réclamée sans rien à écrire, et journalisée.
- **Preuves** :
  - application : 7 tests (délai, une seule fois, rien pour ce qui ne doit rien, sans approbateur, délai réglé et non désactivable, audit en panne, deux Broker sur un même magasin et réclamation abandonnée reprise après la grâce, revue entre la réclamation et l'écriture) ;
  - magasins mémoire et PostgreSQL 16 réel : réclamation unique, ordre, 8 réclamations concurrentes dont une seule gagne, lignes falsifiées jamais alertées ni revenues, une ligne falsifiée en tête ne bloque pas la file ;
  - webhook : le texte nomme la session, le demandeur, le compte et l'approbateur (ou dit qu'il n'y en a pas) ;
  - vrai binaire : six valeurs hors bornes arrêtent le Broker en nommant la variable, le délai par défaut et un délai de 24 h sont annoncés ;
  - 28 mutations : 26 tuées d'emblée ; une survivait (une ligne falsifiée qui n'est plus réclamée) : test ajouté, tuée ; une était équivalente (garde redondante de `WithBreakGlassReviewDue`) : garde retirée.
- **Limites** :
  - l'alerte n'est pas éprouvée sur processus réels : le délai minimal est d'une heure et le Broker n'a pas d'horloge réglable ;
  - quelqu'un qui écrit en base peut faire taire une alerte (sa comptabilité n'est pas sous le MAC) ; la dette reste dans la file ;
  - l'alerte ne se répète pas ;
  - pas d'écran (incrément 3).
- **Choix renversables** : la comptabilité hors du MAC plutôt que sous lui ; une alerte unique plutôt qu'un rappel périodique ; le délai compté depuis la fin de la session ; le même balayage que les expirations plutôt qu'un balayage à part.

## 10 décembre 2026 — ADR-0193, incrément 3 : la file et le formulaire de revue dans l'Admin UI

- **Constat** : la file des revues dues et la revue n'existaient que par l'API.
- **Livré** (ADR-0193 §7, `Accepté`) :
  - Gateway : capacité `sessions.reviewBreakGlass` (`breakglass-review:account:`, `session:review`), distincte de `sessions.approve` ;
  - Admin UI : onglet `Revues d'urgence` de Sessions (`/sessions/reviews`), absent sans la capacité, `403` explicite à l'adresse directe ; tableau (demandeur, approbateur ou « personne », compte, justification, ticket, fin prévue) ; formulaire de revue : conclusion à choisir, note d'une ligne de 256 octets au plus, corps limité à `outcome` et `note` ; `409` : formulaire fermé, file relue ; une ligne du demandeur ou de l'approbateur ne propose pas la revue ;
  - le banc break-glass sur huit processus donne enfin `AUTHORIZATION_URL` à la Gateway, pour poser la question des capacités.
- **Preuves** :
  - Gateway : le catalogue compte la capacité et pose la question au bon préfixe et à la bonne action ; la politique de revue seule n'ouvre qu'elle ;
  - Authorization : un `allow` sur `*` ne montre pas la capacité de revue, un `allow` qui nomme le préfixe la montre ; rouge sans `breakglass-review:` dans les préfixes à nommer ;
  - processus réels (`TestBreakGlassApproval_…`) : le relecteur a `sessions.reviewBreakGlass` et pas `sessions.approve`, l'approbateur l'inverse, le demandeur aucune ; rouge mesuré sans l'entrée du catalogue (`present false`) ;
  - Vitest : 17 tests (file, vide, `503`, page invalide, troncature, demandeur et approbateur, conclusion absente, note trop longue en octets et caractère de contrôle, corps envoyé, `409`, `403`, règle de la note, onglet absent ou présent, retour à la vue en direct, `403` et file à l'adresse) ;
  - 18 mutations (16 Admin UI, 2 Gateway) : 17 tuées d'emblée ; une survivait (la condition de navigation de la vue) : test d'adresse ajouté, tuée.
- **Limites** :
  - pendant le chargement des capacités, la page reste visible (ADR-0131) et peut lire la file une fois : le Broker répond une liste vide, sans audit, à qui n'a pas de politique ;
  - la fin affichée est la fin prévue (`expiresAt`) : l'API ne donne pas l'heure de terminaison ;
  - la note n'est pas relue par l'écran : elle est dans l'audit seulement (ADR-0193 §5).
- **Choix renversables** : un onglet de Sessions plutôt qu'un onglet d'Accès privilégiés ; une liste déroulante plutôt que des boutons radio ; pas de recherche locale dans la file (au plus 100 lignes).

## 10 décembre 2026 — suivi corrigé : ADR-0135 et ADR-0159 étaient déjà livrés

- **Constat** : deux lignes du backlog présentaient comme à faire des travaux livrés. La ligne d'ADR-0116 (§1.2) demandait encore de « concevoir des limites de pool configurables » : c'est ADR-0135, livré par la PR #285 (la §2.3 le disait déjà). La ligne P1 du codec RDP (§3.1) attendait l'implémentation d'ADR-0159 : elle est dans `main` depuis la PR #368, fusionnée le 4 décembre.
- **Vérifié avant de corriger** : 26 tests `LineTo`/`Polyline` de `pkg/rdp` passent ; 7 mutations du clipping, dont 6 tuées (clipping retiré, ligne invisible dessinée, budget non compté avant clipping, pour chacun des deux ordres) et 1 équivalente (zero-delta sans bornes, refusé aussi par `resolveRDPPrimaryOrderClip`).
- **Corrigé** : les deux lignes du backlog ; une note datée dans ADR-0159 et dans ADR-0135 (dont un point « (−) » disait encore le validateur et les métriques à venir). Aucun code modifié.

## 10 décembre 2026 — ADR-0167, famille 3 : surfaces

- **Fait** : `Card`, `Separator`, `Skeleton`, `AspectRatio`, `Avatar`, `ScrollArea`, `Image` et `Progress` sont écrits en utilitaires sur le thème des tokens, avec `data-slot` (et `data-ratio`, `data-axis`, `data-size`). Les lignes d'`AppLoadingState` reprennent `skeletonClass`. 24 règles retirées de `primitives.css`, deux listes de sélecteurs réduites ; il reste 112 classes `ob-*`.
- **Constaté** :
  - Aucune route de l'Admin UI ni du portail ne rend ces primitives. Le banc des routes ne les voit donc pas : elles passent sur une planche (chaque variante, seule et avec un utilitaire de l'appelant), construite comme l'Admin UI.
  - Le banc avait disparu avec l'ancien bac à sable ; il est reconstruit, toujours hors du dépôt.
  - `font-[650]` et `border-dashed` posent `--tw-font-weight` et `--tw-border-style`, des variables `inherits: false` que Chrome énumère dans les styles calculés : 400 écarts sur la planche, aucun sur `font-weight` ni `border-style`. Elles sont désormais ignorées et comptées à part (ADR-0167, point 6).
  - `shadow-sm` compile en cinq ombres composées (`--tw-inset-shadow`…) : l'ombre de la carte reste `[box-shadow:var(--ob-shadow-sm)]`.
  - La garde qui compile chaque classe cherchait le sélecteur comme sous-chaîne : une faute `bg-surfac` passait, contenue dans `.bg-surface`. Elle exige maintenant le sélecteur entier.
- **Vérifié** :
  - Planche, 153 éléments par relevé (clair, sombre, 700 px, `forced-colors`) et 604 couples élément-état par mode : référence contre elle-même 0 écart ; avant contre après 0 écart (400 sur `--tw-*`, ignorés). Contre-épreuve : le poids de l'avatar passé de 650 à 600 donne 2 036 écarts.
  - Routes de l'Admin UI, construction réelle connectée à une API simulée (connexion, capacités ; toute autre lecture répond 503)  24 routes (et la page introuvable), au repos en clair, en sombre et à 700 px (96 relevés, 27 300 éléments), et en états forcés sur chaque contrôle en clair, en sombre et en `forced-colors` (9 342 couples élément-état). Référence contre elle-même 0 écart ; avant contre après 0 écart, sans aucune variable `--tw-*` à ignorer.
  - Moitié statique, Admin UI et portail : 28 règles retirées, 48 ajoutées, ordre des règles communes identique ; aucun des 47 utilitaires ajoutés ne figure dans une autre source.
  - `make ui-test ui-build` vert (Admin UI 459, portail 264) ; `tsc` propre. Cinq mutations des primitives tuées par `ui-tailwind-primitives.test.tsx` : faute dans un utilitaire, `data-slot` retiré, lignes de chargement sans `skeletonClass`, axe de `ScrollArea` amputé, ordre de `cn` inversé.
- **Non vérifié ici** : le portail en navigateur, couvert par la moitié statique seule ; les routes avec données réelles (l'API simulée ne sert que des erreurs).
- **Décision** : ADR-0166 et ADR-0167 acceptés par le propriétaire le 10 décembre 2026 (« Oui, ADR-0166 et ADR-0167 acceptés »).
- **Suite** : prochaine famille, les superpositions.

## 10 décembre 2026 — le clone Windows ne s'arrête plus sur le redirecteur de ports (ADR-0173)

- **Constat** (#461, exécution 48634477665, premier passage et relance) : le clone 2022 en 16 bpp a posé le certificat épinglé, puis `run-setup.log` dit `stopped while restarting Remote Desktop Services : Failed to start service 'Remote Desktop Services UserMode Port Redirector (UmRdpService)'`. `Restart-Service TermService -Force` relance aussi les services qui en dépendent, et Windows a refusé de redémarrer `UmRdpService`. Sous `$ErrorActionPreference = 'Stop'`, cette erreur a arrêté le script avant `rdp-ready.txt`, alors que `TermService` servait le RDP. Les tests du moteur ont attendu 10 minutes, puis échoué ; les cinq parcours en navigateur, joués ensuite, étaient verts. Une installation complète fait le même redémarrage sans `Stop` (`rdp-ready.ps1`) et continue. Le même job était vert à 13:12, avec la même image : le refus est intermittent.
- **Fait** : dans `run-setup.ps1`, le redémarrage devient la fonction `Restart-RemoteDesktop`.
  - L'erreur du redémarrage est notée dans le journal.
  - `TermService` doit tourner dans la minute, sinon le script s'arrête comme avant.
  - `UmRdpService` est relancé pendant une minute, et son état final est noté. Il porte les lecteurs, imprimantes et ports redirigés, qu'aucun test ne redirige ; son échec n'empêche plus le clone d'être prêt.
  - Un clone n'est toujours pris pour prêt qu'une fois qu'il présente le certificat de son exécution.
- **Vérifié** : `TestWindowsRunSetup_*`, six cas, lancent la fonction extraite du script dans PowerShell 7 contre des doublures des cmdlets de service. Rouge avec l'ancien redémarrage : les trois cas où `Restart-Service` échoue s'arrêtent, et un `TermService` qui ne tourne jamais passe. Sept mutations tuées. Sans `pwsh`, le test est sauté en local, et il échoue en CI, où les runners l'ont.
- **Images reconstruites** : `run-setup.ps1` est dans l'image de base. Les images 2022 et 2019 sont reconstruites par `openbastion/iso-windows` (exécutions 48657536666 et 48657541241, à la demande du propriétaire) depuis le commit du correctif, `8f0d6211`, puis épinglées dans `base-image.ref` dans la même PR : les jobs Windows de cette PR clonent déjà l'image corrigée.
- **Renversable** : la minute d'attente de chaque service.

## 10 décembre 2026 — ADR-0167, famille 4 : superpositions

- **Fait** : `Dialog`, `AlertDialog`, `Sheet`, `Drawer`, `Popover`, `HoverCard`, `Tooltip`, `DropdownMenu`, `ContextMenu` et `Menubar` sont écrits en utilitaires (`@openbastion/ui`, `lib/overlay-classes.ts`), avec `data-slot`. `AlertDialog`, `Sheet` et `Drawer` gardent `data-slot="dialog-content"` et posent `data-variant`. La section 02.7 de `primitives.css` (24 règles, 13 classes) est retirée ; il reste 99 classes `ob-*`. Le tiroir simulé de l'Admin UI vise `[data-variant="sheet"]`, à la même spécificité.
- **Constaté** :
  - Une superposition modale ferme la superposition non modale ouverte à côté. La planche ouvre donc chaque cas seul (`overlays.html?case=…`, 19 cas), et la garde de compilation rend les superpositions une par une.
  - Premier passage du banc : 5 écarts. En couleurs forcées, le voile d'un appelant (`opacity-[0.5]`) passait à 0,8. L'ajustement `forced-colors`, autrefois écrit dans `primitives.css` avant les utilitaires, perdait contre l'appelant. Devenu utilitaire, il sort après lui. `cn` retire maintenant l'ajustement d'une primitive quand une classe plus tardive le remplacerait sans le préfixe, et les ajustements s'écrivent en utilitaires typés (`forced-colors:border-[color:CanvasText]`), que `tailwind-merge` sait arbitrer. Ceux des familles 1 à 3 sont réécrits ainsi : la déclaration produite est la même.
  - La garde de compilation ne voit pas une faute dans une valeur arbitraire (`text-[0.86rm]` compile), ni une valeur changée mais valide (`z-[1002]`) : seul le banc les voit.
- **Vérifié** :
  - Planche des superpositions, 4 952 relevés d'éléments (clair, sombre, 700 px, `forced-colors`, au repos et en états forcés) : référence contre elle-même 0 écart ; avant contre après 0 écart (6 684 sur `--tw-*`, ignorés). Contre-épreuves : le fond de l'élément de menu mis en évidence changé donne 27 écarts ; la faute `text-[0.86rm]` en donne 2 436.
  - Planche des surfaces, repassée pour la réécriture des ajustements : 7 752 relevés d'éléments, 0 écart (7 752 sur `--tw-*`, ignorés : `--tw-outline-style`, que Tailwind enregistre pour `outline-[color:Highlight]`, apparaît sur chaque élément).
  - Routes de l'Admin UI : 96 relevés et 27 300 éléments au repos, 9 342 couples élément-état ; 0 écart, avec 94 287 écarts sur `--tw-outline-style`, ignorés. Aucune route n'ouvre de superposition : elles vérifient que rien d'autre ne bouge.
  - Moitié statique, Admin UI et portail : 30 règles retirées, 60 ajoutées, ordre commun identique. CSS de l'Admin UI 157,95 → 157,55 ko, du portail 158,90 → 158,50 ko.
  - `make ui-test ui-build` vert (Admin UI 462, portail 264). Cinq mutations tuées par les gardes : `data-slot` du popover retiré, `data-variant` du drawer retiré, ordre de `cn` inversé dans `DialogContent` et dans `AlertDialog`, `cn` sans l'arbitrage `forced-colors`.
- **Non vérifié ici** : le portail en navigateur, couvert par la moitié statique seule ; les écrans avec données.
- **Suite** : la famille navigation (onglets, barre de menus, menu contextuel, menus de navigation, pagination…).

## 10 décembre 2026 — ADR-0167, famille 5 : navigation

- **Fait** : `Accordion`, `Collapsible`, `Breadcrumb`, `Tabs`, `Menubar`, `NavigationMenu`, le déclencheur de `ContextMenu`, `Sidebar`, `Pagination` et `Command` sont écrits en utilitaires (`@openbastion/ui`, `lib/navigation-classes.ts`), avec `data-slot`. La section 02.8 de `primitives.css` est retirée (52 règles), sauf deux règles descendantes réécrites par attribut. Les cinq règles `.reference-tabs .ob-tabs-*` visent `[data-slot="tabs-*"]`. Il reste 58 classes `ob-*`.
- **Constaté** :
  - Conversions mesurées en compilant. Tailwind range les propriétés arbitraires par nom de classe, et `border-0` laisse le style `solid` : `border: 0` suivi d'un côté s'écrit en trois propriétés. `max-md:` exclut la borne de 48rem : la variante est `[@media(max-width:48rem)]:`.
  - Premier passage du banc, 214 écarts à 700 px : la variante `@media` était jointe par interpolation. Tailwind, qui scanne les sources, ne voyait jamais la classe entière et ne la produisait pas. La garde de compilation, qui reçoit les classes rendues entières, passait quand même. Les classes sont écrites en entier, et une nouvelle garde compile l'entrée réelle de l'application, comme la construction.
  - Second passage : la largeur d'un appelant cédait devant la variante `@media` de la barre latérale. `cn` arbitre désormais toutes les variantes qui n'ajoutent qu'une condition `@media` (`forced-colors:`, `motion-reduce:`, `[@media(…)]:`), comme il le faisait pour `forced-colors:` depuis la famille 4.
- **Vérifié** :
  - Planche de navigation, 22 cas, 18 940 relevés d'éléments : référence contre elle-même 0 écart ; avant contre après 0 écart (11 996 sur `--tw-*`, ignorés). Contre-épreuve : la bordure de l'onglet actif changée donne 172 écarts.
  - Routes de l'Admin UI : 96 relevés et 27 300 éléments au repos, 9 342 couples élément-état ; 0 écart, avec 6 324 écarts sur `--tw-*`, ignorés. Les routes rendent les onglets (sessions, comptes, audit, réglages), la barre latérale et le fil d'Ariane.
  - Moitié statique, Admin UI et portail : 61 règles retirées, 70 et 71 ajoutées, ordre commun identique. CSS de l'Admin UI 157,55 → 154,59 ko, du portail 158,50 → 155,52 ko.
  - `make ui-test ui-build` vert (Admin UI 465, portail 264). Sept mutations tuées par les gardes.
- **Non vérifié ici** : la borne exacte de 48rem ; `prefers-reduced-motion`, que le banc n'émule pas ; le portail en navigateur ; les écrans avec données.
- **Suite** : la famille contenu et utilitaires (calendrier, graphiques, redimensionnement, toasts, tables).

## 10 décembre 2026 — ADR-0167, famille 6 : contenu, notifications et tables

- **Fait** : `Calendar`, `Carousel`, `Chart`, `Resizable`, `Toaster`, `Toast` et `Table` sont écrits en utilitaires (`@openbastion/ui`, `lib/content-classes.ts`), avec `data-slot`. Les sections 02.9 à 02.11 de `primitives.css` sont retirées (78 règles), sauf cinq règles descendantes réécrites par attribut (légende et dessin du graphique, dernière rangée et survol de rangée de table). Les composants de `components/` n'ont plus de classe `ob-*`. Il reste 33 classes `ob-*`, portées par le shell, les composants applicatifs et les écrans.
- **Constaté** :
  - Les pas de `Resizable` s'écrivent en 26 classes entières, sous `[&:is([data-axis=horizontal],[data-axis=both])]`, à la spécificité (0,3,0) de la règle d'origine. Le pas l'emporte toujours sur la largeur d'un appelant.
  - La bordure du toast s'écrit `border border-edge border-l-[3px] border-l-accent` : la couleur de bordure d'un appelant remplace aussi le bord d'accent, comme dans la cascade.
  - Tailwind lit les commentaires : un utilitaire nommé dans un commentaire était produit ; le commentaire est reformulé.
  - En couleurs forcées, la ligne d'un graphique (`fill="none"`) est remplie, comme avant la conversion. Le corriger est un choix visible, hors de cette famille.
- **Vérifié** :
  - Planche de contenu, 25 cas, quatre modes et 500 px pour les toasters, la table et le carrousel : 20 570 relevés d'éléments, 0 écart (72 527 sur `--tw-*`, ignorés). Contre-épreuve : la règle de la dernière rangée retirée donne 15 208 écarts.
  - Routes de l'Admin UI (qui ne rend aucune de ces primitives), en non-régression : 0 écart sur 94 287 relevés.
  - Moitié statique : 78 règles retirées dans chaque application, 90 ajoutées dans l'Admin UI et 88 dans le portail ; ordre commun identique.
  - CSS de l'Admin UI 154,57 → 155,27 ko, du portail 155,52 → 156,16 ko : les sélecteurs des pas de `Resizable` sont plus longs.
  - `make ui-test ui-build` vert (Admin UI 467, portail 264). Cinq mutations tuées par les gardes.
- **Non vérifié ici** : le portail en navigateur avec données (ses quatre écrans à table ont la structure de la planche, sans utilitaire d'appelant) ; `prefers-reduced-motion`.
- **Suite** : le shell et les composants applicatifs de `@openbastion/ui` (`AppPage`, `AppConfirmDialog`, `AppLoadingState`, `AppCapabilityButton`).

## 10 décembre 2026 — ADR-0167, famille 7 : cadre de page et classes partagées

- **Fait** : la page, son en-tête, la ligne du titre et des actions, le sous-titre, les consignes et leur repli sont écrits en utilitaires (`@openbastion/ui`, `lib/page-classes.ts`), avec `data-slot`, dans `AppPage` et dans l'`AdminPage` de l'Admin UI. Les classes partagées avec les écrans (consigne, actions de formulaire, texte masqué) sont exportées, comme `noticeClass`. 27 fichiers de l'Admin UI les utilisent. Six classes `ob-*` et trois classes de `styles.css` (`page-heading`, `page-actions`, `page-hints`) sont retirées. `@openbastion/ui` ne porte plus aucune classe `ob-*`. Il reste 27 classes `ob-*`, toutes dans les écrans.
- **Constaté** :
  - Les règles contextuelles (`.ob-page:has(.dashboard-welcome)`, `.ob-page:has(.reference-metrics)`, `.screen-choice .ob-hint`, le `code` d'une consigne, le résumé du repli) sont réécrites par attribut, à spécificité égale. Une consigne doit donc porter `data-slot="hint"` partout : une garde lit les sources et l'exige.
  - L'utilitaire de Tailwind pour le texte masqué pose `clip-path` et `border-width` ; `visuallyHiddenClass` reprend `clip` et `border: 0`.
  - `AppPage` rendait aussi `page-heading`, `page-actions` et `page-hints`, de `styles.css` : la garde de compilation l'a montré, et elles sont converties avec le reste.
- **Vérifié** :
  - Planche de page, 11 cas, 6 972 relevés d'éléments : 0 écart (384 sur `--tw-*`, ignorés). Contre-épreuve : des consignes sans `data-slot` donnent 3 672 écarts.
  - Moitié statique, Admin UI et portail : 22 règles retirées, 21 ajoutées, ordre commun identique. CSS de l'Admin UI 155,27 → 155,04 ko, du portail 156,16 → 155,94 ko.
  - Routes de l'Admin UI, qui rendent `AdminPage` sur chaque écran : 0 écart sur 94 287 relevés (273 sur `--tw-*`, ignorés).
  - `make ui-test ui-build` vert (Admin UI 468, portail 264). Cinq mutations tuées par les gardes.
- **Non vérifié ici** : le portail en navigateur (il ne rend pas `AppPage`, et ses feuilles ne changent que par les règles retirées) ; les écrans de l'Admin UI avec données.
- **Suite** : les classes des écrans, sections 02.2 à 02.4 de `primitives.css` (surfaces et formulaires, données opérationnelles, tables de données et filtres).

## 10 décembre 2026 — ADR-0167, famille 8 : surfaces, formulaires, panneaux et indicateurs

- **Fait** :
  - Les classes des sections 02.2 et 02.3 de `primitives.css` sont écrites en utilitaires (`@openbastion/ui`, `lib/screen-classes.ts`) et exportées pour les écrans : surface, carte et champs de formulaire, pagination, panneau, indicateurs, état vide, note, titre de section.
  - 16 écrans de l'Admin UI, `FormCard`, `Pager` et 7 écrans du portail les utilisent.
  - Seize classes `ob-*` retirées, dont trois mortes (`ob-stat-unavailable`, `ob-stat-card` en bouton, `ob-stat-card-action`). Il en reste 11, celles de la section 02.4.
- **Constaté** :
  - Un champ `.wide` dans un `Form` qui porte la classe des champs ne s'étendait plus : le `Form` pose son propre `data-slot`, qu'une règle par attribut ne peut pas viser. La règle devient une variante de la classe des champs, `[&_.wide]:col-[1/-1]`, à (0,2,0) comme avant.
  - Sur un `Form`, son `gap-4` gagnait sur `.ob-form-card` et `.ob-form-fields`. Les sites qui posent ces classes sur un `Form` gardent `gap-4` après elles.
  - `content-start` ne pose pas `align-content: start` : la propriété est écrite telle quelle.
  - Le bloc `forced-colors` de la section 02.4 visait cinq des classes converties : elles portent la variante.
- **Vérifié** :
  - Planche des écrans, 12 cas, 10 960 relevés : 0 écart (1 812 sur `--tw-*`, ignorés). Contre-épreuve : des parties privées de `data-slot` donnent 5 142 écarts.
  - Moitié statique, Admin UI et portail : 28 règles retirées, 26 ajoutées, ordre commun identique. CSS de l'Admin UI 155,04 → 153,48 ko, du portail 155,94 → 154,37 ko.
  - Routes de l'Admin UI, qui rendent les écrans dans leurs états sans données : 0 écart sur 94 287 relevés (44 sur `--tw-*`, ignorés).
  - `make ui-test ui-build` vert (Admin UI 471, portail 264). Sept mutations tuées par les gardes.
- **Non vérifié ici** :
  - le portail en navigateur : ses écrans ne portent que la surface, que la planche rend ;
  - les écrans de l'Admin UI avec données (indicateurs du centre de sécurité, hiérarchie d'approbation).
- **Suite** : la section 02.4 de `primitives.css` (tables de données, filtres, vues enregistrées), puis les classes applicatives de `styles.css`.

## 10 décembre 2026 — ADR-0167, famille 9 : tables de données, filtres, vues enregistrées et listes de détails

- **Fait** :
  - Les classes de la section 02.4 de `primitives.css` sont écrites en utilitaires (`@openbastion/ui`, `lib/data-classes.ts`) et exportées pour les écrans. 12 écrans de l'Admin UI les utilisent.
  - Les descendants et les contextes restent en CSS, par `[data-slot="…"]`. La cellule d'actions n'a que son `data-slot="table-actions"`.
  - Plus aucune classe `ob-*` n'a de règle. `ob-filter-grid`, `ob-filter-count` et `ob-stat-link`, sans usage, sont retirées.
  - **Régression corrigée** : `ScreenView` (écran distant, Admin UI et portail) portait encore `ob-hint` et `ob-form-actions`, sans style depuis la famille 7. Il passe aux classes exportées. La garde des sources lit désormais `packages/screen` et `packages/auth-ui`.
- **Constaté** :
  - `items-end` ne pose pas `align-items: end` : la propriété est écrite telle quelle.
  - Le formulaire des vues enregistrées est un `Form` : ses descendants passent en variantes de sa classe, et son `grid gap-4` reste après elle.
  - `ob-muted` (33 emplois) n'a jamais eu de règle. Elle est laissée en place : la retirer ou la teinter revient au propriétaire.
- **Vérifié** :
  - Planche des données, 9 cas en 5 modes : 23 202 relevés, 0 écart. Cas de l'écran distant : 1 147 relevés, 0 écart.
  - Contre-épreuves au banc : 50 146 et 1 444 écarts.
  - Moitié statique : 38 règles retirées, 40 ajoutées, ordre identique. CSS de l'Admin UI 153,48 → 153,13 ko, du portail 154,37 → 154,02 ko.
  - Routes de l'Admin UI : 0 écart sur 94 287 relevés.
  - `make ui-test ui-build` vert (Admin UI 472, portail 264). Sept mutations tuées par les gardes.
- **Non vérifié ici** :
  - les tables avec lignes dans les routes : l'API simulée ne sert pas de données, seule la planche les rend ;
  - l'écran distant en session réelle : seul son balisage est reproduit sur la planche.
- **Suite** : les classes applicatives de `styles.css`, une famille par PR.


## 11 décembre 2026 — Go 1.27.5 : GO-2026-7038, 7049, 7051 et 7052

- **Constaté** : sur la PR openbastion/openbastion#464, `make vuln` (job Security) échoue sous Go 1.27.4. Quatre vulnérabilités de la bibliothèque standard (`net/http`, `net/http/internal/http2`, `encoding/json`), corrigées en 1.27.5, sont atteintes par la CLI (`fetchSecretInjections`, `userCreate`). Elles ont été publiées après `main` : elles ne viennent pas du changement de la PR.
- **Fait** : comme pour 1.27.4 (11 novembre 2026), la chaîne passe en 1.27.5 partout où 1.27.4 était épinglée : `GO_VERSION` des workflows, l'action `setup-go`, le kit backend, les images `golang:1.27.5-alpine` de `deploy/docker-compose` (dont `postgres`) et de `deploy/base44`, épinglées au digest Docker Hub du 11 décembre (`sha256:373193bc…`), et la documentation des prérequis. ADR-0182 garde 1.27.4, version de son essai.
- **Vérifié** : `make agent-tooling-test` (versions des kits alignées sur la CI). Le scan rouge sous 1.27.4 est le run 48678338432.
- **Non vérifié en local** : `govulncheck` n'atteint pas `vuln.go.dev` depuis ce sandbox (403 du proxy). La preuve du vert est le job Security de la PR.
