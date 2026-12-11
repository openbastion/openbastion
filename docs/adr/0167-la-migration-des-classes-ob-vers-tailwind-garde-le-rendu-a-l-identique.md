# ADR-0167 — La migration des classes `ob-*` vers Tailwind garde le rendu à l'identique : ordre des feuilles, `data-slot`, `tailwind-merge` et banc d'équivalence

**Statut** `Accepté` · 6 décembre 2026 · mis en œuvre, pour la première famille, dans la même pull request, à la demande explicite du propriétaire du 5 décembre 2026 (« Remplace toutes les classes css `ob-*` par des classes natives tailwindcss »). Le propriétaire a choisi le même jour : des utilitaires sur les tokens, pas la palette de Tailwind ; un rendu identique à l'existant, prouvé par comparaison des styles calculés, livré par familles ; `tailwind-merge` pour arbitrer les classes d'une primitive et celles de son appelant. Accepté par Bony Kiss le 10 décembre 2026 (« Oui, ADR-0166 et ADR-0167 acceptés »). Prolonge ADR-0166, qui reste la décision sur le thème.

**Contexte**

- ADR-0166 donne le thème : chaque utilitaire porte un token `--ob-*`. Son point 5 prévoit une migration par familles de primitives ; il ne dit pas comment garder le rendu.
- Avant ce changement, `styles.css` (5 479 lignes) définissait 165 classes `ob-*`. Les utilitaires étaient importés **après** toute la feuille.
- Remplacer une règle `.ob-button { … }` de la section 02 par des utilitaires déplace ses déclarations dans la cascade. Un utilitaire chargé après `styles.css` l'emporte, à spécificité égale, sur les règles d'application (`.reference-link`, `.sessions-live-search .ob-button`…) qui raffinaient la primitive : le rendu changerait.
- Les primitives se composent : `Switch`, `InputOTP` et `Slider` sont un `Input` ; `Toggle` est un `Button`. L'élément portait deux classes, et la cascade décidait entre elles par l'ordre des règles.
- L'appelant passe des classes à une primitive. `@openbastion/auth-ui` y passe des utilitaires (`px-1 text-sm text-login-accent`), qui l'emportaient parce qu'ils venaient après.
- Tailwind ordonne ses utilitaires par propriété, pas dans l'ordre de la source. Mesuré : `[font:inherit]` sort **après** `text-*`, `font-*` et `leading-*`, et réinitialiserait la taille d'un bouton.
- `tailwind-merge` suppose le thème de Tailwind : `text-sm` y porte un interligne, et il retire donc `leading-*` ; un nom propre aux tokens (`text-mfa-heading`) y serait pris pour une couleur.

**Décision**

1. **Trois feuilles, dans cet ordre**, et les utilitaires à la place des primitives :
   1. `foundation.css` : tokens, thèmes clair et sombre, défauts des éléments ;
   2. `primitives.css` : les classes `ob-*` pas encore migrées ;
   3. l'entrée Tailwind de l'application (`src/app/tailwind.css`) ;
   4. `styles.css` : les motifs d'application, qui raffinent encore une primitive ;
   5. puis `portal.css` dans le User Portal.

   Une règle d'application garde donc la priorité qu'elle avait sur la primitive.
2. **Une règle passe en utilitaires seulement si toutes ses classes `ob-*` sont de la famille migrée.**
   - Une règle mixte reste en CSS. Elle atteint la primitive par son attribut : `.sessions-live-search [data-slot="button"]`. C'est la même spécificité qu'une classe.
   - Ces règles mixtes partiront avec la famille de leur autre classe.
3. **`data-slot` et `data-variant`**.
   - Chaque primitive pose `data-slot` sur son élément racine (`button`, `input`, `label`, `form-field`…), et `Button` pose aussi `data-variant`. C'est le crochet de la CSS d'application et des tests ; une classe de style ne l'est plus.
   - Une primitive composée garde l'attribut de sa base : un `Switch` est `data-slot="input"`, comme l'élément portait `ob-input`. Les règles qui visaient `.ob-input` l'atteignent toujours.
4. **`cn` repose sur `tailwind-merge` 3.7.3** (MIT, sans dépendance). C'est un pair en version exacte de `@openbastion/ui`, installé par chaque application, et `cn` est exporté.
   - L'ordre est : les classes de la primitive, puis celles de la variante, puis celles de l'appelant. De deux utilitaires qui fixent la même propriété sous la même variante, `tailwind-merge` garde le dernier, comme la cascade gardait la règle venue après.
   - `cn` connaît les noms du thème : espacements `mfa-*`, taille `mfa-heading`, rayons `pill`, `login-control` et `mfa-help`, ombre `overlay`, courbe `standard`.
   - `cn` ne fait pas tomber `leading-*` devant `text-*` : le thème des tokens n'a pas de `--text-*--line-height`.
5. **`font: inherit` devient l'utilitaire `inherit-font`** (thème des tokens). Il hérite de chaque sous-propriété de police, sauf la taille, la graisse et l'interligne. Ces trois-là s'écrivent `text-[length:inherit]`, `font-[weight:inherit]` et `leading-[inherit]`, que `tailwind-merge` sait arbitrer contre ceux de l'appelant. Tailwind place `inherit-font` avant les autres utilitaires de police (mesuré).
6. **Chaque incrément passe un banc d'équivalence à zéro écart.** Le banc tourne sur les builds avant et après :
   - **Au repos** : connexion, puis chaque route de l'Admin UI (22) et chaque rubrique du portail. Il relève chaque propriété calculée de chaque élément, en thème clair, en thème sombre, et à 700 px.
   - **États forcés** : sur chaque contrôle, il force `:hover`, `:focus-visible` et `:active` par le protocole de Chrome (`CSS.forcePseudoState`), transitions coupées. Il tourne en clair, en sombre, et en `forced-colors: active`.
   - **Deux normalisations, pas plus** :
     - `background-position` est ignoré quand l'élément n'a pas d'image de fond. `background: var(--x)` le calcule `0px 0px` et `background-color` le laisse à `0% 0%`, et il ne dessine rien.
     - Les variables `--tw-*` de Tailwind sont ignorées (ajouté le 10 décembre 2026, famille 3). Tailwind les déclare `@property … { inherits: false }` : elles ne passent pas aux enfants, et ne servent qu'à calculer une vraie propriété du même élément (`font-[650]` pose `--tw-font-weight` et `font-weight`), qui, elle, est comparée. Le comparateur compte à part les écarts qu'il ignore ainsi.
   - **Une primitive qu'aucun écran ne rend** passe sur une planche : une page construite comme l'Admin UI (mêmes feuilles, même ordre), qui rend chaque variante, seule et avec un utilitaire de l'appelant. Elle passe par le même relevé, au repos et en états forcés.
   - **Moitié statique** : les règles des deux CSS construites sont comparées une à une, avec leur contexte (`@media`). Celles qui restent gardent le même ordre ; chaque règle retirée vise une classe de la famille, et chaque règle ajoutée est un utilitaire qu'aucune source ne portait jusqu'ici, ou une liste de sélecteurs réduite des classes migrées.
   - Le banc attend `document.fonts.ready` et deux images stables avant chaque relevé ; ses builds ne chargent aucune police par le réseau. Constaté le 6 décembre 2026 : une police Google présente dans un `index.html` local, non commité, rendait les largeurs de texte aléatoires. Les références ont été reconstruites depuis les commits, et la famille 1 revérifiée à 0 écart.
   - Le banc est un outil de migration, hors du dépôt.
7. **Gardes permanentes**, dans les tests de l'Admin UI (`src/shared/ui-tailwind-primitives.test.tsx`) :
   - chaque classe rendue par les primitives migrées est un utilitaire que le thème compile ;
   - aucune classe `ob-*` n'est rendue, et chaque `data-slot` attendu est présent ;
   - l'utilitaire de l'appelant remplace celui de la primitive, et pas les autres ;
   - `text-sm` ne retire pas l'interligne ;
   - les noms du thème sont connus de `cn`.

**Conséquences**

- (+) Première famille, mesurée le 6 décembre 2026 : formulaires et actions. Elle couvre `Button` et ses variantes, `Input`, `Textarea`, `Label`, `Checkbox`, `Select`, `Switch`, `Slider`, `InputOTP`, `Form`, `FormField`, `FormDescription`, `RadioGroup`, `Toggle` et `ToggleGroup`.
  - 71 sélecteurs retirés de `primitives.css` et 2 de `styles.css` ; 24 réécrits en `data-slot`.
  - Il reste 137 classes `ob-*` sur 165.
- (+) Deuxième famille, mesurée le 6 décembre 2026 : retours.
  - `Alert` (avec `data-tone`) et `Badge` (avec `data-tone`) ; `noticeClass` est exporté pour les quatre avis d'erreur que l'application dessine encore en élément simple.
  - Ces quatre avis portaient `ob-notice--error`, une classe qu'aucune règle ne définissait : ils restent sans teinte, à l'identique. Les passer en `danger` est un changement visible, laissé au propriétaire.
  - 12 sélecteurs retirés de `primitives.css` ; 5 réécrits dans `styles.css` (`[data-slot="badge"]`, `[data-tone="…"]`). Il reste 126 classes `ob-*`.
