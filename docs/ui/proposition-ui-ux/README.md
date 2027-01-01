# Proposition UI/UX : portail utilisateur et Admin UI

**Validée par Bony Kiss le 11 décembre 2026** sur les 13 maquettes. La validation porte sur la conception ; la livraison suit les ADR, écran par écran. Les maquettes ont été redessinées le 19 décembre 2026 (proposition v3) pour montrer l'état livré à cette date, et la [conformité](conformite.md) compare chacune à l'écran livré. La maquette 14 (approbations du portail) a été ajoutée le même jour : la décision d'un approbateur se prend dans le portail, et aucune planche ne le montrait.

## Contenu

- [proposition.md](proposition.md) : le document validé (synthèse, décisions D1 à D5, principes, lots, critères d'acceptation, écarts constatés après validation).
- [ecrans/](ecrans) : une spécification par écran (fonctionnalités, comportements, états, erreurs, permissions, contrats).
- [conformite.md](conformite.md) : comparaison des maquettes et des écrans livrés, écarts relevés et corrections.
- [images/](https://github.com/openbastion/openbastion/tree/main/docs/ui/proposition-ui-ux/images) : les maquettes, en SVG. Leurs noms, mesures et contenus sont des données d'illustration ; chaque planche porte en bas le statut de ce qu'elle montre.
- [sources/](https://github.com/openbastion/openbastion/tree/main/docs/ui/proposition-ui-ux/sources) : la source HTML de chaque maquette, dessinée avec les tokens et les icônes du produit.

## Statuts

| Statut | Sens |
| --- | --- |
| [Livré] | Présent dans le dépôt et branché sur l'API |
| [Interface] | Réalisable côté navigateur avec les contrats actuels, **pas encore construit** |
| [Cible] | Demande un ADR, un contrat et du développement serveur ; rien n'est affiché avant livraison |
| [Écarté] | Contraire à une règle de sécurité ou d'architecture |

## Écrans

| # | Écran | Application | Statut principal |
| --- | --- | --- | --- |
| 01 | [Accueil et reprise rapide](ecrans/01-portail-accueil.md) | Portail | [Livré] |
| 02 | [Hub de ressources](ecrans/02-portail-ressources.md) | Portail | [Livré] ; état et tags des cibles [Cible] |
| 03 | [Mes sessions et ticket SSH](ecrans/03-portail-sessions.md) | Portail | [Livré] |
| 04 | [Écran RDP/VNC, HUD, multi-sessions](ecrans/04-portail-ecran-rdp-vnc.md) | Portail | [Livré] ; latence, redirections et multi-écrans [Cible] |
| 05 | [Sessions actives consultables](ecrans/05-admin-sessions-actives.md) | Admin | [Livré] |
| 06, 13 | [Tiroir d'inspection](ecrans/06-admin-inspection.md) | Admin | [Livré], thème clair et sombre |
| 07 | [Demande de session depuis une ressource](ecrans/07-admin-demande-de-session.md) | Admin | [Livré] ; identité éphémère [Cible] |
| 08 | [Assistant WebAuthn](ecrans/08-authentification-webauthn.md) | Les deux | [Livré] |
| 09 | [Palette et typographie](ecrans/09-charte.md) | Les deux | [Livré] |
| 10 | [États et erreurs](ecrans/10-etats-et-erreurs.md) | Les deux | [Livré] et [Interface] |
| 11 | [Terminal web SSH](ecrans/11-portail-terminal-ssh.md) | Portail | [Livré] en option |
| 12 | [Observation et prise en main](ecrans/12-admin-observation-prise-en-main.md) | Admin | [Cible] |
| 14 | [Demandes à décider (approbations)](ecrans/14-portail-approbations.md) | Portail | [Livré] |
| — | [Autres écrans du portail](ecrans/autres-ecrans-portail.md) | Portail | [Livré] |
| — | [Autres écrans de l'Admin UI](ecrans/autres-ecrans-admin.md) | Admin | [Livré] |

## ADR

Au 24 décembre 2026, `0194` à `0207` sont `Accepté`, ainsi que `0212` et `0214` ; `0208` à `0211` restent `Proposé` et attendent le go du propriétaire avant mise en œuvre.

| ADR | Sujet | Serveur |
| --- | --- | --- |
| [0194](../../adr/0194-la-palette-et-les-polices-des-ecrans-de-reference-deviennent-les-tokens.md) | Palette et polices | Polices servies par la Gateway |
| [0195](../../adr/0195-la-construction-de-production-ne-contient-aucun-ecran-simule.md) | Retrait des écrans simulés | Non |
| [0196](../../adr/0196-le-portail-accueille-par-les-ressources-les-favoris-locaux-et-la-reprise.md) | Hub, favoris, reprise | Non |
| [0197](../../adr/0197-l-ecran-distant-a-un-hud-et-jusqu-a-quatre-sessions-ouvertes.md) | HUD, multi-sessions, clavier | Non |
| [0198](../../adr/0198-les-sessions-actives-se-lisent-dans-la-recherche-et-s-inspectent-dans-un-tiroir.md) | Sessions actives et inspection | Non (noms : oui) |
| [0214](../../adr/0214-les-demandeurs-de-session-sont-resolus-par-une-lecture-d-annuaire-bornee-et-auditee.md) | Résolution du nom du demandeur | Oui, sous permission et audit |
| [0199](../../adr/0199-l-admin-ui-demande-une-session-depuis-une-ressource-ticket-et-break-glass-compris.md) | Demande depuis une ressource | Non |
| [0200](../../adr/0200-l-enrolement-webauthn-se-fait-en-quatre-etapes.md) | Assistant WebAuthn | Non |
| [0201](../../adr/0201-le-terminal-web-ssh-passe-par-la-gateway.md) | Terminal web SSH | Oui |
| [0202](../../adr/0202-l-explorateur-sftp-du-navigateur-passe-par-le-proxy-et-s-audite.md) | Explorateur SFTP | Oui |
| [0203](../../adr/0203-les-snippets-sont-gardes-cote-serveur-et-ne-s-executent-jamais-seuls.md) | Snippets | Oui |
| [0204](../../adr/0204-les-tunnels-ssh-locaux-sont-bornes-par-une-politique-de-compte.md) | Tunnels SSH | Oui |
| [0205](../../adr/0205-une-session-s-observe-en-lecture-seule-par-le-proxy.md) | Observation | Oui |
| [0206](../../adr/0206-la-prise-en-main-d-une-session-est-explicite-visible-et-bornee.md) | Prise en main | Oui |
| [0207](../../adr/0207-une-session-ouverte-par-un-administrateur-pour-un-tiers-garde-les-deux-identites.md) | Session pour un tiers | Oui |
| [0208](../../adr/0208-la-latence-de-l-ecran-se-mesure-par-un-message-du-protocole.md) | Latence de l'écran | Oui |
| [0209](../../adr/0209-chaque-redirection-rdp-est-fermee-par-defaut-et-s-ouvre-par-son-propre-adr.md) | Redirections RDP | Oui |
| [0210](../../adr/0210-le-multi-ecran-rdp-porte-une-disposition-de-moniteurs-bornee.md) | Multi-écrans | Oui |
| [0211](../../adr/0211-le-catalogue-porte-l-etat-et-les-tags-des-cibles-mesures-cote-serveur.md) | État et tags des cibles | Oui |
| [0212](../../adr/0212-le-journal-d-audit-se-lit-par-la-gateway.md) | Journal d'audit | Oui |

Les autres mentions [Cible] (familles de ressources supplémentaires, santé du parc, politiques avancées) sortent du périmètre de cette proposition : elles relèvent de la roadmap et n'ont pas d'ADR ici.

## Règles qui s'appliquent à tous les écrans

- Aucune valeur simulée ni fonction [Cible] visible dans une construction de production.
- Le navigateur n'appelle que la Gateway, en même origine ; aucune connexion directe à une cible.
- Les routes et fonctionnalités existantes sont préservées.
- Aucun ticket, jeton, secret ni texte de presse-papiers dans l'URL ou le stockage local.
- Catalogues FR et EN complets ; aucun texte en dur.

## Régénérer les maquettes

Les SVG sont produits depuis `sources/` : Chromium met chaque page en forme, le script la convertit en tracés et en texte, avec Inter et IBM Plex Mono réduites aux glyphes utilisés et embarquées (licence OFL). Ne pas retoucher un SVG à la main : modifier sa source, puis

```bash
node scripts/proposition-ui-ux-maquettes.mjs        # toutes les planches
node scripts/proposition-ui-ux-maquettes.mjs 05 06  # celles qui commencent par 05 et 06
```

Prérequis : Playwright avec Chromium (`CHROMIUM_PATH` désigne un autre binaire au besoin), Python 3 avec `fonttools` et `brotli`.

## Phase 5 — prototype et passage vers la production

- [Lot 1 — validation des parcours et responsive](phase-5-lot-1-validation.md)
- [Lot 2 — variantes responsive et harmonisation](phase-5-lot-2-responsive.md)
- [Lot 3 — interactions et états de workflow](phase-5-lot-3-interactions.md)
- [Lot 4 — accessibilité et UX de sécurité](phase-5-lot-4-accessibilite-securite.md)
- [Lot 5 — synthèse finale](phase-5-lot-5-synthese.md)
- [Lot 5 — backlog priorisé](phase-5-lot-5-backlog.md)

Le prototype `web/ui-prototype` reste une référence d'expérience ; les applications de production et leurs contrats API demeurent la source de vérité.
