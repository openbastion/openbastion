# 02 — Portail : hub de ressources

**Statut** [Livré] ; état et tags des cibles [Cible] (ADR-0211) · **Route** `/resources?protocol=&favorites=&q=` · **Décision** [ADR-0196](../../../adr/0196-le-portail-accueille-par-les-ressources-les-favoris-locaux-et-la-reprise.md)

![Hub de ressources : recherche, protocole, favoris, cartes de comptes avec une action chacune](../images/02-portail-ressources.svg)

## Fonctionnalités

| Fonctionnalité | Statut |
| --- | --- |
| Catalogue en tableau, recherche par nom, identifiant et protocole | [Livré] |
| Vue en cartes ou tableau, filtre de protocole, case Favoris et recherche dans l’URL | [Livré] |
| Favoris locaux limités aux identifiants de comptes | [Livré] |
| État, latence et tags des cibles | [Cible], [ADR-0211](../../../adr/0211-le-catalogue-porte-l-etat-et-les-tags-des-cibles-mesures-cote-serveur.md) |
| Fichier `.rdp`, adresse de la cible | [Écarté] |

## Comportements et interactions

- La recherche prend le focus par `/` (hors champ de saisie, `aria-keyshortcuts`). Le portail n'a pas de recherche globale `Ctrl/Cmd+K` : elle reste propre à l'Admin UI.
- La bascule Cartes ou Tableau ne change pas les données ; la vue par défaut reste le tableau.
- Une carte : nom et étoile, identifiant en mono discret, protocole, badge « Requise » seulement si l'approbation l'est, puis l'action à sa largeur. Le tableau garde « Requise » ou « Non requise ».
- Les filtres et la recherche sont portés par l'URL, donc partageables et restaurés par « Précédent ».
- Étoile : bouton à bascule (`aria-pressed`), utilisable au clavier.
- Une seule action par carte, principale (pleine) seulement pour reprendre une session :

| Situation du compte | Action |
| --- | --- |
| Session active | **Se connecter** (SSH) ou **Ouvrir l'écran** (RDP, VNC), action principale |
| Demande en attente | **Voir la demande**, action secondaire |
| Aucune | **Demander l'accès**, action secondaire, formulaire prérempli (`/requests?account=<id>`) |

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