- (+) Troisième famille, mesurée le 10 décembre 2026 : surfaces.
  - `Card`, `Separator`, `Skeleton` (et les lignes d'`AppLoadingState`, par `skeletonClass`), `AspectRatio`, `Avatar`, `ScrollArea`, `Image` et `Progress`. Chacune porte `data-slot` ; `AspectRatio` garde `data-ratio`, `ScrollArea` `data-axis`, et `Avatar` pose `data-size`.
  - Aucune route de l'Admin UI ni du portail ne rend ces primitives : leur preuve est la planche du point 6, et les routes vérifient que rien d'autre ne bouge.
  - 24 règles retirées de `primitives.css` ; deux listes de sélecteurs réduites aux classes qui restent (`.ob-resizable:focus-visible`, et la liste `forced-colors` de `.ob-chart`, `.ob-resizable`, `.ob-calendar`). Aucune règle de `styles.css` ne les visait. Il reste 112 classes `ob-*`.
  - `box-shadow: var(--ob-shadow-sm)` s'écrit `[box-shadow:var(--ob-shadow-sm)]`, pas `shadow-sm` : l'utilitaire de Tailwind compile en `box-shadow: var(--tw-inset-shadow), var(--tw-inset-ring-shadow), var(--tw-ring-offset-shadow), var(--tw-ring-shadow), var(--tw-shadow)` (mesuré), et la valeur calculée changerait.
  - La CSS construite de l'Admin UI passe de 158,70 à 158,06 ko (celle du portail de 159,53 à 158,90 ko).
  - Banc : 0 écart. Planche : 153 éléments par relevé, 604 couples élément-état par mode ; 400 écarts sur `--tw-*`, ignorés, aucun sur `font-weight` ni `border-style`. Routes de l'Admin UI, API simulée : 96 relevés et 27 300 éléments au repos, 9 342 couples élément-état. Moitié statique, Admin UI et portail : 28 règles retirées, 48 ajoutées, ordre commun identique.
  - Contre-épreuves : le poids de l'avatar passé de 650 à 600 donne 2 036 écarts à la planche ; cinq mutations des primitives font chacune échouer une garde, dont une faute préfixe (`bg-surfac`), qui passait avant que la garde exige le sélecteur entier.
  - Non couvert : le portail en navigateur (moitié statique seule) ; les écrans avec données, l'API simulée ne servant que la connexion et des erreurs.
- (+) Banc : 0 écart.
  - Au repos : 69 relevés et 14 877 éléments pour l'Admin UI, 21 relevés et 1 207 éléments pour le portail.
  - En états forcés : 7 767 et 1 035 couples élément-état.
  - Le seul réordonnancement des feuilles, avant toute migration, donnait déjà 0 écart.
- (+) Contre-épreuves :
  - remplacer le fond de survol du bouton fait sortir 68 écarts au banc des états ;
  - trois mutations font chacune échouer un test : retirer l'exception de l'interligne, retirer un nom du thème, introduire une faute dans un utilitaire.
- (+) `make ui-test ui-build` est vert : 413 tests pour l'Admin UI, 187 pour le portail.
- (−) Un appelant qui passe une classe d'application (pas un utilitaire) à une primitive dépend encore de l'ordre des feuilles, comme avant.
- (−) Les chaînes d'utilitaires sont longues : jusqu'à 30 classes pour `Button`. Les valeurs hors échelle restent arbitraires (`min-h-[2.5rem]`) pour garder le rendu à l'identique. Les ramener sur l'échelle des tokens est un changement visible, pour un autre ADR.
- (−) La CSS construite grossit d'environ 0,4 % (159 288 → 159 907 octets pour l'Admin UI) : utilitaires et règles d'application coexistent jusqu'à la fin de la migration.
- (−) Non couvert par le banc :
  - le second facteur, que les données de test n'atteignent pas ;
  - l'état `:disabled` des contrôles qui ne sont jamais désactivés sur ces écrans ;
  - `aria-invalid` hors des formulaires montrés ;
  - les primitives absentes de ces écrans, comme `Slider` ou `RadioGroup` horizontal.

  Leur équivalence repose sur la conversion règle par règle, et sur le test qui compile chaque classe.

**Alternatives envisagées**

- **Utilitaires après `styles.css`, comme pour `auth-ui`** : écarté. Chaque raffinement d'application d'une primitive perdrait contre elle.
- **`@layer` CSS pour ranger primitives et application** : écarté. Les règles hors couche l'emportent sur toutes les couches, quel que soit l'ordre. Il faudrait ranger les 4 000 lignes de `styles.css` d'un coup.
- **Une classe sémantique par primitive (`@apply` dans une feuille)** : écarté. Ce serait renommer `ob-button`, pas le remplacer ; la demande est d'utiliser les classes de Tailwind.
- **`cn` sans `tailwind-merge`** (simple concaténation) : écarté. L'ordre de sortie de Tailwind, pas celui de la classe, déciderait entre `px-[0.85rem]` et le `px-1` de l'appelant.
- **Tout migrer d'un bloc** : écarté, comme dans ADR-0166 : une famille par pull request, chacune à zéro écart.

**Note du 10 décembre 2026 (famille 4, superpositions)** — Quatrième famille, mesurée le 10 décembre 2026 :
- `Dialog`, `AlertDialog`, `Sheet`, `Drawer`, `Popover`, `HoverCard`, `Tooltip`, `DropdownMenu`, `ContextMenu` et `Menubar` sont écrits en utilitaires, dans `@openbastion/ui` (`lib/overlay-classes.ts`). `data-slot` : `dialog-overlay`, `dialog-content`, `dialog-title`, `dialog-description`, `popover-content` (aussi pour `HoverCard`), `tooltip-content`, `menu-content`, `menu-item`, `menu-label`, `menu-separator`.
- Décision 3, appliquée : `AlertDialog`, `Sheet` et `Drawer` sont un `DialogContent`. Ils gardent `data-slot="dialog-content"` et se distinguent par `data-variant` (`alert`, `sheet`, `drawer`) ; le sheet garde `data-side`. La règle d'application `.simulated-drawer.ob-sheet-content[data-side="right"]` devient `.simulated-drawer[data-variant="sheet"][data-side="right"]`, à la même spécificité (0,3,0).
- `ob-context-menu-trigger`, `ob-menubar` et `ob-menubar-trigger` restent : ils relèvent de la navigation. 13 classes et 24 règles retirées de `primitives.css` ; il reste 99 classes `ob-*`.
- **Complément à la décision 4, trouvé par le banc** : un ajustement `forced-colors` vivait dans `primitives.css`, avant les utilitaires. L'utilitaire d'un appelant l'emportait donc aussi en couleurs forcées. Écrit en utilitaire, l'ajustement sort après (Tailwind range les variantes après les utilitaires simples), et `tailwind-merge` garde les deux classes, de variantes différentes. Au premier passage, le voile d'un appelant (`opacity-[0.5]`) passait à 0,8 en couleurs forcées : 5 écarts. Désormais :
  - `cn` retire l'ajustement `forced-colors:` d'une primitive quand une classe plus tardive le remplacerait sans le préfixe ; c'est `tailwind-merge` qui en juge. Mesuré : `border-danger` fait tomber `forced-colors:border-[color:CanvasText]`, `border-l-edge` le garde, `accent-[red]` fait tomber `forced-colors:accent-[Highlight]` ;
  - pour que `tailwind-merge` reconnaisse la propriété, les ajustements s'écrivent en utilitaires typés : `forced-colors:border-[color:CanvasText]`, et non `forced-colors:[border-color:CanvasText]`. La déclaration produite est la même ; ceux des familles 1 à 3 sont réécrits ainsi.
- **Planche par cas** : `overlays.html?case=…`. Une superposition modale ferme la superposition non modale voisine : chaque cas est donc ouvert seul, et tout le `body` est relevé, portails compris. 19 cas : dialogue, avec un utilitaire de l'appelant, avec une classe d'application ; alerte, confirmation ; sheet des quatre côtés ; tiroir simulé ; drawer ; popover ; hover card ; tooltip ; menu, avec un élément mis en évidence, avec un utilitaire de l'appelant ; menu contextuel ; barre de menus.
- Banc : 0 écart.
  - Planche des superpositions : 4 952 relevés d'éléments, au repos et en états forcés, en clair, en sombre, à 700 px et en `forced-colors`. Référence contre elle-même : 0 écart ; avant contre après : 0 écart, avec 6 684 écarts sur `--tw-*`, ignorés.
  - Planche des surfaces, repassée pour la réécriture des ajustements : 7 752 relevés d'éléments, 0 écart (7 752 sur `--tw-*`, ignorés : `--tw-outline-style`, que Tailwind enregistre pour `outline-[color:Highlight]`, apparaît sur chaque élément).
  - Routes de l'Admin UI : 96 relevés et 27 300 éléments au repos, 9 342 couples élément-état ; 0 écart, avec 94 287 écarts sur `--tw-outline-style`, ignorés. Aucune route n'ouvre de superposition : elles vérifient que rien d'autre ne bouge.
  - Moitié statique, Admin UI et portail : 30 règles retirées et 60 ajoutées, ordre commun identique. Les retirées sont 25 règles des superpositions, les 3 anciennes formes des ajustements, la règle du tiroir simulé, et le bloc `@layer properties`. Ce bloc est la solution de repli de Tailwind pour les navigateurs sans `@property`, inerte dans Chrome.
