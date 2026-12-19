# Conformité des écrans livrés à la proposition UI/UX

Relevé du 19 décembre 2026 : chaque maquette en SVG (v3) est comparée à l'écran livré, rendu dans le navigateur avec les mêmes données d'illustration. Les écarts corrigés l'ont été dans le code du portail, de l'Admin UI ou de `@openbastion/ui`, sans nouvel ADR. Les maquettes ont été remises à jour pour montrer l'écran livré corrigé.

## Méthode

- **Maquettes** : sources HTML de [`sources/`](https://github.com/openbastion/openbastion/tree/main/docs/ui/proposition-ui-ux/sources), converties en SVG par `scripts/proposition-ui-ux-maquettes.mjs` (voir [README](README.md#régénérer-les-maquettes)).
- **Écrans livrés** : serveurs de développement Vite de l'Admin UI et du portail, API simulée par Playwright (réponses aux contrats d'API documentés), horloge figée au 11 décembre 2026 à 13 h 30, terminal et SFTP web activés (`VITE_OPENBASTION_WEB_TERMINAL`, `VITE_OPENBASTION_WEB_SFTP`). Captures 1440 × 1052, recadrées en haut à 1440 × 960 comme la maquette (sans sa légende), puis posées côte à côte dans les planches de [`conformite/`](https://github.com/openbastion/openbastion/tree/main/docs/ui/proposition-ui-ux/conformite).
- **Comparaison** : à l'œil, maquette et capture côte à côte, au même cadrage. Sont relevés la structure, les libellés, les actions et leur hiérarchie, les états. Les écarts de pixel et de police ne sont pas relevés.

## Synthèse

| Maquette | Écran livré | Avant correction | Après correction |
| --- | --- | --- | --- |
| [01 Accueil](ecrans/01-portail-accueil.md) | `/portal/` | Surface collée au bord, « Se connecter » sur une session SSH, pas de « Terminer », demandes en attente réduites à un chiffre, reprise en lignes | Conforme |
| [02 Ressources](ecrans/02-portail-ressources.md) | `/portal/resources` | Surface collée au bord, toutes les actions principales et pleine largeur, « Non requise » sur chaque carte, raccourci `/` absent | Conforme, sauf la vue par défaut et les filtres (voir plus bas) |
| [03 Sessions et ticket](ecrans/03-portail-sessions.md) | `/portal/sessions` | Panneau du ticket SSH écrasé : l'alerte était une ligne flexible | Conforme |
| [04 Écran RDP/VNC](ecrans/04-portail-ecran-rdp-vnc.md) | `/portal/sessions/:id/screen` | Non recapturé : il faut un flux Guacamole réel | Non vérifié par capture |
| [05 Sessions actives](ecrans/05-admin-sessions-actives.md) | `/ui/sessions/live` | « Inspecter » dans la cellule du demandeur, texte d'aide de la recherche incomplet, demandeur affiché par identifiant dans la file | Conforme |
| [06 Inspection](ecrans/06-admin-inspection.md) | `/ui/sessions/live?inspect=` | Tiroir hors écran (translation de la fenêtre héritée), puis grand vide entre l'en-tête et les onglets ; demandeur par identifiant, fin en ISO brut | Conforme |
| [07 Demande de session](ecrans/07-admin-demande-de-session.md) | `/ui/access/resources` | Titre en double : « Nouvelle demande » puis « Demander une session » | Conforme, champs verrouillés hors périmètre |
| [08 WebAuthn](ecrans/08-authentification-webauthn.md) | connexion, `/portal/profile` | Maquette fausse : assistant montré dans le profil | Maquette refaite, écran conforme |
| [09 Charte](ecrans/09-charte.md) | jetons `foundation.css` | Titres d'en-tête invisibles dans la maquette | Maquette corrigée |
| [10 États et erreurs](ecrans/10-etats-et-erreurs.md) | composants communs | — | Conforme |
| [11 Terminal SSH](ecrans/11-portail-terminal-ssh.md) | `/portal/sessions/:id/terminal` | Bibliothèque de snippets sous le terminal | Conforme ; onglets et volets restent [Cible] |
| [12 Observation](ecrans/12-admin-observation-prise-en-main.md) | — | [Cible] : rien à comparer | — |
| [13 Thème sombre](ecrans/06-admin-inspection.md) | Admin UI, thème sombre | Même tiroir hors écran qu'en 06 | Conforme |
| [14 Approbations](ecrans/14-portail-approbations.md) | `/portal/approvals` | Pas de maquette : aucune planche ne montrait qu'un approbateur décide dans le portail | Maquette ajoutée, conforme |

## Écarts corrigés

| Écran | Écart | Correction |
| --- | --- | --- |
| 06, 13 | Le tiroir d'inspection restait hors écran : `SheetContent` héritait de la translation `-50 %, -50 %` de la fenêtre centrée. Une fois visible, la grille étirait l'en-tête sur la hauteur disponible. | `@openbastion/ui` (`overlay-classes.ts`) : `[transform:none]`, `content-start`, sans hauteur ni rayon de la fenêtre pour les tiroirs latéraux. Même neutralisation pour le tiroir du bas. |
| 03, Admin UI | Panneau du ticket SSH écrasé dans une colonne étroite : `Alert` est une ligne flexible. | `SessionTicketPanel` regroupe son contenu dans un bloc `data-slot="session-ticket"` qui prend la largeur. |
| 01, 02 | Surface du portail collée à son bord. | `portal.css` : marge intérieure de `.portal-home` et `.portal-resources`. |
| 01 | Une session SSH proposait « Se connecter » ; aucune carte ne pouvait être terminée. | « Obtenir un ticket » (SSH), « Ouvrir l'écran » (RDP, VNC) et « Terminer » avec confirmation qui nomme le compte, comme sur `/sessions`. |
| 01 | Sessions à reprendre en lignes, demandes en attente réduites à un titre et un chiffre. | Cartes en grille ; bandeau « 1 demande en attente » (région nommée, ton avertissement) avec « Voir les demandes ». |
| 02 | Chaque carte avait une action principale pleine largeur et le badge « Non requise ». | Seule la reprise d'une session est principale ; « Demander l'accès » et « Voir la demande » sont secondaires, à leur largeur, dans le pied de carte. La carte n'affiche « Requise » que si l'approbation l'est ; le tableau garde les deux valeurs. Identifiant en mono discret. |
| 02 | Le raccourci `/` de la recherche, décrit par la fiche, n'existait pas. | `/` hors d'un champ de saisie amène le focus sur la recherche (`aria-keyshortcuts="/"`). |
| 11 | Snippets sous le terminal. | Terminal et bibliothèque côte à côte à partir de 64 rem. |
| 05 | Bouton « Inspecter » dans la cellule du demandeur. | Dernière colonne, en-tête « Inspection » masqué visuellement. |
| 05 | Texte d'aide de la recherche : « Identifiant ou justification ». | « Identifiant, justification ou ticket… », comme le filtre réel. |
| 05, 06 | Demandeur et décideur affichés par identifiant dans la file et le détail ; fin de session en ISO brut. | Noms résolus par l'annuaire (`GET /directory/users?ids=`, repli sur l'identifiant) ; date formatée dans la langue de l'interface. |
| 07 | Fenêtre « Nouvelle demande » contenant un formulaire titré « Demander une session ». | La fenêtre s'intitule « Demander une session » ; le formulaire garde ce nom pour les lecteurs d'écran sans le répéter à l'écran. Les boutons d'ouverture ne changent pas (« Nouvelle demande » dans les sessions, « Demander une session » sur une ressource). |

