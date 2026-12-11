# 09 — Charte : palette et typographie

**Statut** [Interface] · **Décision** [ADR-0194](../../../adr/0194-la-palette-et-les-polices-des-ecrans-de-reference-deviennent-les-tokens.md)

![Comparaison des tokens actuels et de la palette des écrans de référence](../images/09-charte.png)

## Rôles

| Usage | Rôle | Toujours accompagné de |
| --- | --- | --- |
| Session active, connexion établie | `--ob-color-success` | icône et libellé |
| En attente, expiration proche | `--ob-color-warning` | icône et libellé |
| Refus, échec, coupure, Break-Glass | `--ob-color-danger` | icône et libellé |
| Action principale, sélection, filtre actif | `--ob-color-accent` | forme ou état ARIA |

## Valeurs validées

| Rôle | Clair | Sombre |
| --- | --- | --- |
| Fond | `#F4F7FB` | `#0B1726` |
| Surface | `#FFFFFF` | `#101F32` |
| Surface secondaire | — | `#162A42` |
| Bordure | `#E2E8F0` | `#26405E` |
| Texte | `#0B1F3B` | `#EAF2FC` |
| Texte secondaire sur le fond | `#52627A` | `#9EB0C7` |
| Accent / texte sur l'accent | `#0B5ED7` / `#FFFFFF` | `#00D1FF` / `#0B1F3B` |

## Limites de contraste (seuil 4,5:1)

- Cyan `#00D1FF` sur blanc : 1,82:1. Pas de texte cyan sur fond clair.
- Blue `#0B5ED7` sur `#101F32` : 2,85:1. Le thème sombre utilise un accent éclairci.
- Slate `#64748B` sur `#F4F7FB` : 4,43:1. Texte secondaire assombri sur le fond.

## Typographie et icônes

Inter pour l'interface, IBM Plex Mono pour les identifiants, hôtes, ports, tickets et commandes. Icônes de `@openbastion/icons` seulement.
