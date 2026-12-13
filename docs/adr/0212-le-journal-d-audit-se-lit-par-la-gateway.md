# ADR-0212 — Le journal d'audit se lit par la Gateway, vérifié, borné et lui-même audité

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — OpenAPI décrit `GET /audit/events` et `GET /audit/events/{eventId}`, mais aucun code Go ne les route ; l'Admin UI affiche le journal comme indisponible. Touche ADR-0123 (proposé : projections cloisonnées), ADR-0160 (rapport calculé sur la chaîne vérifiée), ADR-0023 (lectures auditées).

**Décision**

1. La Gateway sert les deux routes à partir de la chaîne d'audit vérifiée, avec les filtres au contrat (`actor`, `action`, `dateFrom`, `dateTo`), fenêtre de 31 jours au plus et pages de 100 au plus.
2. Droit propre (ressource et action, ADR-0114). La lecture est auditée avant d'être servie.
3. Seuls des champs en liste blanche sortent ; aucun secret ni contenu de session.
4. Chaîne non vérifiable ou audit indisponible : `503`, jamais une page partielle.
5. L'export et les filtres hors contrat (résultat, type structuré) sont hors de ce lot.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) La vérification de la chaîne coûte à chaque lecture ; le coût est à mesurer sur un journal volumineux. La lecture du journal alimente le journal. Pas d'export.

**Alternatives envisagées**

- **Interroger l'index de recherche** (OpenSearch) : rapide, mais sans preuve d'intégrité.
- **Retirer les routes du contrat** : cohérent avec le code, mais laisse l'audit sans lecture dans l'interface.


## Précisions contractuelles — lecture fail-closed

La Gateway vérifie l'identité, la capacité propre définie par l'ADR et les filtres avant de demander la lecture au composant d'audit. Les événements retournés proviennent de la chaîne vérifiée, jamais d'une projection ou d'un index non vérifié présenté comme source de preuve. L'événement décrivant la lecture est acquitté avant la réponse HTTP ; si cet événement ne peut pas être écrit, si la chaîne ne peut pas être vérifiée ou si une dépendance nécessaire à cette vérification est indisponible, la Gateway retourne `503` sans corps partiel ni curseur réutilisable. Les champs exposés sont une liste blanche versionnée ; les valeurs brutes, secrets, contenus de session, tickets, jetons et données sensibles sont exclus. La même autorisation dédiée s'applique à la liste et au détail dans le périmètre de cet ADR ; toute séparation future des droits nécessite une décision explicite et une mise à jour OpenAPI. Chaque page est bornée côté serveur.
