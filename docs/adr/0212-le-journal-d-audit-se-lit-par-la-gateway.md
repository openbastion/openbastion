# ADR-0212 — Le journal d'audit se lit par la Gateway, vérifié, borné et lui-même audité

**Statut** `Accepté, mis en œuvre` · proposé le 11 décembre 2026, accepté le 23 décembre 2026 par le propriétaire du projet (« Accepter ADR-0212 »). Routes de la Gateway et de l'Audit Service et onglet Journal de l'Admin UI livrés le 23 décembre 2026.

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

## Mise en œuvre — 23 décembre 2026, partie serveur

Choix faits à la mise en œuvre, renversables :

- **Droit** : action `audit:journal:read` sur la ressource `audit:journal:all`, la même pour la liste et le détail. Capacité `audit.journal` dans `GET /auth/me/capabilities`.
- **Routes internes** : `POST /audit/v1/journal/search` et `/audit/v1/journal/event`, ouvertes à `api-gateway` seul.
- **Liste blanche, version 1** : identifiant, heure, acteur, action, résultat, type et identifiant de ressource, émetteur, et l'indication qu'une ressource est retenue. Aucun détail : les tickets, notes, adresses et motifs y vivent. Le champ `details` du schéma `AuditEvent`, documenté mais jamais servi, sort donc du contrat. La signature n'est donnée que par le détail.
- **Nom saisi à la connexion** : retenu (`resourceWithheld`) pour tout événement de type `login`. On y trouve parfois un mot de passe tapé dans le mauvais champ. Conséquence : le journal montre qu'une connexion a été refusée, pas sous quel nom. L'événement complet reste dans la chaîne.
- **Pagination** : par numéro de page, comme au contrat, sur une fenêtre que la réponse rend fermée. Chaque lecture ajoute un événement ; redonner la fenêtre rend les pages stables, sans curseur.
- **Filtres** : exacts ; un paramètre inconnu, vide ou répété est refusé.
- **Concurrence** : 2 lectures à la fois par Audit Service, la suivante reçoit `429`.
- **Non audités** : un refus `403` (comme pour ADR-0113 et ADR-0160) et un événement inconnu (`404`), qui ne servent rien.

**Coût mesuré** (conteneur cloud à 4 cœurs, PostgreSQL 16 local) : sur 100 000 événements, une lecture prend 0,39 à 0,51 s (9 lectures : première page, dernière page, événement le plus ancien). Le coût suit la taille de l'historique, pas celle de la page.

## Mise en œuvre — 23 décembre 2026, Admin UI

Choix renversables :

- **Une lecture à l'ouverture de l'onglet**, sur les 7 derniers jours, puis à chaque geste : recherche, page, détail. Sans la permission, l'onglet la nomme et ne lit rien.
- **La fin de la fenêtre vient du serveur** quand le dernier jour demandé est aujourd'hui : l'horloge du navigateur ne décide pas. Les pages suivantes reprennent la fenêtre rendue par la première.
- **Heures en UTC**, comme les jours demandés.
- **Acteur affiché par son identifiant.** Le nom d'annuaire demanderait une autre lecture auditée à chaque page, sous un autre droit (ADR-0214).
- **Commandes retirées** : la recherche libre et l'export CSV de l'écran de référence n'ont pas de contrat ; leurs champs désactivés sont supprimés.

## Note — 23 décembre 2026, liste blanche version 2

[ADR-0224](0224-plusieurs-sessions-actives-se-terminent-en-un-geste-avec-un-motif.md) ajoute deux champs au détail d'un événement : `terminationReason` et `terminationBatchId`, pour un `session.terminate` de terminaison groupée. La liste et les autres actions ne changent pas.
