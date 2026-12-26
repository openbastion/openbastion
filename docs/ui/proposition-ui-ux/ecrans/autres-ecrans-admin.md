# Admin UI : autres écrans

**Statut** [Livré] sauf mention. Les routes ne changent pas.

## Coque

- Navigation, favoris de destinations, thème, densité, onglet par défaut, `Alt+Maj+1` à `6`, palette `Ctrl/Cmd+K`.
- Défaut à corriger : ces raccourcis s'exécutent aussi quand l'écran distant a le focus ([ADR-0197](../../../adr/0197-l-ecran-distant-a-un-hud-et-jusqu-a-quatre-sessions-ouvertes.md)).

## `/overview` — Vue d'ensemble

- Indicateurs et table issus de l'API publique ; chaque carte a ses propres états.
- Une carte sans source dit ce qui manque et n'affiche jamais zéro à la place d'une donnée absente.
- Carte des alertes de session pour qui peut les lire [Interface].
- Compteur temps réel du parc, latence, débit, santé des passerelles, courbes [Cible].

## `/sessions/:view` — autres vues

| Vue | Comportement | Droit |
| --- | --- | --- |
| `mine` | Ses sessions ; en ouvrir une renvoie vers `live` | Les siennes |
| `history` | Recherche filtrée et paginée | Sessions lisibles, lectures par politique auditées |
| `recordings` | Rejeu des commandes et de la vidéo | `recordings.read`, sinon vue absente |
| `alerts` | Alertes et acquittement | Contrôlé par le serveur |
| `reviews` | Revue des Break-Glass | `sessions.reviewBreakGlass`, sinon vue absente |

## `/access/:view` et `/infrastructure`

- Ressources et comptes : adresse, protocole, approbation, état du compte.
- Droits par vue : `resources` et `accounts` (`accounts.list`), `policies` (`policies.create` ou `policies.read`), `requests` (`sessions.approve`), `hierarchy` (`approvalHierarchy.*`), `users` (`users.read`). Une vue sans droit est absente, et `/access` ouvre sur la première permise.
- Utilisateurs (ADR-0229) : chercher, créer, rôles, désactiver, réactiver, code d'activation ; un geste qui donne un accès demande le second facteur.
- Politiques (ADR-0225) : lister avec filtres ; « Pourquoi cet accès ? », pour des rôles ou un utilisateur ; essayer une politique, avant et après, sans la créer ; créer. Lire demande `policies.read`, créer `policies.create`. Créer une autorisation demande le second facteur, dans une fenêtre qui montre la politique envoyée (ADR-0232). Retirer (ADR-0231) demande `policies.withdraw` : une fenêtre montre l'essai du retrait, dit si un accès est pris ou rendu, demande le motif puis, pour un refus, le second facteur. La modification n'est pas au contrat.
- Santé, charge, passerelles, maintenance, bases de données, Kubernetes, matrice à priorités [Cible].

## `/audit/:view`

- Rapport d'activité privilégiée ; l'onglet Preuves renvoie aux enregistrements ; l'onglet Rétention dit que la durée n'est pas exposée.
- Le journal montre les événements réels, filtrés par période, action et acteur, avec un détail signé ([ADR-0212](../../../adr/0212-le-journal-d-audit-se-lit-par-la-gateway.md)).

## `/security` et `/settings/:view`

- Posture des comptes, paramètres, thème, densité, langue.
- Statut de disponibilité, IP source, changement de tenant, renouvellement de certificat, préférences RDP globales [Cible]. Le réglage d'écran RDP reste **par compte** (ADR-0132).

## Écrans simulés existants

Les écrans simulés de `pages/mockup/` sont supprimés depuis le 23 décembre 2026 : [ADR-0195](../../../adr/0195-la-construction-de-production-ne-contient-aucun-ecran-simule.md).

## États et erreurs

[Table commune](10-etats-et-erreurs.md).
