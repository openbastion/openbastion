# 02 — Portail : hub de ressources

**Statut** [Interface] · **Route** `/resources?protocol=&favorites=&q=` · **Décision** [ADR-0196](../../../adr/0196-le-portail-accueille-par-les-ressources-les-favoris-locaux-et-la-reprise.md)

![Hub de ressources : recherche, filtres, cartes de comptes et favoris](../images/02-portail-ressources.png)

## Fonctionnalités

| Fonctionnalité | Statut |
| --- | --- |
| Catalogue en tableau, recherche par nom, identifiant et protocole | [Livré] |
| Vue en cartes ou tableau, filtres Tous, Favoris, SSH, RDP, VNC et recherche dans l’URL | [Livré] |
| Favoris locaux limités aux identifiants de comptes | [Livré] |
| État, latence et tags des cibles | [Cible], [ADR-0211](../../../adr/0211-le-catalogue-porte-l-etat-et-les-tags-des-cibles-mesures-cote-serveur.md) |
| Fichier `.rdp`, adresse de la cible | [Écarté] |

## Comportements et interactions

- La recherche prend le focus par `/` (hors champ de saisie) ; `Ctrl/Cmd+K` ouvre la recherche globale.
- La bascule Cartes ou Tableau ne change pas les données.
- Les filtres et la recherche sont portés par l'URL, donc partageables et restaurés par « Précédent ».
- Étoile : bouton à bascule (`aria-pressed`), utilisable au clavier.
- Une seule action principale par carte :

| Situation du compte | Action |
| --- | --- |
| Session active | **Reprendre** |
| Demande en attente | **Voir la demande** |
| Aucune | **Demander l'accès**, formulaire prérempli (`/requests?account=<id>`) |

- Aucune connexion en un clic : une demande exige une justification et une durée.

## Favoris

- Stockés dans le navigateur, clé versionnée et propre à l'identité, identifiants de comptes seuls.
- Un favori absent du catalogue est masqué ; il n'est purgé que si le catalogue est complet.
- Stockage refusé par le navigateur : favoris gardés en mémoire, avec la mention « non conservés ».

## États et erreurs

| Cas | Comportement |
| --- | --- |
| Chargement | Squelette |
| Catalogue vide | « Aucun compte ne vous est attribué » |
| Aucun résultat | « Effacer les filtres » |
| Catalogue tronqué (`truncated`) | Bandeau : la recherche ne couvre pas tout |
| `401`, `422`, indisponible | Table commune ([10](10-etats-et-erreurs.md)), avec « Réessayer » |

## Permissions

Le catalogue est filtré par le serveur. Le navigateur n'ajoute aucun droit.

## Données et contrats

`GET /me/accounts` : `id`, `name`, `protocol`, `approvalRequired`, `truncated`, 500 comptes au plus. Aucun hôte, état, tag ni dernière connexion.

## Navigation et textes

Espace de clés `resources.favorites`. Le hub SSH est cette vue filtrée sur `protocol=ssh`, pas une autre application.

## Limite de la maquette

Les identifiants et les noms affichés sont des données d'illustration.
