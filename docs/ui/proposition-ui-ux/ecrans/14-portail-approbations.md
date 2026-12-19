# 14 — Portail : demandes à décider

**Statut** [Livré] (UP-06, 4 décembre 2026) · **Route** `/approvals` sous `/portal` · **Décisions** [ADR-0075](../../../adr/0075-architecture-du-user-portal-et-socle-frontend-partage.md) (UP-06), [ADR-0012](../../../adr/0012-break-glass-l-approbateur-decouvre-les-demandes-en-attente.md), [ADR-0067](../../../adr/0067-une-session-vers-un-compte-qui-l-exige-attend-l-approbation-d-une-autre-personne-avec-un-ticket.md), [ADR-0138](../../../adr/0138-hierarchie-des-approbateurs-administree-dans-openbastion.md)

![Demandes à décider : une demande d'urgence en cours de confirmation, une demande ordinaire avec sa référence](../images/14-portail-approbations.svg)

## Pourquoi dans le portail

L'approbateur d'une demande est une autre personne que le demandeur : son responsable désigné par la hiérarchie des approbateurs (ADR-0067, ADR-0138), ou un approbateur d'urgence (ADR-0012). Ce n'est pas, en général, un administrateur d'OpenBastion. Décider se fait donc dans le portail, l'espace de tout utilisateur : c'est le lot UP-06 d'ADR-0075, livré le 4 décembre 2026. ADR-0075 précise que ce rôle « ne transforme pas le portail en Admin UI » : seules les décisions permises par les contrats publics y sont proposées, dans un parcours séparé et audité.

L'Admin UI garde sa propre file, dans Sessions, vue `live` ([écran 05](05-admin-sessions-actives.md)) : c'est la même liste du serveur, pour un administrateur qui est aussi approbateur. Les décisions ne diffèrent pas d'une application à l'autre ; seule la dérogation d'urgence (« break-glass ») se demande uniquement dans l'Admin UI.

## Fonctionnalités

| Fonctionnalité | Statut |
| --- | --- |
| Liste de ce que le serveur permet de décider, plus proche échéance d'abord | [Livré] |
| Pour chaque demande : compte, type (ordinaire ou urgence), demandeur, protocole, justification, référence, échéance, identifiant | [Livré] |
| Approuver, rejeter, après une confirmation qui dit la suite | [Livré] |
| Liste tronquée au-delà de 100 demandes, et dite telle | [Livré] |
| Noms du compte et du demandeur à la place des identifiants | Non : voir « Limite de la maquette » |

## Comportements et interactions

- La rubrique est proposée à tout utilisateur : aucun rôle n'est lu dans le jeton. Qui n'a aucune autorité obtient une liste vide (« Aucune demande ne vous attend. »), jamais une erreur.
- « Approuver » ou « Rejeter » ouvre une confirmation dans la carte. Elle nomme le compte et dit ce qui suit : la session devient active pour la durée demandée, à partir de maintenant ; ou la demande est refusée définitivement.
- Une décision par clic, jamais renvoyée d'elle-même. Après succès, la demande quitte la liste et un message le dit.
- Une réponse qui ne dit pas si la décision a été prise relit la liste : vérifier avant de décider à nouveau.
- « Actualiser » relit la liste ; rien ne se met à jour tout seul.

## États et erreurs

| Cas | Comportement |
| --- | --- |
| Liste vide | « Aucune demande ne vous attend. » |
| Plus de 100 demandes | Avertissement : seules les 100 premières sont lues |
| `403` sur une décision | Le serveur refuse (sa propre demande, politique d'approbation absente, limite de l'urgence) |
| `404`, `409` | La demande n'existe plus, ou n'attend plus de décision : la liste est relue |
| `429` | Trop d'actions de session en peu de temps : réessayer après le délai donné |
| `503` | La décision n'a pas été prise ; la demande attend toujours |
| `401` | Session de connexion expirée : se reconnecter |

Les autres cas suivent la [table commune](10-etats-et-erreurs.md).

## Permissions

Le serveur décide tout. La liste ne montre que ce que l'appelant peut approuver maintenant : jamais ses propres demandes, seulement les comptes que sa politique couvre (`session-approve:account:<id>`, ou `breakglass-approve:account:<id>` pour une urgence). Approuver ne donne pas accès à la session : seul le demandeur peut s'y connecter.

## Données et contrats

`GET /sessions?status=pending_approval&page=1&pageSize=100`, `POST /sessions/{sessionId}/approve`, `POST /sessions/{sessionId}/reject` (sans corps). Une page hors contrat (ligne invalide, demande non en attente, demande de l'appelant, doublon) est rejetée en entier.

## Navigation et textes

Barre latérale : « Approbations », description « Les demandes que vous pouvez décider ». Titre de la page : « Demandes à décider ». L'accueil du portail ne signale pas les demandes à décider ; il ne rappelle que les demandes de l'utilisateur lui-même.

## Limite de la maquette

L'écran livré affiche l'identifiant du compte (`acc-…`) et celui du demandeur : le contrat de la demande ne porte que des identifiants, et l'approbateur n'a pas forcément le compte dans son catalogue. La maquette montre ces identifiants, comme l'écran livré.
