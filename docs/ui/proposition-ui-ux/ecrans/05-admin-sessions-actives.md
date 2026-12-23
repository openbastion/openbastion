# 05 — Admin : sessions actives consultables

**Statut** [Livré] (liste active, incrément 1 ; tiroir, incrément 2) · **Route** `/sessions/live` sous `/ui` · **Décision** [ADR-0198](../../../adr/0198-les-sessions-actives-se-lisent-dans-la-recherche-et-s-inspectent-dans-un-tiroir.md)

![Liste des sessions actives que l'appelant peut consulter](../images/05-admin-sessions-actives.svg)

## Fonctionnalités

| Fonctionnalité | Statut |
| --- | --- |
| Terminer une session | [Livré] |
| Terminer les sessions cochées de la page, avec un motif | [Livré] ([ADR-0224](../../../adr/0224-plusieurs-sessions-actives-se-terminent-en-un-geste-avec-un-motif.md)) |
| Liste lisible des sessions actives | [Livré] (recherche auditée, fenêtre bornée, actualisation manuelle) |
| Inspecter | [Livré], [écran 06](06-admin-inspection.md) |
| Latence, FPS, inactivité, IP source | Aucune colonne |
| Verrouiller, déconnecter sans terminer, mise à jour en direct | [Cible] |

## Vue existante à préserver [Livré]

La vue `live` garde la file des demandes en attente (avec sa troncature), la recherche par identifiant, le panneau de détail (approuver, rejeter, retirer, terminer, écran) et le bouton « Nouvelle demande ». La liste des sessions actives s'y ajoute.

La file « Demandes à décider » sert l'administrateur qui est aussi approbateur. Ce n'est pas la place ordinaire d'une décision : l'approbateur, en général le responsable du demandeur, décide dans le portail, rubrique Approbations ([écran 14](14-portail-approbations.md)). Les deux lisent la même liste du serveur (`GET /sessions?status=pending_approval`), qui ne montre que ce que l'appelant peut décider.

## Comportements et interactions

- Titre : « Sessions actives que vous pouvez consulter ». La liste n'est pas « toutes les sessions du parc ».
- Colonnes : demandeur, compte cible, protocole, statut, échéance, Break-Glass, ticket.
- Actualisation **manuelle**, avec l'heure de la dernière lecture : chaque session lue au titre d'une politique est auditée.
- Pagination par curseur, 50 résultats au plus. Une page peut en contenir moins : « Suite » reste proposé tant que `next` n'est pas vide.
- Filtres : protocole, texte (3 caractères au moins), fenêtre de création (31 jours au plus).
- `Entrée` ou « Inspecter » ouvre le tiroir.
- Une case par ligne et une pour la page affichée, jamais pour toutes les pages. La sélection se vide avec une autre recherche ou une autre page.
- « Terminer la sélection » donne le nombre, les comptes et les sessions break-glass, et demande un motif. Ensuite, un résultat par session ; seules les « Non confirmée » restent cochées.

## États et erreurs

| Cas | Comportement |
| --- | --- |
| Aucune session lisible | « Aucune session active que vous puissiez consulter » |
| Aucun résultat filtré | « Effacer les filtres » |
| `503` (autorisation ou audit indisponible) | Aucune ligne affichée |
| Terminaison groupée sans réponse sûre (réseau, `5xx`) | Dire que des sessions ont pu être coupées ; proposer de renvoyer le même lot |
| `409` sur Terminer | État changé ailleurs : proposer d'actualiser |

## Permissions

Lecture : ses sessions, celles qu'il a décidées, celles d'un compte où il détient `session:read`. Terminer : `sessions.terminate` ou demandeur.

## Données et contrats

`GET /sessions/search?status=active&from=…&to=…`. La réponse ne contient que des identifiants pour le demandeur et le compte ([écarts](../proposition.md#11-écarts-constatés-après-la-validation)).

## Limite de la maquette

Les noms de comptes sont résolus depuis le Vault uniquement si `accounts.list` est accordé ; sinon l'identifiant est affiché. Le texte de recherche interroge les champs du Session Broker (dont l'identifiant de compte), pas le nom Vault résolu côté client. La maquette ne montre que la nouvelle liste : la file des demandes et la recherche par identifiant ne sont pas retirées.
