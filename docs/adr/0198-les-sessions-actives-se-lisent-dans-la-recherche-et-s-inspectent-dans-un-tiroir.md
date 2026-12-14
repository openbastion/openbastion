# ADR-0198 — Les sessions actives se lisent dans la recherche auditée et s'inspectent dans un tiroir

**Statut** `Accepté` · 13 décembre 2026 · accepté par le propriétaire du projet (« Go pour la prochaine étape »). La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)). Mise en œuvre autorisée par incréments.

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

## 2026-12-13 — incrément 1 : liste des sessions actives

La vue `live` ajoute une liste obtenue par `GET /sessions/search?status=active`, avec fenêtre glissante de 24 heures par défaut, filtres manuels et pagination par curseur. L'actualisation est exclusivement déclenchée par l'opérateur. Chaque réponse reste soumise aux règles d'autorisation et d'audit du Session Broker ; une erreur (notamment `503`) efface les résultats et ne laisse aucune ligne partielle ou périmée affichée. Le nom du compte est résolu via `GET /vault/accounts` uniquement lorsque `accounts.list` est accordé ; sinon l'identifiant du compte est affiché. Le filtre `q` porte sur les champs indexés du Broker, dont l'identifiant de compte, pas sur le nom Vault résolu côté client.

Le contrat `Session` est réaligné : le Broker émet `createdAt` depuis les métadonnées de session ; `targetHost` est retiré du schéma OpenAPI, car le Broker ne le sert pas et l'écran affiche le compte cible, pas l'hôte.

L'incrément 2 implémente le tiroir `?inspect=<id>` et ses quatre onglets. La navigation est pilotée par le paramètre d'URL : le lien est partageable, mais le destinataire ne voit que les données que ses propres droits lui permettent de lire. L'ouverture appelle une fois `GET /sessions/{id}` ; une erreur ou un refus n'affiche aucun détail résiduel. Le composant de dialogue restaure le focus à la fermeture et répond à `Échap`.

L'onglet Activité n'est proposé que lorsque la capacité UI `recordings.read` est accordée. Cette capacité est une indication de visibilité calculée sur le préfixe `recording:session:` ; elle ne constitue jamais une autorisation pour la session inspectée. Chaque appel à `GET /sessions/{id}/recording?page=N&pageSize=20` reste autorisé sur la ressource exacte `recording:session:{id}` par le Command Recorder, qui écrit l'événement d'audit avant de répondre. Un refus `403` est explicite et aucun résultat antérieur n'est conservé. Les pages sont chargées à la demande, 20 commandes par page (maximum contractuel 100), avec actualisation manuelle seulement. L'heure de lecture est affichée ; les commandes restent du texte inerte.

L'onglet Contrôle réutilise `SessionDetail` et ses actions existantes, avec une barre d'actions fixe en bas du tiroir ; les routes du Gateway et les services restent seuls arbitres des droits. L'ouverture d'un écran ferme le tiroir avant d'afficher le viewer existant. L'onglet Sécurité ne présente que les métadonnées réellement servies par le contrat (Break-Glass, approbation et décision), avec des liens vers les alertes et, si la capacité est accordée, les revues d'accès d'urgence. Il n'invente ni politique effective, ni télémétrie, ni statut de revue absent du contrat.


## Précisions contractuelles — recherche et inspection

La route, les paramètres et le schéma OpenAPI doivent décrire exactement la réponse effectivement émise par le Session Broker. En particulier, aucun champ tel que `targetHost` ne doit rester documenté s'il n'est pas produit et autorisé ; `createdAt` doit avoir une source serveur définie et un format stable. Le test de contrat compare le JSON réel à OpenAPI, et non seulement le schéma isolément.

Les filtres visibles (état, fenêtre temporelle, pagination et recherche) sont transmis au serveur ; les valeurs partageables sont reflétées dans l'URL sans secret, jeton ni donnée sensible. La fenêtre maximale de 31 jours, la page de 50 résultats et la limite d'examen de 500 sessions par page restent celles du contrat ADR-0080 et sont validées côté serveur. La recherche conserve la règle d'autorisation existante : les lectures servies au titre d'une politique sont auditées avant réponse et échouent sans réponse si l'événement ne peut être écrit ; les lectures du demandeur et du décideur suivent les exemptions déjà définies par le contrat, sans leur ajouter artificiellement une obligation d'audit. L'ouverture du tiroir déclenche une seule lecture ; l'onglet Activité ne charge qu'un instantané autorisé par `recording:session:read`, jamais le contenu d'enregistrement complet par simple ouverture.

## 2026-12-14 — validation de l'incrément 2

Validation locale de l'incrément : `npm run typecheck` réussi ; `npm test` réussi (60 fichiers, 488 tests) ; `npm run build` réussi (avertissement existant de chunk JavaScript supérieur à 500 kB). Les tests ciblés couvrent la lecture unique à l'ouverture, l'absence de lecture anticipée de l'activité, la pagination, le refus `403`, l'échec de lecture du détail, l'ouverture par URL, la réouverture depuis la ligne et la restauration du focus. Aucun contrat serveur ni aucune migration n'est ajouté par cet incrément.