Chaque correction a son test : `ui-tailwind-primitives.test.tsx`, `routing.test.tsx`, `features.test.tsx` (Admin UI), `resources.test.tsx`, `sessions.test.tsx`, `TerminalView.test.tsx`, `portal-surfaces.test.ts` (portail).

## Écarts restants

| Écran | Écart | Raison |
| --- | --- | --- |
| 02 | Vue par défaut : le tableau, et non les cartes. | Choix livré et couvert par les tests ; la bascule est à un clic. La maquette montre la vue Cartes. |
| 02 | Filtres par liste de protocoles et case Favoris, sans pastilles avec compteurs. | La maquette suit désormais l'écran livré. Des pastilles changeraient le contrat de l'URL (`protocol`, `favorites`) sans gain d'accès. |
| 02 | Pas de recherche globale `Ctrl/Cmd+K` dans le portail. | Le portail n'a pas de barre du haut ; la recherche globale est propre à l'Admin UI. |
| 06 | Le détail affiche l'identifiant du compte cible, pas son nom. | Le contrat de la session ne porte que `privilegedAccountId` ; le résoudre demande une lecture d'inventaire par session. |
| 07 | Champs verrouillés (protocole déduit du compte) : [Interface]. | Le serveur valide le couple compte et protocole ; verrouiller le champ côté navigateur ne retire aucun droit et reste à décider avec le contrat. |
| Admin UI | L'icône de recherche de la barre du haut est un œil. | C'est l'icône `search` du paquet d'icônes (motif `eye` voulu dans `manifest.json`) ; la maquette reprend la même. |
| 04 | Écran RDP/VNC non recapturé. | Il faut un flux Guacamole ; les tests de composant couvrent le HUD. |
| 14 | La confirmation empile ses deux boutons sur toute la largeur du groupe (grille `.portal-confirm`). | La maquette suit l'écran livré ; une mise en ligne des boutons est un changement de code, hors de cette mise à jour de la documentation. |
| 14 | Compte et demandeur affichés par identifiant. | Le contrat de la demande ne porte que des identifiants, et l'approbateur n'a pas forcément le compte dans son catalogue. |

## Planches de comparaison

Maquette v3 à gauche, écran livré à droite, après correction. Les données diffèrent par endroits : la maquette illustre, l'écran lit l'API simulée.

![01 — Accueil du portail : maquette et écran livré](conformite/01-portail-accueil.webp)

![02 — Ressources du portail, vue Cartes : maquette et écran livré](conformite/02-portail-ressources.webp)

![03 — Sessions du portail et ticket SSH : maquette et écran livré](conformite/03-portail-sessions-ticket.webp)

![05 — Sessions actives de l'Admin UI : maquette et écran livré](conformite/05-admin-sessions-actives.webp)

![06 — Tiroir d'inspection : maquette sur l'onglet Activité, écran livré sur l'onglet Résumé](conformite/06-admin-inspection.webp)

![07 — Demande de session depuis l'inventaire : maquette et écran livré](conformite/07-admin-demande-de-session.webp)

![08 — Clés de sécurité : maquette de l'assistant et du profil, écran livré du profil](conformite/08-portail-profil-cles.webp)

![11 — Terminal SSH web et snippets : maquette et écran livré, dont la Gateway simulée refuse le rattachement](conformite/11-portail-terminal-ssh.webp)

![13 — Tiroir d'inspection en thème sombre : maquette et écran livré](conformite/13-admin-inspection-sombre.webp)

![14 — Demandes à décider du portail : maquette (avec un message de décision illustré) et écran livré, confirmation ouverte](conformite/14-portail-approbations.webp)

Les écrans 04, 09, 10 et 12 n'ont pas de planche : voir la synthèse. Les identifiants, noms et dates sont des données d'illustration.
