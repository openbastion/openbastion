# ADR-0198 — Les sessions actives se lisent dans la recherche auditée et s'inspectent dans un tiroir

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — La vue `live` de l'Admin UI montre la file des demandes en attente, une recherche par identifiant et un panneau de détail (décisions, écran, terminaison). Elle n'a pas de liste des sessions actives. `GET /sessions/search` (ADR-0080) sait la donner pour les sessions que l'appelant peut lire : fenêtre de 31 jours au plus, 50 par page, lectures par politique auditées avant la réponse, `503` sinon. La réponse porte des identifiants (`requestedBy`, `privilegedAccountId`) ; OpenAPI décrit aussi `createdAt` et `targetHost`, que le Session Broker n'envoie pas. Écrans [05](../ui/proposition-ui-ux/ecrans/05-admin-sessions-actives.md) et [06](../ui/proposition-ui-ux/ecrans/06-admin-inspection.md).

**Décision**

1. `/sessions/live` interroge `status=active` sur une fenêtre de création de 24 h par défaut, réglable jusqu'à 31 jours, sous le titre « Sessions actives que vous pouvez consulter ». Actualisation manuelle seulement.
2. Le nom du compte se résout par `GET /vault/accounts` avec `accounts.list` ; sinon l'identifiant s'affiche. Le demandeur s'affiche par son identifiant.
3. Le contrat et le serveur sont réalignés : le Session Broker sert `createdAt` ; `targetHost` est servi ou retiré d'OpenAPI.
4. La file des demandes en attente, la recherche par identifiant et le panneau de détail restent ; la liste des sessions actives s'ajoute à la vue.
5. `?inspect=<id>` ouvre un tiroir à quatre onglets (Résumé, Activité, Contrôle, Sécurité), une lecture à l'ouverture. L'activité est un instantané daté, soumis à `recording:session:read`.
6. Refusé : ligne affichée quand l'audit est indisponible, colonne sans source (latence, FPS, inactivité, IP), actualisation périodique.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) La liste n'est pas exhaustive. Un Break-Glass plus long que la fenêtre choisie n'y paraît pas. Chaque actualisation ajoute des événements d'audit. Le nom du demandeur reste absent : il demanderait une lecture d'annuaire, qui ferait l'objet de son propre ADR. Une page peut être presque vide, le serveur examinant 500 sessions au plus par page.

**Alternatives envisagées**

- **Nouvelle route « toutes les sessions actives »** : second chemin d'autorisation et d'audit pour la même donnée.
- **Rafraîchissement automatique** : multiplie les lectures auditées sans acte de l'opérateur.
- **Flux temps réel** : demande un canal serveur et sa règle d'audit.
