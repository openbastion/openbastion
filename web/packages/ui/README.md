# @openbastion/ui

Bibliothèque React/TypeScript partagée d’OpenBastion Infrastructure (ADR-0075). Elle fournit des composants accessibles, typés et sans logique métier, réutilisables par `admin-ui` et `user-portal`.

## Contrat

- React 19 et les primitives Radix utilisées sont des peer dependencies exactes fournies par l’application consommatrice ; cela évite une seconde instance de React et garde le contrôle des versions dans le lockfile de chaque application.
- Les composants simples utilisent les éléments HTML natifs et React. Radix UI est réservé aux interactions complexes (dialogues, menus, popovers et widgets composites) ; les composants OpenBastion encapsulent ces primitives sans exposer leurs API internes.
- Les styles sont pilotés par `@openbastion/design-tokens`. Les primitives migrées (formulaires et actions : `Button`, `Input`, `Textarea`, `Label`, `Checkbox`, `Select`, `Switch`, `Slider`, `InputOTP`, `Form`, `FormField`, `FormDescription`, `RadioGroup`, `Toggle`, `ToggleGroup` ; retours : `Alert`, `Badge`, avec `data-tone`) sont écrites en utilitaires Tailwind sur le thème des tokens (ADR-0166, ADR-0167). Elles composent leurs classes avec `cn` (exporté, sur `tailwind-merge` 3.7.3, pair en version exacte) : la classe de l'appelant vient en dernier et remplace celle de la primitive qui fixe la même propriété. Chaque primitive pose `data-slot` sur sa racine (`Button` aussi `data-variant`) ; la CSS d'application et les tests l'atteignent par cet attribut. Les autres primitives portent encore leurs classes `ob-*` (`primitives.css`).
- Aucun composant n'appelle l'API, ne connaît les ressources PAM ou ne décide des autorisations.
- Les composants exposent des props TypeScript, conservent les attributs natifs et les refs lorsque pertinent, et ont des tests de contrat.

## Fondations disponibles

`Alert`, `Badge`, `Button`, `Card`, `Checkbox`, `Form`, `FormField`, `FormDescription`, `Input`, `InputOTP`, `Label`, `RadioGroup`, `RadioGroupItem`, `Select`, `Separator`, `Skeleton`, `Slider`, `Switch`, `Table`, `Textarea` et tous les composants du catalogue listés ci-dessous. Les overlays disponibles sont `Dialog`, `AlertDialog`, `DropdownMenu`, `Popover`, `Tooltip`, `Sheet` et `Drawer`, avec leurs sous-composants typés. Les primitives de navigation et de divulgation sont `Accordion`, `Collapsible`, `Breadcrumb`, `Command`, `ContextMenu`, `HoverCard`, `Menubar`, `NavigationMenu`, `Pagination`, `Sidebar` et `Tabs`. Les composants avancés incluent `AspectRatio`, `Avatar`, `Calendar`, `Carousel`, `Chart`, `Image`, `Progress`, `Resizable`, `ScrollArea`, `Toggle` et `ToggleGroup` ; les fonctions `isSafeImageSource` et `resolveImageSource` centralisent la validation des sources d'image. Le système de notifications comprend `Sonner`, `ToastProvider`, `Toast`, `Toaster` et `useToast` ; la file visible est limitée à cinq notifications. Tous les composants demandés sont maintenant exportés depuis l'entrée publique `@openbastion/ui` ; leurs API et leurs tests sont suivis par ADR-0073.

Importer, dans cet ordre, `@openbastion/design-tokens/foundation.css`, `@openbastion/design-tokens/primitives.css`, l'entrée Tailwind de l'application (qui scanne `web/packages/ui/src`), puis `@openbastion/design-tokens/styles.css` (ADR-0167). Les applications consommatrices doivent déclarer les peer dependencies de Radix listées dans `package.json` et préserver une seule instance React dans leur bundler. Les anciennes façades `admin-ui/src/shared/ui/` restent temporairement disponibles pour préserver les imports existants.

## Catalogue livré

| Domaine | Composants / utilitaires |
|---|---|
| Structure | Accordion, AspectRatio, Avatar, Card, Collapsible, Resizable, ScrollArea, Separator, Skeleton |
| Navigation | Breadcrumb, Command, Menubar, NavigationMenu, Pagination, Sidebar, Tabs |
| Actions et overlays | AlertDialog, Alert, Button, ContextMenu, Dialog, Drawer, DropdownMenu, HoverCard, Popover, Sheet, Tooltip |
| Formulaires | Checkbox, Form, Input, InputOTP, Label, RadioGroup, Select, Slider, Switch, Table, Textarea, Toggle, ToggleGroup |
| Présentation | Badge, Calendar, Carousel, Chart, Image, Progress |
| Notifications | Sonner, Toast, ToastProvider, Toaster, useToast |
| Utilitaires | `image-helpers.js`, `isSafeImageSource`, `resolveImageSource` |

`AspectRatio` n'est compté qu'une fois (il figurait deux fois dans la demande). `image-helpers.js` et `useToast` sont des utilitaires/hooks et non des composants visuels autonomes.


## Shell : interactions génériques (incrément 4)

Sans logique métier : libellés, actions et données arrivent par props ; le package ne crée aucun routeur.

| Export | Rôle |
|---|---|
| `useAppTheme`, `AppThemeProvider`, `useEffectiveTheme` | Applique `data-theme` / `data-density` à la racine du document ; `system` suit `prefers-color-scheme`. La préférence est stockée par l'application. |
| `useAppShortcuts` | Ctrl/Meta+K (palette) et Alt+Maj+1…n (destinations). Inhibé dans un champ de saisie ou si `suspended`. |
| `useAppDismissable` | Échap et appui extérieur ferment une surface (menu, panneau). |
| `AppMobileNavigation` | Comportement modal d'une navigation hors-champ : focus à l'ouverture, piège de Tab, Échap, retour du focus au bouton d'ouverture ; rend le fond (`navigation-backdrop`). Le conteneur reste celui de l'application (`role="dialog"` à l'ouverture). |
| `AppUserMenu` | Menu à divulgation : déclencheur, panneau (`aria-label`), Échap, appui extérieur, retour du focus. Contenu et actions fournis en `children`. |
| `AppCommandPalette` | Palette modale (combobox + listbox, flèches, Entrée, Échap, piège de Tab). L'application fournit les commandes déjà filtrées et tous les libellés. |

Tests : `web/admin-ui/src/shared/ui-package-shell-interactions.test.tsx` et `ui-package-theme-shortcuts.test.tsx`.