- Contre-épreuves :
  - au banc, le fond de l'élément de menu mis en évidence remplacé donne 27 écarts ; une faute dans une valeur arbitraire (`text-[0.86rm]`) en donne 2 436 ;
  - aux gardes, cinq mutations font chacune échouer un test : `data-slot` retiré du popover, `data-variant` retiré du drawer, ordre de `cn` inversé dans `DialogContent` et dans `AlertDialog`, `cn` sans l'arbitrage `forced-colors`.
  - Limite : la garde qui compile chaque classe ne voit pas une faute dans une valeur arbitraire : `text-[0.86rm]` compile, en une déclaration que le navigateur rejette. Une valeur modifiée mais valide (`z-[1002]`) ne la fait pas échouer non plus. Seul le banc les voit.
- La CSS construite de l'Admin UI passe de 157,95 à 157,55 ko, et celle du portail de 158,90 à 158,50 ko, mesurées sur des constructions sans planche.
- `make ui-test ui-build` est vert : 462 tests pour l'Admin UI, 264 pour le portail.
- Non couvert : le portail en navigateur, vu par la moitié statique seule ; les écrans avec données.

**Note du 10 décembre 2026 (famille 5, navigation)** — Cinquième famille, mesurée le 10 décembre 2026 :
- `Accordion`, `Collapsible`, `Breadcrumb`, `Tabs`, `Menubar` (racine et déclencheurs), `NavigationMenu`, le déclencheur de `ContextMenu`, `Sidebar`, `Pagination` et `Command` sont écrits en utilitaires, dans `@openbastion/ui` (`lib/navigation-classes.ts`). Chaque partie porte `data-slot` (`tabs-trigger`, `sidebar-menu-button`, `command-item`…).
- Huit classes rendues sans aucune règle ne le sont plus : `ob-breadcrumb`, `ob-breadcrumb-item`, `ob-navigation-menu`, `ob-navigation-menu-item`, `ob-pagination`, `ob-pagination-item`, `ob-sidebar-menu-item` et `ob-context-menu-trigger`. Leur `data-slot` les remplace. `SidebarMenuLink` portait la classe du bouton ; il porte ses utilitaires et `data-slot="sidebar-menu-link"`.
- Deux règles atteignent un descendant : elles restent dans `primitives.css`, réécrites par attribut, à la spécificité des règles qu'elles remplacent. La première est le viewport de Radix sous `[data-slot="navigation-menu-viewport"]` (0,2,0). La seconde masque le libellé de groupe d'une barre latérale repliée (0,3,0).
- Les cinq règles d'application `.reference-tabs .ob-tabs-*` visent `[data-slot="tabs-*"]`, à la même spécificité.
- 41 classes retirées des feuilles, et la section 02.8 de `primitives.css` (52 règles, 2 blocs `@media`). Il reste 58 classes `ob-*`.
- **Trois conversions, mesurées en compilant** :
  - Tailwind range les propriétés arbitraires par nom de classe. `[border-bottom:…]` sortirait avant `[border:0]`, qui l'effacerait. `border-0`, lui, laisse le style à `solid` (`var(--tw-border-style)`), là où `border: 0` le mettait à `none`. Un `border: 0` seul s'écrit donc `[border:0]`. Suivi d'un côté (onglet, séparateur de commande), il s'écrit en trois propriétés qui ne se concurrencent pas : `[border-width:0_0_2px] [border-style:none_none_solid] [border-color:currentcolor_currentcolor_transparent]`. Une garde le vérifie.
  - `max-md:` compile en `(width < 48rem)` ; `@media (max-width: 48rem)` incluait la borne. La variante est donc `[@media(max-width:48rem)]:`.
  - `:hover` s'écrit `[&:hover]:`, comme pour la famille 1 : `hover:` est enveloppé dans `@media (hover: hover)`.
