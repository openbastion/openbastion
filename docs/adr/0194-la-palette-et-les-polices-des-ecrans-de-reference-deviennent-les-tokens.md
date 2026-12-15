# ADR-0194 — La palette et les polices des écrans de référence deviennent les tokens

**Statut** `Accepté` · 11 décembre 2026, accepté par le propriétaire le 15 décembre 2026 (incrément « charte d'abord : tokens + polices »). La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)).

**Contexte** — Les tokens (`web/packages/design-tokens/foundation.css`) ont un accent `#2563EB`, un fond de navigation `#0D2137` et un fond `#F8FAFC`. La planche de `docs/ui/reference-screens/` donne Navy `#0B1F3B`, Cyan `#00D1FF` et Blue `#0B5ED7`, avec Inter et IBM Plex Mono, alors que les tokens utilisent les polices du système. Les licences OFL des deux polices sont dans `reference-screens/fonts/`, sans fichier de police. La CSP de la Gateway (`ui.go`) part de `default-src 'none'` sans `font-src` : une police servie par la Gateway serait refusée par le navigateur. Touche ADR-0166 (thème issu des seuls tokens), ADR-0168 (accent de la page de connexion).

**Décision**

1. Les tokens changent, et eux seuls ; les composants continuent de consommer des rôles sémantiques :

| Rôle | Clair | Sombre |
| --- | --- | --- |
| Fond | `#F4F7FB` | `#0B1726` |
| Surface | `#FFFFFF` | `#101F32` |
| Surface secondaire | inchangée | `#162A42` |
| Bordure | `#E2E8F0` | `#26405E` |
| Texte | `#0B1F3B` | `#EAF2FC` |
| Texte secondaire sur le fond | `#52627A` | `#9EB0C7` |
| Accent / texte sur l'accent | `#0B5ED7` / `#FFFFFF` | `#00D1FF` / `#0B1F3B` |

2. Les couleurs d'état (succès, alerte, danger) et les accents de connexion d'ADR-0168 ne changent pas. Les défauts de thème non plus (clair dans l'Admin UI, système dans le portail).
3. Inter et IBM Plex Mono (OFL 1.1) sont livrées avec les applications et servies par la Gateway en même origine. Leur notice entre dans `THIRD_PARTY_NOTICES.md`. Ce sont des éléments tiers nouveaux : accepter cet ADR vaut accord pour les ajouter.
4. La CSP gagne `font-src 'self'`, et rien d'autre.
5. `make ui-tokens-test` contrôle les couples ci-dessus ; sous 4,5:1 pour le texte courant, il échoue.
6. Refusé : valeur hexadécimale dans une application, texte Cyan sur fond clair, police chargée d'un tiers.

**Conséquences**

- (+) Mis en œuvre le 15 décembre 2026 : `foundation.css` porte la palette ci-dessus et les deux polices, `uiPolicy` ajoute `font-src 'self'`, les notices sont dans `THIRD_PARTY_NOTICES.md`, et `make ui-tokens-test` vérifie les couples. Contrastes calculés qui ont fixé les valeurs : Cyan sur blanc 1,82:1, Blue sur `#101F32` 2,85:1, Slate `#64748B` sur `#F4F7FB` 4,43:1.
- (−) Tous les écrans changent d'aspect ; les contrôles visuels de bout en bout sont à revoir. Les polices alourdissent le premier chargement. Les surfaces et bordures sont dérivées des écrans de référence, la planche officielle ne les donne pas toutes.

**Alternatives envisagées**

- **Garder les tokens actuels** : écartée par la décision D1 et D2 de la validation.
- **Polices d'un CDN** : appel à un tiers depuis un bastion, et CSP à élargir.
- **Polices du système** : rendu différent selon le poste, identifiants moins lisibles (0 et O, 1 et l).


## Critères de conformité UI

Les tokens sémantiques de `@openbastion/design-tokens` constituent l'unique source de vérité pour les couleurs et les familles typographiques des deux applications. Les valeurs hexadécimales et les noms de polices ne sont admis dans les applications que dans le paquet de tokens, les feuilles de reset nécessaires ou les déclarations de chargement des fontes ; les composants et feuilles locales consomment les variables sémantiques. Un contrôle CI dédié doit analyser les deux applications (Admin UI et User Portal), leurs styles compilés et les variantes clair/sombre, et échouer en cas de valeur locale divergente. Son nom et son implémentation sont à définir dans le pipeline ; cet ADR ne présume pas de l'existence d'une cible Make. La conformité comprend les états focus-visible, disabled, hover, erreur et contraste du texte, pas seulement les couples de couleurs de la table. Les tests visuels doivent couvrir les deux applications et les deux thèmes : l'Admin UI a été contrôlée en clair et en sombre le 15 décembre 2026 ; pour le portail, seuls les artefacts construits (tokens et polices présents, fichiers servis en `font/woff2`) ont été vérifiés, pas son rendu.
