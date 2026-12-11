---
name: ui-ux-design-system
description: Système visuel et règles d'ergonomie de l'Admin UI d'OpenBastion — à utiliser pour concevoir ou modifier un écran, un tableau, un formulaire ou un message de l'interface d'administration.
---

# Design system et ergonomie (Admin UI)

Les compétences génériques de mise en forme (`better-ui`, `better-layout`, `better-colors`, `better-typography`, `better-accessibility`, `better-writing`) s'appliquent ; ce fichier dit ce qui est propre à OpenBastion.

## Système

- Tokens CSS canoniques dans `web/packages/design-tokens/foundation.css` (`--ob-color-*`, thèmes clair/sombre, typographie, espacements, rayons et mouvement) ; `tailwind.css` en fait le seul thème de Tailwind (ADR-0166). `@openbastion/ui` (`web/packages/ui/src/`) porte les composants React partagés : les primitives sont écrites en utilitaires sur ce thème et composées par `cn` (ADR-0167), et les classes des écrans (`hintClass`, `dataTableClass`…) sont exportées ; `design-tokens/primitives.css` ne garde que les descendants et les couleurs forcées, par `[data-slot="…"]` ; `design-tokens/styles.css` porte les styles applicatifs, qui atteignent une primitive par `[data-slot="…"]` ; aucune couleur codée en dur dans un composant.
- React natif et éléments HTML d’abord. Radix UI uniquement pour les interactions complexes (dialogues, menus, popovers, widgets composites), encapsulé dans l’API OpenBastion ; aucune API Radix ne devient publique.
- Composants de base : `.card`, `.page`, `.page-head` + `.hint`, `table` dans `.table-wrap`, `.badge` (et `.badge.warn` pour un état qui bloque l'usage), `.fields` (grille de formulaire, `.wide` pour une ligne entière), `.form-actions`, `button.primary`, `button.danger`.
- Messages : `Notice` (succès en `role="status"`, erreur en `role="alert"` avec le code et le motif de l'API).
- Icônes : utiliser les composants React officiels exportés par `@openbastion/icons` (package source : `web/packages/icons`) lorsqu'un pictogramme correspondant existe ; ne pas redessiner ces icônes ni introduire un autre jeu d'icônes. Importer uniquement les composants nécessaires par leur nom. Avant de les importer dans l'Admin UI, vérifier que le package est déclaré comme dépendance et que son lockfile est à jour ; importer `@openbastion/icons/styles.css` une seule fois au point d'entrée.
- Icônes et accessibilité : utiliser `size` pour les dimensions et laisser la couleur principale hériter de `currentColor` ; réserver `ariaLabel` aux icônes autonomes qui portent une information. Une icône décorative reste sans libellé (elle est masquée aux technologies d'assistance par défaut) ; un bouton icon-only porte son nom accessible sur le bouton.

## Ergonomie propre à un PAM

- Un geste qui change qui reçoit un secret (épingler une clé d'hôte, renouveler un secret, désactiver un compte) dit ce qu'il engage **avant** d'agir.
- Un état qui empêche l'usage (« non épinglée ») se voit dans la liste, pas seulement dans un détail.
- Un secret saisi n'est jamais réaffiché ; le formulaire se vide après envoi.
- Libellés en français, phrases courtes, sans jargon interne ; le motif d'un refus de l'API reste visible tel quel.