- **Trouvé par le banc, à 700 px** : la barre latérale gardait 256 px au lieu de 288, et la barre de menus ne passait plus à la ligne. La variante était jointe par interpolation (`${narrow}flex-wrap`). La garde de compilation passait, car elle donne à Tailwind chaque classe rendue entière. La construction, elle, scanne les sources, où la classe n'apparaît jamais entière : elle n'était pas produite. Les classes sont désormais écrites en entier. Une garde de plus compile l'entrée réelle de l'application, que Tailwind scanne comme à la construction, et exige chaque classe rendue ; remettre l'interpolation la fait échouer.
- **Trouvé ensuite par le banc, à 700 px** : la largeur d'un appelant (`w-[20rem]`) cédait devant `[@media(max-width:48rem)]:w-[…]` de la barre latérale. C'est le cas du voile de la famille 4, sous une autre condition `@media`. L'arbitrage de `cn` (complément à la décision 4) couvre donc toutes les variantes qui n'ajoutent qu'une condition `@media` : `forced-colors:`, `motion-reduce:` et `[@media(…)]:`. `data-collapsed:w-[4rem]` reste : à (0,2,0), il l'emportait déjà sur l'utilitaire de l'appelant. Aucune classe composée après un `motion-reduce:` ne pose aujourd'hui la même propriété (`transition`, `transform`, `scroll-behavior`) : l'extension n'y change rien. Le banc n'émule pas `prefers-reduced-motion`.
- Le minifieur réunit les ajustements `forced-colors` de même déclaration en une liste de sélecteurs. La moitié statique voit donc l'ajustement de l'élément de menu retiré puis ajouté : la déclaration et la place sont les mêmes.
- Banc : 0 écart.
  - Planche de navigation, 22 cas (chaque primitive seule, avec un utilitaire de l'appelant, onglets sous `.reference-tabs`, barre latérale des deux côtés et repliée, commande filtrée et sans résultat) : 18 940 relevés d'éléments. Référence contre elle-même 0 écart ; avant contre après 0 écart, avec 11 996 écarts sur `--tw-*`, ignorés.
  - Routes de l'Admin UI : 96 relevés et 27 300 éléments au repos, 9 342 couples élément-état ; 0 écart, avec 6 324 écarts sur `--tw-*`, ignorés. Les routes rendent les onglets (sessions, comptes, audit, réglages), la barre latérale et le fil d'Ariane.
  - Moitié statique : Admin UI 61 règles retirées et 70 ajoutées, portail 61 et 71, ordre commun identique.
- Contre-épreuves :
  - au banc, la bordure de l'onglet actif passée de `accent` à `edge` donne 172 écarts ; les deux premiers passages, avant chaque correction, en donnaient 214, puis ceux de la largeur de l'appelant ;
  - aux gardes, sept mutations font chacune échouer un test : `data-slot` retiré d'un onglet ou du séparateur du fil d'Ariane, faute dans un nom du thème, deux shorthands concurrents pour la bordure de l'onglet, une classe `ob-*` laissée sur le lien de barre latérale, la variante `@media` de nouveau interpolée, `cn` sans `[@media(…)]:`.
- La CSS construite de l'Admin UI passe de 157,55 à 154,59 ko, et celle du portail de 158,50 à 155,52 ko.
- `make ui-test ui-build` est vert : 465 tests pour l'Admin UI, 264 pour le portail.
- Non couvert : la borne exacte de 48rem (le banc mesure à 700 et 1 280 px) ; le portail en navigateur ; les écrans avec données.

**Note du 10 décembre 2026 (famille 6, contenu, notifications et tables)** — Sixième famille, mesurée le 10 décembre 2026 :
- `Calendar`, `Carousel`, `Chart`, `Resizable`, `Toaster`, `Toast` et `Table` (conteneur, table, en-tête, corps, pied, rangée, cellules, légende) sont écrits en utilitaires, dans `@openbastion/ui` (`lib/content-classes.ts`). Chaque partie porte `data-slot` (`toast-close`, `chart-bar`, `table-cell`…).
- Trois classes rendues sans aucune règle propre ne le sont plus : `ob-table-header`, `ob-table-body` et `ob-table-row`. Leur `data-slot` les remplace.
- Cinq règles atteignent un descendant. Elles restent dans `primitives.css`, réécrites par attribut, à la spécificité des règles qu'elles remplacent :
  - la légende, son texte secondaire et le dessin d'un graphique, sous `[data-slot="chart"]` ;
  - les cellules de la dernière rangée, `[data-slot="table-row"]:last-child [data-slot="table-cell"]` (0,3,0) ;
  - la rangée de corps sous le pointeur, `[data-slot="table-body"] [data-slot="table-row"]:hover` (0,3,0).
- 25 classes retirées des feuilles, et les sections 02.9 à 02.11 de `primitives.css` (78 règles, dont celles de 4 blocs `@media`). Il reste 33 classes `ob-*`. Elles sont portées par le shell et les composants applicatifs de `@openbastion/ui` (`AppPage`, `AppConfirmDialog`, `AppLoadingState`…) et par les écrans (`ob-data-table`, `ob-stat-card`, `ob-filter-bar`…). Les composants de `components/` n'en portent plus.
- **Trois conversions, mesurées en compilant** :
  - La bordure du toast (`border: 1px solid …; border-left: 3px solid …`) s'écrit `border border-edge border-l-[3px] border-l-accent`. Tailwind écrit le côté après la bordure entière. `tailwind-merge` laisse la couleur de bordure d'un appelant remplacer les deux, comme la cascade le faisait. Une garde le vérifie.
  - Un toaster centré garde `[transform:translateX(-50%)]` : les utilitaires de translation de Tailwind posent `translate`, une autre propriété.
  - Les 13 pas de `Resizable` s'écrivent en une classe par largeur et une par hauteur, en entier pour le scanner. La variante `[&:is([data-axis=horizontal],[data-axis=both])]` reprend la liste d'axes de la règle à sa spécificité : `.ob-resizable[data-axis][data-size]` était à (0,3,0), chaque classe l'est aussi. Le pas l'emporte donc toujours sur la largeur d'un appelant, comme avant. Une garde le vérifie, et la garde de scan échoue si les pas sont de nouveau produits par une boucle.
- **Constaté en compilant** : Tailwind lit aussi les commentaires. Un utilitaire nommé dans un commentaire de `content-classes.ts` était produit, avec ses variables de repli dans `@layer properties` ; le commentaire est reformulé. Les noms de `data-slot` `table-cell`, `table-row` et `table-caption` sont aussi des utilitaires `display`. Tailwind les produit, mais aucune classe de ce nom n'est portée.
- **Conservé tel quel** : en couleurs forcées, la règle d'origine posait `fill` et `stroke` sur les deux marques. La ligne, dessinée `fill="none"`, y est remplie. La conversion garde ce rendu ; le corriger est un changement visible, hors de cette famille.
- Banc : 0 écart.
  - Planche de contenu, 25 cas, dans les quatre modes et à 500 px pour les toasters, la table et le carrousel. Les cas : chaque primitive seule et avec des utilitaires d'un appelant, les six positions du toaster, les quatre variantes du toast, `Resizable` aux pas 0, 2, 3, 7 et 12 sur chaque axe, un graphique en barres, en ligne et à une valeur, le carrousel au début, au milieu en boucle, à la fin et vide. Au total, 20 570 relevés d'éléments : avant contre après 0 écart, avec 72 527 écarts sur `--tw-*`, ignorés.
  - Le mode à 500 px passe sous la borne de 36rem du toaster.
  - Moitié statique : l'Admin UI retire 78 règles et en ajoute 90, le portail en retire 78 et en ajoute 88. L'ordre commun est identique. Les seules règles retirées sont les `ob-*` de la famille. Les ajouts sont les utilitaires, les cinq règles par attribut et quelques classes que l'application trouve dans les tests.
  - Routes de l'Admin UI, en non-régression : 96 relevés et 27 300 éléments au repos, 9 342 couples élément-état ; 0 écart sur 94 287 relevés.
  - L'Admin UI ne rend aucune de ces primitives. Le portail rend `Table` dans quatre écrans (activité, appareils, sessions, ressources), sans utilitaire d'appelant, et `portal.css` ne vise aucun élément de table : la planche « table » reproduit leur structure.
- Contre-épreuves :
  - au banc, la règle de la dernière rangée retirée donne 15 208 écarts ;
  - aux gardes, cinq mutations font chacune échouer un test : `data-slot` retiré du toast, faute dans un nom du thème, pas de `Resizable` produits par une boucle, bordure du toast en deux shorthands, classe `ob-*` laissée sur une cellule.
- La CSS construite (même construction, sans planche) grossit : l'Admin UI passe de 154,57 à 155,27 ko, le portail de 155,52 à 156,16 ko. Les 26 sélecteurs des pas de `Resizable` sont plus longs que les règles qu'ils remplacent.
- `make ui-test ui-build` est vert : 467 tests pour l'Admin UI, 264 pour le portail.
- Non couvert : le portail en navigateur avec données ; `prefers-reduced-motion`, que le banc n'émule pas.

**Note du 10 décembre 2026 (famille 7, cadre de page et classes partagées)** — Septième famille, mesurée le 10 décembre 2026 :
- Le cadre d'un écran est écrit en utilitaires, dans `@openbastion/ui` (`lib/page-classes.ts`) : la page, son en-tête, la ligne du titre et des actions, le sous-titre, les consignes et leur repli. S'y ajoutent les classes que les écrans partagent avec lui : consigne, actions de formulaire, texte masqué. `AppPage` et l'`AdminPage` de l'Admin UI portent `data-slot` sur chaque partie (`page`, `page-header`, `page-heading`, `page-actions`, `page-hints`, `page-subtitle`, `hint`). `AppConfirmDialog`, `AppLoadingState` et `AppCapabilityButton` n'ont plus de classe `ob-*`. Le paquet `@openbastion/ui` n'en porte plus aucune.
- Les classes sont exportées pour les écrans, comme `noticeClass` : `pageClass`, `pageHeaderClass`, `pageHeadingClass`, `pageActionsClass`, `pageHintsClass`, `pageSubtitleClass`, `hintClass`, `formActionsClass` et `visuallyHiddenClass`. 27 fichiers de l'Admin UI les utilisent.
- Une consigne porte `data-slot="hint"` partout où elle est rendue. Les règles qui l'atteignent de l'extérieur la sélectionnent par attribut : son `code`, une page de tableau de bord, un choix d'écran.
- Six classes `ob-*` retirées : `ob-page`, `ob-page-header`, `ob-page-subtitle`, `ob-hint`, `ob-form-actions` et `ob-visually-hidden`. `ob-gated-action` n'avait aucune règle : son `data-slot` la remplace. S'y ajoutent trois classes de `styles.css` : `page-heading`, `page-actions` et `page-hints`. Il reste 27 classes `ob-*`, toutes portées par les écrans (`ob-data-table`, `ob-stat-card`, `ob-filter-bar`…).
- Les règles qui atteignent un descendant ou dépendent du contexte sont réécrites par attribut, à la spécificité des règles qu'elles remplacent. Les sept règles `.ob-page:has(…)` du tableau de bord et des écrans de référence en font partie, ainsi que `.screen-choice .ob-hint`, le `code` d'une consigne et le résumé du repli de consignes (trois règles).
- **Constaté en compilant** : `sr-only`, l'utilitaire de Tailwind pour le texte masqué, pose `clip-path: inset(50%)` et `border-width: 0`. La règle remplacée posait `clip: rect(0,0,0,0)` et `border: 0`. `visuallyHiddenClass` reprend la règle mot pour mot. Le commentaire qui l'explique ne nomme pas l'utilitaire : le scanner lit les commentaires (famille 6).
- `.ob-page-subtitle` et les trois classes de titre étaient dans `styles.css`, après les utilitaires. Devenues utilitaires, elles passent avant. Aucune autre règle de `styles.css` ne vise ces éléments à spécificité égale : la cascade ne change pas, et le banc le confirme.
- **Une garde de plus** lit les sources des deux applications et de `@openbastion/ui`. Elle exige `data-slot="hint"` sur chaque balise qui porte `hintClass`, et refuse toute classe `ob-*` convertie restée dans une source.
- Banc : 0 écart.
  - Planche de page, 11 cas : `AppPage` avec une consigne, trois consignes fermées puis ouvertes, sous un tableau de bord, sous des indicateurs de référence, avec des utilitaires d'un appelant ; un choix d'écran ; des consignes, actions et textes masqués posés par un écran ; le dialogue de confirmation avec erreur ; le chargement ; l'action conditionnée. Au total, 6 972 relevés d'éléments, 0 écart (384 sur `--tw-*`, ignorés).
  - Moitié statique : 22 règles retirées et 21 ajoutées, dans l'Admin UI comme dans le portail, ordre commun identique.
  - Routes de l'Admin UI : 96 relevés et 27 300 éléments au repos, 9 342 couples élément-état ; 0 écart sur 94 287 relevés (273 sur `--tw-*`, ignorés). Chaque écran y rend `AdminPage` ; le tableau de bord et les écrans de référence y sont, et la capture à 700 px place la ligne de titre sous la borne de 760 px.
- Contre-épreuves :
  - au banc, les consignes d'un écran privées de `data-slot` donnent 3 672 écarts ;
  - aux gardes, cinq mutations font chacune échouer un test : une consigne d'écran sans `data-slot`, une faute dans un nom du thème, `ob-hint` laissée dans un écran, `data-slot` retiré du repli de consignes, la variante `@media` de la ligne de titre jointe par interpolation.
- La CSS construite baisse : l'Admin UI passe de 155,27 à 155,04 ko, le portail de 156,16 à 155,94 ko.
- `make ui-test ui-build` est vert : 468 tests pour l'Admin UI, 264 pour le portail.

**Note du 10 décembre 2026 (famille 8, surfaces, formulaires, panneaux et indicateurs)** — Huitième famille, mesurée le 10 décembre 2026 :
- Les classes des sections 02.2 et 02.3 de `primitives.css` sont écrites en utilitaires dans `@openbastion/ui` (`lib/screen-classes.ts`) : surface, carte et champs de formulaire, pagination, panneau, grille et carte d'indicateurs (libellé, valeur, total, détail), état vide, note, titre de section. Elles sont exportées pour les écrans, comme `hintClass`. 16 écrans de l'Admin UI, `FormCard`, `Pager` et 7 écrans du portail les utilisent.
- Une partie qu'une règle atteint de l'extérieur porte `data-slot` partout où elle est rendue : l'état vide (un historique de sessions, un panneau de référence), la pagination et le titre de section (la carte des commandes). Ces règles restent dans `styles.css` et la sélectionnent par attribut, à la spécificité des règles qu'elles remplacent.
- **Exception : les champs de formulaire.** Un champ `.wide` occupe toute la ligne des champs. Or les champs peuvent être un `Form`, qui pose son propre `data-slot="form"`. Une règle par attribut ne l'atteindrait plus : la planche l'a montré (un champ large dans un `Form` revenait à une colonne). La règle devient une variante de la classe des champs, `[&_.wide]:col-[1/-1]`. Sa spécificité est (0,2,0), celle de la règle remplacée, et elle tient aussi sur un `Form`.
- **Constaté en compilant :**
  - Sur un `Form`, l'utilitaire `gap-4` du composant passait après `.ob-form-card` et `.ob-form-fields`, et l'emportait. Avec `cn`, la classe de l'appelant l'emporterait. Un `Form` qui porte ces classes garde donc `gap-4` après elles : `FormCard` et les trois formulaires de la hiérarchie d'approbation.
  - `content-start` de Tailwind ne pose pas `align-content: start` : la planche l'a montré. La carte d'indicateur écrit la propriété telle quelle, comme `Form`.
  - Le bloc `forced-colors` de la section 02.4 posait `border-color: CanvasText` sur la surface, la carte d'indicateur, l'état vide, la note et la pagination. Leurs classes portent la variante.
- La carte de formulaire de la demande d'accès (`.request-access-dialog .ob-form-card`) est sélectionnée par `[data-slot="form"]` : le dialogue ne contient qu'un formulaire, celui de la carte.
- Règles retirées sans remplaçant, car aucune source ne les rend : `.ob-stat-unavailable`, `button.ob-stat-card`, `.ob-stat-card-action` (survol et focus) et `.session-request-disclosure .ob-form-card`.
- Seize classes `ob-*` retirées. Il en reste 11, celles des tables de données, des filtres et des vues enregistrées (section 02.4). `ob-stat-link`, `ob-filter-count` et `ob-filter-grid` n'ont aucun usage dans les sources.
- **Gardes :**
  - La garde des sources exige `data-slot` sur l'état vide, la pagination et le titre de section, comme sur la consigne. Elle refuse les classes converties.
  - Trois tests de plus : la bordure en couleurs forcées des cinq classes concernées, le `gap` du `Form` conservé, la variante du champ large compilée à (0,2,0).
  - Les classes des écrans sont rendues dans les tests de compilation et de balayage.
- Banc : 0 écart.
  - Planche des écrans, 12 cas : panneau, panneau nommé, surface, panneau de référence, historique, carte des commandes, pagination, carte de formulaire seule et dans le dialogue de demande, champs dans un `div` et dans un `Form`, indicateurs avec note et limites. Au total, 10 960 relevés d'éléments, 0 écart (1 812 sur `--tw-*`, ignorés).
  - Moitié statique : 28 règles retirées et 26 ajoutées, dans l'Admin UI comme dans le portail, ordre commun identique.
  - Routes de l'Admin UI : 96 relevés et 27 300 éléments au repos, 9 342 couples élément-état ; 0 écart sur 94 287 relevés (44 sur `--tw-*`, ignorés). Les écrans y rendent leurs états sans données : chargement, vide, erreur, permission requise.
- Contre-épreuves :
  - au banc, les parties privées de `data-slot` donnent 5 142 écarts ;
  - aux gardes, sept mutations font chacune échouer un test : un état vide sans `data-slot`, `ob-empty-state` laissée, une note sans couleurs forcées, `FormCard` sans le `gap` du `Form`, les champs sans la variante du champ large, une faute dans un nom du thème, une pagination sans `data-slot`.
- La CSS construite baisse : de 155,04 à 153,48 ko pour l'Admin UI, de 155,94 à 154,37 ko pour le portail.
- `make ui-test ui-build` est vert : 471 tests pour l'Admin UI, 264 pour le portail.

**Note du 10 décembre 2026 (famille 9, tables de données, filtres, vues enregistrées et listes de détails)** — Neuvième famille, mesurée le 10 décembre 2026 :
- Les classes de la section 02.4 de `primitives.css` sont écrites en utilitaires dans `@openbastion/ui` (`lib/data-classes.ts`) et exportées pour les écrans : conteneur et table de données, barre de filtres et son aide, vues enregistrées et leur formulaire, liste de détails. 12 écrans de l'Admin UI les utilisent.
- Ce que les règles atteignent de l'extérieur reste dans `primitives.css`, réécrit par attribut, à la spécificité des règles remplacées. Ce sont les cellules, la légende et le `code` d'une table, la cellule d'actions, les champs d'une barre de filtres et des vues enregistrées, les termes et définitions d'une liste de détails. La table, la barre, les vues et la liste portent donc `data-slot` partout où elles sont rendues. La cellule d'actions n'a pas de classe : seul son `data-slot="table-actions"` la désigne. Les trois règles contextuelles de `styles.css` (détail d'une session en direct, actions d'une table de comptes, d'une table de sessions simulées) la sélectionnent aussi par attribut.
- **Exception : le formulaire d'une vue enregistrée.** C'est un `Form`, qui pose son propre `data-slot`. Ses règles de descendants (libellé, champ, boutons) deviennent des variantes de sa classe (`[&_label]:flex-1`…), comme le champ large de la famille 8. Son `grid` et son `gap-4` passaient après la règle remplacée et l'emportaient : ils restent après la classe, et une garde l'exige.
- **Constaté en compilant :** `items-end` de Tailwind ne pose pas `align-items: end` mais `flow-end`, comme `content-start` (famille 8). La planche l'a montré : 276 écarts. Les vues enregistrées écrivent la propriété telle quelle.
- **Régression de la famille 7, corrigée ici.** `ScreenView` (`@openbastion/screen`, rendu par l'Admin UI et par le portail) portait encore `ob-hint` et `ob-form-actions`, dont les règles avaient été retirées. Sur un écran distant, les consignes et les barres d'actions n'avaient donc plus de style depuis la famille 7 : ni largeur bornée, ni couleur tertiaire, ni boutons alignés à droite. La garde des sources ne lisait pas `packages/screen`. Elle lit désormais aussi `packages/screen/src` et `packages/auth-ui/src`, et ignore un homonyme local (`auth-ui` a son propre `hintClass`). Elle a échoué sur `ScreenView` avant le correctif. `ScreenView` importe `hintClass` et `formActionsClass`, et pose `data-slot="hint"`.
- Retirées sans remplaçant, faute d'usage dans les sources : `ob-filter-grid` et `ob-filter-count` dans `primitives.css`, et la règle `.ob-stat-link` dans `styles.css`. **Plus aucune classe `ob-*` n'a de règle.** Dans les sources, il reste `ob-muted` (33 emplois) : aucune règle ne l'a jamais définie, l'historique le montre. Elle est sans effet et reste en place. La retirer ou lui donner une teinte est un choix visible du propriétaire.
- **Gardes :**
  - la garde des sources exige `data-slot` sur la table, la barre de filtres, les vues et la liste de détails, refuse les classes converties, et exige `grid gap-4` après chaque emploi de la classe du formulaire des vues ;
  - le test des couleurs forcées couvre la barre de filtres et la liste de détails ;
  - un test compile la classe du formulaire des vues : ses variantes atteignent le libellé, le champ et les boutons, et `cn` garde `grid`, `gap-4` et l'alignement.
- Banc : 0 écart.
  - Planche des données, 9 cas : table, table de comptes, de sessions simulées, sans classe, sans légende ni actions, barre de filtres avec et sans contexte, liste de détails seule et en direct. Ils sont mesurés en cinq modes : clair, sombre et couleurs forcées à 1 280 px, clair à 700 et 500 px. Au total, 23 202 relevés, 0 écart.
  - Cas de l'écran distant : actions, consignes avec `code`, collage et presse-papiers, mesurés dans les mêmes cinq modes. La référence remet les trois règles d'origine. Au total, 1 147 relevés, 0 écart.
  - Moitié statique : 38 règles retirées et 40 ajoutées, dans l'Admin UI comme dans le portail, ordre commun identique.
  - Routes de l'Admin UI : 0 écart sur 94 287 relevés. Les tables y sont rendues sans lignes : l'API simulée ne sert pas de données.
- Contre-épreuves :
  - au banc, les parties privées de `data-slot` donnent 50 146 écarts sur 4 cas en 2 modes, et les consignes de l'écran distant sans `data-slot` en donnent 1 444 ;
  - aux gardes, sept mutations font chacune échouer un test : une table sans `data-slot` (dans la planche et dans la table des comptes), une barre de filtres sans couleurs forcées, le formulaire des vues sans `grid gap-4` (deux formes), `[&_label]:grow` à la place de `flex-1`, `ob-detail-list` remise dans un écran, une faute dans un nom du thème. Le retour de `ob-hint` dans `ScreenView` fait aussi échouer la garde.
- La CSS construite baisse : de 153,48 à 153,13 ko pour l'Admin UI, de 154,37 à 154,02 ko pour le portail.
- `make ui-test ui-build` est vert : 472 tests pour l'Admin UI, 264 pour le portail.

**Note du 11 décembre 2026 (famille 10, règles mortes de `styles.css`)** — Dixième incrément, mesuré le 11 décembre 2026. Avant de migrer les classes applicatives de `styles.css`, il retire celles qu'aucune source ne rend, pour ne pas migrer du code mort :
- Un inventaire des sélecteurs (classes de chaque sélecteur, hors `:not(…)` et hors `@keyframes`) comparé aux sources (`.ts`, `.tsx`, `.js`, `.jsx` hors tests, et les deux `index.html`) trouve 22 classes de `styles.css` qu'aucune source ne nomme : la barre de filtres des comptes d'avant la famille 9 (`account-filter-chip`, `-context`, `-join`, `-search`, `-toolbar`, `-where`), l'ancienne marque (`brand-name`, `brand-tag`), `card-head`, l'ancienne confirmation (`confirm-backdrop`, `confirm-dialog`, et son `@keyframes confirm-enter`), `overview-guidance`, `preferences-trigger`, `session-chip`, `session-request-disclosure`, les anciens titres et notes de la barre latérale (`sidebar-heading`, `-heading-label`, `-resource-note`, `-status-label`), l'ancien bouton de thème (`theme-toggle`, `-label`) et `user-menu`.
- Une classe composée dans une source (`` `reference-state--${tone}` ``, `` `dashboard-metric-${tone}` ``…) n'est pas morte : le préfixe qui précède `${` couvre toutes les classes qui commencent par lui. Quatre familles de règles sont ainsi gardées.
- Retrait : 42 règles entières, 14 listes de sélecteurs raccourcies (seul le sélecteur mort part, le reste de la règle est intact), le `@keyframes confirm-enter` et le `@media (prefers-reduced-motion: no-preference)` qui ne contenait plus que lui. `styles.css` passe de 3 626 à 3 388 lignes. `primitives.css` et `portal.css` n'ont aucun sélecteur mort.
- **Garde :** `web/admin-ui/src/shared/styles-dead-selectors.test.ts` refuse tout sélecteur de `styles.css`, `primitives.css` et `portal.css` dont une classe n'est rendue par aucune source. Un second test fixe le contrat sur un exemple : préfixe dynamique, `:not(…)`, frontière de mot, `@keyframes`.
- Mesures :
  - Moitié statique : 58 règles retirées et 14 ajoutées (les listes raccourcies), ordre commun identique, dans les deux applications : de 1 573 à 1 529 règles pour l'Admin UI, de 1 586 à 1 542 pour le portail.
  - Routes de l'Admin UI : 0 écart sur 94 287 relevés, au repos ; les règles retirées ne sélectionnaient aucun élément rendu.
- Contre-épreuves :
  - la garde, lancée sur `styles.css` non élagué, échoue et nomme 61 sélecteurs morts ;
  - trois mutations du détecteur sont tuées : sans les préfixes dynamiques, sans le retrait des `:not(…)`, sans les frontières de mot.
- La CSS construite baisse : de 153,13 à 148,83 ko pour l'Admin UI, de 154,02 à 149,72 ko pour le portail.
- `make ui-test ui-build` est vert : 474 tests pour l'Admin UI, 264 pour le portail.

**Note du 11 décembre 2026 (famille 11, demandes et centre de sécurité)** — Onzième famille, la première des classes applicatives de `styles.css`, mesurée le 11 décembre 2026 :
- Les sections 06 et 07 de `styles.css` sont écrites en utilitaires : le type d'une demande en attente (`request-kind`) et le centre de sécurité (`security-findings`, `security-finding-title`, `security-limitations`). Les deux sections sont retirées : 9 blocs, dont un `@media`.
- **Une classe propre à un écran vit à côté de lui**, dans un module de classes (`pages/security/security-classes.ts`, `pages/sessions/request-classes.ts`), et non dans `@openbastion/ui`, qui ne garde que les classes partagées. Le module rend la classe importable par la planche, qui éprouve ainsi les chaînes que l'écran rend.
- Les règles de descendants (`.security-findings > li`, `.security-findings ul`, `.security-finding-title code`) deviennent des classes posées sur chaque élément : l'écran rend lui-même la liste, chaque constat, son titre, l'identifiant du compte et la liste des raisons. Aucune règle d'attribut n'est nécessaire : rien d'autre ne les atteint.
- **Constaté au banc :** `last:border-b-0` ne remplace pas `border-bottom: 0`. L'utilitaire ne pose que la largeur et laisse le style et la couleur que la règle remettait à zéro : 218 écarts. Le dernier constat garde le raccourci (`last:[border-bottom:0]`). En revanche, `list-none` et `list-disc` rendent comme `list-style: none` et `list-style: disc` (mutant équivalent, 0 écart), et `border-b border-b-edge` comme `border-bottom: 1px solid var(--line)`.
- **Garde :** la garde des sources refuse aussi `request-kind`, `security-findings`, `security-finding-title` et `security-limitations` dans une source ; la garde des sélecteurs morts (famille 10) refuse leur règle sans source.
- Mesures :
  - Planche, 3 cas (les constats, avec un identifiant sans coupure et un état vide ; les limites ; deux demandes dans une table de données), en cinq modes : clair, sombre et couleurs forcées à 1 280 px, clair à 700 et 500 px (le titre d'un constat passe en colonne sous 760 px). Au total, 5 148 relevés, 0 écart.
  - Moitié statique : Admin UI de 1 529 à 1 531 règles, 10 retirées et 12 ajoutées, ordre commun identique ; portail de 1 542 à 1 534 règles, 8 retirées, aucune ajoutée (le portail ne rend pas ces écrans).
  - Routes de l'Admin UI : 0 écart sur 94 287 relevés, au repos et en états forcés, comparés à la famille 10.
- Contre-épreuves :
  - au banc, les anciennes classes sur la nouvelle feuille donnent 48 226 écarts ; `last:border-b-0` en donne 218, et le retrait de la variante `@media` du titre 12 ;
  - à la garde, `security-limitations` remise dans le centre de sécurité fait échouer le test.
- La CSS construite baisse : de 148,83 à 148,73 ko pour l'Admin UI, de 149,72 à 149,11 ko pour le portail.
- `make ui-test ui-build` est vert : 474 tests pour l'Admin UI, 264 pour le portail.

**Note du 11 décembre 2026 (famille 12, dialogue des préférences)** — Douzième famille, mesurée le 11 décembre 2026 :
- Le dialogue des préférences de l'opérateur et son aide des raccourcis (section 08 de `styles.css`) sont écrits en utilitaires, dans `shared/ui/preferences-classes.ts`, à côté du composant : fond, dialogue, en-tête, bouton de fermeture, champs, case à cocher, raccourcis, erreur d'enregistrement. 22 blocs retirés, dont trois `@media`. Le reste de la section 08 (favoris de la navigation, densité compacte, en-tête à 420 px, couleurs forcées du shell) appartient au shell et migrera avec lui.
- **Les règles de descendants restent des variantes de descendants** de la classe de leur conteneur (`[&_label]:…`, `[&_dl>div]:…`, `[&_kbd]:…`), à la spécificité des règles remplacées. Elles atteignent des primitives (`Label`, `Select`, `Checkbox`) qui portent leurs propres utilitaires, et une règle de descendant l'emportait sur eux. Le libellé de la case à cocher est le libellé qui contient une case (`[&_label:has(>[data-slot=checkbox])]`), plus spécifique que les autres libellés, comme `.preferences-fields .preferences-checkbox` l'était. Il perd sa classe.
- **Constaté au banc : deux variantes `@media` arbitraires sur une même propriété ne gardent pas leur ordre.** Tailwind place `[@media(max-width:420px)]` avant `[@media(max-width:760px)]`, si bien que la seconde l'emportait sous 420 px (280 écarts, dont un formulaire d'une seule colonne rendu sur deux). La règle de 420 px est imbriquée dans celle de 760 px (`[@media(max-width:760px)]:[@media(max-width:420px)]:…`) : une variante composée passe après la simple, et la condition reste la même. Le banc a désormais un mode à 400 px.
- Autres constats : `content-start` ne pose pas `align-content: start` (famille 8), et les libellés l'écrivent tel quel (936 écarts sinon) ; `font: inherit` puis `font-size` s'écrit `inherit-font` puis la taille, car `[font:inherit]` passe après la taille et l'écrase (41 679 écarts).
- **Garde :** la garde des sources refuse aussi les sept classes converties (`preferences-backdrop`, `-dialog`, `-dialog-head`, `-close`, `-fields`, `-checkbox`, `-storage-error`) et `shortcut-help`.
- Mesures :
  - Planche, 3 cas rendus par le composant lui-même (le dialogue, l'erreur d'enregistrement après un envoi refusé, une case cochée), en six modes : clair, sombre et couleurs forcées à 1 280 px, clair à 700, 500 et 400 px. Au total, 14 052 relevés, 0 écart.
  - Moitié statique : Admin UI de 1 531 à 1 567 règles, 24 retirées et 60 ajoutées, ordre commun identique ; portail de 1 534 à 1 512 règles, 22 retirées, aucune ajoutée.
  - Routes de l'Admin UI : 0 écart sur 94 287 relevés, comparés à la famille 11.
- Contre-épreuves : au banc, les anciennes classes sur la nouvelle feuille donnent 271 471 écarts ; à la garde, `preferences-checkbox` remise sur un libellé fait échouer le test.
- La CSS construite de l'Admin UI **grossit** de 148,73 à 150,19 ko : les variantes de descendants s'écrivent avec des sélecteurs longs, une déclaration par utilitaire. Celle du portail baisse de 149,11 à 146,78 ko.
- `make ui-test ui-build` est vert : 474 tests pour l'Admin UI, 264 pour le portail.

**Note du 11 décembre 2026 (famille 13, constructeur de filtres des comptes)** — Treizième famille, mesurée le 11 décembre 2026 :
- Le constructeur de filtres des comptes (section 09 de `styles.css`, ses deux passes 09.1 et 09.2) est écrit en utilitaires, dans `pages/accounts/account-filter-classes.ts`, avec les règles qui en dépendaient : la barre d'actions et la portée (section 10), et les deux surcharges de la section 11 qui nommaient le déclencheur et le bouton de suppression. Chaque classe porte ce que la cascade calculait, et non les règles telles qu'écrites : la passe 09.2 remplaçait l'essentiel de la 09.1, si bien que plusieurs déclarations n'ont jamais servi (le rembourrage de 420 px du constructeur, les colonnes de 09.1 sous 760 et 420 px, le `border-bottom: 0` de la dernière règle, la taille propre du contrôle de combinaison, les `:hover` du déclencheur et du bouton de suppression, battus par celui du bouton `ghost`). Elles ne sont pas reprises.
- Le déclencheur et le bouton de suppression sont des `Button` : leurs classes passent par `cn`, qui retire les utilitaires de base qu'elles remplacent. La barre combine `filterBarClass` et son propre espacement par `cn`. Les règles qui atteignaient une primitive en descendant (`.account-filter-rule label`, `… select`, `.account-filter-actions > button`, `.account-filter-scope [aria-live]`) restent des variantes de descendants de leur conteneur. Le rembourrage horizontal d'une liste déroulante diffère dans un contrôle de combinaison (0,65 rem) et ailleurs (0,7 rem) : chacun est posé par le libellé qui la contient, si bien que deux classes de même variante et de même propriété ne se disputent jamais un élément.
- **Constaté au banc : une classe ou un commentaire qui nomme une variable du thème Tailwind la fait écrire sur `:root`.** Les règles demandaient `var(--radius-md)`, que rien ne définissait (foundation.css nomme son alias `--radius`) : leurs coins valaient 0. Écrite telle quelle dans une valeur arbitraire, puis citée dans un commentaire, elle a suffi pour que Tailwind écrive `:root, :host { --radius-md: … }` : les coins s'arrondissaient. Les classes nomment le jeton `--ob-*` lui-même, et les coins restent carrés (`[border-radius:0]`) ; les arrondir est un choix du propriétaire. Une garde compile la CSS de l'application et refuse tout bloc `:root, :host` : il redéfinirait aussi les alias de foundation.css.
- **Constaté au banc : une classe assemblée par interpolation n'est jamais construite.** Les variantes `@media` étaient d'abord écrites avec un préfixe (`${below760}[grid-column:3]`) : le scan des sources ne voit jamais la classe entière, et toutes manquaient sous 760 px (avec le constat suivant, 2 212 écarts au premier passage). Chaque classe est écrite en toutes lettres ; une garde compile la CSS de l'application par son propre scan et exige chaque classe des modules `*-classes.ts`.
- **Constaté au banc : `select:focus` (styles.css, 0,1,1) donne à une liste déroulante focalisée la bordure de l'accent.** La règle des listes du constructeur, de même spécificité et plus loin, gardait la sienne ; écrite avant, en utilitaire, elle la garde par `[&_select:focus]:…` (0,2,1).
- **Gardes :** la garde des sources refuse aussi les dix-huit classes converties (`account-filter-*`), sauf l'identifiant du constructeur et son `aria-controls` ; deux gardes nouvelles refusent un bloc `:root, :host` dans la CSS de l'application et une classe d'un module d'écran que le scan ne construit pas.
- Mesures :
  - Planche, l'écran réel des comptes sur une API simulée, 3 cas (constructeur replié ; ouvert sur une règle ; ouvert sur trois règles, deux contrôles de combinaison), en six modes : clair, sombre et couleurs forcées à 1 280 px, clair à 700, 500 et 400 px. Au total, 60 900 relevés, 0 écart.
  - Moitié statique : Admin UI de 1 567 à 1 583 règles, 51 retirées et 67 ajoutées, ordre commun identique ; portail de 1 512 à 1 463 règles, 51 retirées, 2 ajoutées (les listes de la section 11 réécrites sans les deux classes).
  - Routes de l'Admin UI : 0 écart sur 94 287 relevés, comparés à la famille 12.
- Contre-épreuves :
  - au banc, les anciennes classes sur la nouvelle feuille donnent 353 703 écarts ; `self-end` à la place de `[align-self:end]` en donne 12 (Tailwind écrit `flex-end`), la variante de 420 px non imbriquée 468 (à 400 px seulement), et `var(--radius-md)` dans une classe arrondit les coins (vu au banc avant correction) ;
  - aux gardes, `account-filter-rule` remise sur une règle fait échouer la garde des sources, `var(--radius-md)` dans un commentaire celle de `:root`, et une classe assemblée d'un préfixe celle du scan.
- La CSS construite baisse : de 150,19 à 149,92 ko pour l'Admin UI, de 146,78 à 141,62 ko pour le portail.
- `make ui-test ui-build` est vert : 476 tests pour l'Admin UI, 264 pour le portail.

**Note du 11 décembre 2026 (famille 14, palette de commandes)** — Quatorzième famille, première tranche du shell, mesurée le 11 décembre 2026. Le shell (sections 03, 04, 08, 12 et 15 de `styles.css`, environ 1 300 lignes) migre par composant : la palette de commandes, puis l'en-tête, la barre latérale et la mise en page.
- La palette (`AppCommandPalette`, `@openbastion/ui`) et son déclencheur (`AppShell`) sont écrits en utilitaires. Section 05 retirée, avec les règles du déclencheur des sections 08, 12 et 15 et `command-close` de la section 11. Les classes de la palette sont dans le composant partagé ; celles du déclencheur et de la flèche des options sont dans `app/shell-classes.ts`. Le texte masqué reprend `visuallyHiddenClass` (famille 7). `account-inventory` ne faisait rien, car `.reference-panel`, plus loin, posait le même `overflow` : la classe est retirée.
- Le déclencheur a quatre passes. Les deux dernières (12 et 15) remettaient le rembourrage, la largeur et la largeur minimale que posaient les règles étroites des sections 05 et 08 : de ces règles, seuls le centrage (760 px), le libellé et la touche masqués (760 px) et `flex` (420 px) s'appliquaient.
- **Règles d'élément de `styles.css` :** `input:hover`, `input:focus` et `button:hover` (0,1,1) venaient avant les règles de la palette et perdaient contre elles. Écrites désormais avant, en utilitaires, la bordure du champ est réaffirmée sous ces états (`[&>input:focus]:…`, 0,2,1), et les survols s'écrivent `[&:hover]` (0,2,0), comme les règles remplacées ; `hover:` ajouterait aussi une condition `(hover: hover)`. La bordure du champ s'écrit en trois propriétés longues (`border: 0`, puis son côté bas).
- **Garde :** la garde des sources refuse les classes converties de la palette et de son déclencheur, ainsi que `visually-hidden` et `account-inventory`, sauf les identifiants, `aria-controls` et le `data-slot` de `Command`.
- Mesures :
  - Planche, la palette elle-même, 3 cas (sans requête, la première destination choisie ; une requête, avec la recherche de session ; la palette partagée sans commande, son état vide), en six modes : 9 366 relevés, 0 écart. Un premier passage montrait 1 écart, l'ombre du champ encore en fin de transition dans la référence (opacité 0) ; repris, ce cas donne 0 écart des deux côtés, avec les mêmes propriétés de transition.
  - Routes de l'Admin UI : 0 écart sur 94 287 relevés, comparés à la famille 13. Le banc des routes a désormais un mode à 400 px : 0 écart sur 6 825 relevés, comparés à la famille 13.
  - Moitié statique : Admin UI de 1 583 à 1 615 règles, 30 retirées et 62 ajoutées ; portail de 1 463 à 1 480 règles, 30 retirées et 47 ajoutées (il construit la palette partagée, qu'il ne rend pas) ; ordre commun identique.
- Contre-épreuves : au banc, l'ancien balisage sur la nouvelle feuille donne 268 296 écarts ; sans la bordure réaffirmée au focus, 8 (les quatre côtés du champ prennent la couleur de l’accent) ; à la garde, `command-trigger` remise sur le déclencheur fait échouer le test.
- CSS construite : Admin UI de 149,92 à 150,84 ko, portail de 141,62 à 141,53 ko.
- `make ui-test ui-build` est vert : 476 tests pour l'Admin UI, 264 pour le portail.

**Note du 11 décembre 2026 (choix du propriétaire, coins du filtre des comptes)** — Seul changement visible voulu depuis la famille 13 : le propriétaire a choisi d'arrondir à 6 px (`rounded-md`, le jeton `--ob-radius-md`) les coins des règles du filtre des comptes et de leurs listes, carrés jusque-là parce que la variable qu'elles demandaient n'était pas définie. Mesure : la planche de la famille 13, reconstruite avec ce seul changement, donne 19 104 écarts sur 60 900 relevés, tous sur les huit propriétés de rayon (`border-*-radius`), et seulement sur les règles et leurs listes déroulantes ; aucune autre propriété ne change.

**Note du 11 décembre 2026 (famille 15, en-tête du shell)** — Quinzième famille, deuxième tranche du shell, mesurée le 11 décembre 2026.
- L'en-tête (`AppHeader`) et son fil d'Ariane (`AppBreadcrumbs`, `breadcrumbTrailClass` exportée pour le fil de l'Admin UI) sont écrits en utilitaires dans `@openbastion/ui`. Les boutons carrés, le badge d'environnement et sa pastille (reprise par la carte et le menu d'espace de la barre latérale), ainsi que le menu et le panneau des notifications, sont dans `app/shell-classes.ts`. 48 règles de `styles.css` sont retirées, dont le bloc `@media (max-width: 420px)` de la section 08, qui ne contenait plus qu'elles. La grappe d'actions perd la classe `header-actions` et porte `data-slot="app-header-actions"` ; les tests qui visaient des classes de style (`header-actions`, `.environment-badge`, `.mobile-menu-toggle` dans un test de navigateur) visent désormais un `data-slot`, un rôle ou un libellé.
- L'en-tête a quatre passes (sections 03, 08, 12 et 15). La dernière en fait une grille : des passes précédentes, seuls `justify-content`, `color`, et les colonnes et l'écart à 760 px (placés après elle) s'appliquaient encore. Les règles étroites de l'en-tête et de la grappe d'actions, placées avant cette dernière passe, ne s'appliquaient jamais, sauf `flex: 1` à 420 px, que l'utilitaire garde : il ne dispose rien sur un élément de grille, mais c'est la valeur calculée.
- Règles mortes retirées sans équivalent : `.app-header button.ghost` (aucun élément ne porte la classe `ghost` : `Button` ne la rend pas) et `.app-header nav button` (aucun bouton dans un `nav` de l'en-tête, quelle que soit la composition). Les règles `.app-header nav` restent, en variantes de descendant (`[&_nav]:…`, même spécificité 0,1,1) : elles disposent le fil d'Ariane du paquet quand une application le place dans l'en-tête.
- Les ombres s'écrivent `[box-shadow:…]` sur le jeton : `shadow-none` et `shadow-overlay` composent plusieurs ombres transparentes et ne calculent pas la même valeur.
- **Garde :** la garde des sources refuse les classes converties de l'en-tête, sauf le `data-slot` de la grappe d'actions.
- Mesures :
  - Planche, le shell réel de l'Admin UI (au repos ; panneau des notifications ouvert) et l'en-tête du paquet avec son fil d'Ariane, en six modes : 38 316 relevés, 0 écart. Le premier passage en montrait deux sortes, deux erreurs de conversion corrigées : `justify-self-end` calcule `flex-end` (désormais `[justify-self:end]`), et le survol des boutons carrés changeait leur couleur, alors que `.app-header .icon-button` (0,2,0), placé après `.icon-button:hover`, la remettait au gris secondaire : le survol ne change que le fond et la bordure.
  - Routes de l'Admin UI : 0 écart sur 94 287 relevés, et 0 sur 6 825 à 400 px, comparés à la famille 14.
  - Moitié statique : Admin UI de 1 614 à 1 632 règles, 49 retirées et 67 ajoutées ; portail de 1 480 à 1 467 règles, 48 retirées et 35 ajoutées ; ordre commun identique.
- Contre-épreuves : au banc, l'ancien balisage sur la nouvelle feuille donne 154 340 écarts ; l'en-tête sans `justify-between`, 138 (sa seule propriété `justify-content`) ; à la garde, `header-actions` remise sur la grappe d'actions fait échouer le test.
- CSS construite : Admin UI de 150,81 à 149,81 ko, portail de 141,53 à 138,78 ko.
- `make ui-test ui-build` est vert : 476 tests pour l'Admin UI, 264 pour le portail.

**Note du 11 décembre 2026 (famille 16, barre latérale du shell)** — Seizième famille, troisième tranche du shell, mesurée le 11 décembre 2026.
- Le contenu de la barre latérale est écrit en utilitaires dans `@openbastion/ui` : la marque (`AppSidebarBrand`, avec le bouton de repli), la navigation (`AppNavigation` : groupes, titres, entrées, favoris, ressources) et le pied (`AppSidebarFooter`). La marque carrée devient `brandMarkClass`, exportée, valeur par défaut de `AppBrandMark` et du `BrandMark` de l'Admin UI. Le thème gagne les rôles `chrome` (`--color-chrome`, `-raised`, `-fg`, `-muted`, `-edge`, `-accent`, `-accent-subtle`), chacun sur son jeton `--ob-color-chrome-*`. 61 règles de `styles.css` sont retirées, ainsi que les blocs `@media (min-width: 761px)`, `(hover: hover)` et `(hover: none)` qu'elles vidaient ; trois listes de sélecteurs sont réduites (couleurs forcées de `.app-sidebar`, carte d'espace repliée, menu de l'opérateur). Restent dans `styles.css` : le sélecteur d'espace et le menu de l'opérateur (famille 17), la mise en page (famille 18).
- Les états de la barre viennent d'un ancêtre (`sidebar-collapsed` et `mobile-navigation-open` sur `app-workspace`, densité compacte sur la racine) : ils s'écrivent en variantes arbitraires de même spécificité que les règles retirées (`[.sidebar-collapsed_&]:…`, `[:root[data-density=compact]_&]:…`, imbriquées dans `[@media(…)]` quand la règle l'était). Les classes d'état restent sur `app-workspace` : la mise en page les lit encore.
- Deux paires d'états de même poids se disputaient une propriété, et seul l'ordre des règles les départageait : le survol d'une entrée et la page courante, la barre repliée et la navigation mobile ouverte. Tailwind ne garde pas cet ordre ; l'un des deux est rendu exclusif (`[&:hover:not([aria-current=page])]`, `[.mobile-navigation-open:not(.sidebar-collapsed)_&]`, `[&[aria-pressed=true]:not(:hover)]`). La page courante écrit ses côtés de bordure à part (`[border-block-color:transparent]`, `[border-inline-end-color:transparent]`) : `border-transparent` à la même spécificité effaçait la bordure de départ.
- Règles mortes retirées sans équivalent : `.brand` (aucun élément ne la porte) et `.nav-item.active` (l'entrée courante est marquée par `aria-current`, jamais par `active`).
- **Garde :** la garde des sources refuse les classes converties (`brand-mark`, `sidebar-brand…`, `sidebar-footer…`, `nav-…`). Les tests de navigateur et `AppShell` (clic extérieur) visent les `data-slot` `app-navigation-group`, `app-navigation-entry` et `sidebar-collapse-toggle`.
- Mesures :
  - Planche, le shell réel de l'Admin UI dans cinq états (ouvert, replié, compact, mobile ouvert, mobile replié), en six modes, au repos et en états forcés : 105 174 relevés, 0 écart au premier passage.
  - Routes de l'Admin UI : 0 écart sur 94 287 relevés, et 0 sur 6 825 à 400 px, comparés à la famille 15.
  - Moitié statique : Admin UI de 1 632 à 1 668 règles, 64 retirées et 100 ajoutées ; portail de 1 467 à 1 506 règles, 64 retirées et 103 ajoutées ; ordre commun identique.
- Contre-épreuves : au banc, l'ancien balisage sur la nouvelle feuille donne 337 098 écarts (cas ouvert, en trois modes : la capture complète a été arrêtée, ce nombre suffit) ; la navigation mobile sans `:not(.sidebar-collapsed)`, 72 (le bouton de repli de la barre repliée disparaît à 700, 500 et 400 px) ; le survol sans `:not([aria-current=page])`, 270 (la page courante survolée perd sa bordure et sa couleur d'accent) ; à la garde, `sidebar-footer` remise sur le pied fait échouer le test.
- CSS construite : Admin UI de 149,81 à 151,14 ko, portail de 138,78 à 140,22 ko. La hausse vient des variantes d'ancêtre, plus longues que les sélecteurs qu'elles remplacent.
- `make ui-test ui-build` est vert : 476 tests pour l'Admin UI, 264 pour le portail.
