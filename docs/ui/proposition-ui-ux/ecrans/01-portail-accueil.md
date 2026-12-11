# 01 — Portail : accueil et reprise rapide

**Statut** [Interface] · **Route** `/` sous `/portal` · **Décision** [ADR-0196](../../../adr/0196-le-portail-accueille-par-les-ressources-les-favoris-locaux-et-la-reprise.md)

![Accueil du portail : reprise rapide, demande en attente, favoris et compteurs du catalogue](../images/01-portail-accueil.png)

## Fonctionnalités

| Fonctionnalité | Statut |
| --- | --- |
| Identité, rôles et compteurs de comptes | [Livré] |
| Reprise rapide des sessions actives | [Interface] |
| Rappel des demandes en attente | [Interface] |
| Section Favoris | [Interface] |

## Comportements et interactions

- Les cartes de reprise sont triées par échéance la plus proche : compte, protocole, temps restant, rafraîchi toutes les 30 s.
- Action principale : **Obtenir un ticket** (SSH), **Ouvrir l'écran** (RDP, VNC).
- **Terminer** demande une confirmation qui nomme le compte.
- Reprendre ouvre une **nouvelle connexion** à une session encore active. Rien ne promet de retrouver l'état du terminal.
- Les seuls états de session sont : en attente, active, expirée, terminée, refusée.
- « Voir la demande » mène à la liste des demandes.

## États et erreurs

| Cas | Comportement |
| --- | --- |
| Chargement | Squelette, actions désactivées |
| Aucune session active | Une ligne discrète, pas de grand bloc vide |
| Erreur de lecture des sessions | Message limité à la section, avec « Réessayer » ; le reste de l'accueil reste utilisable |
| `401` | Retour à la connexion, destination conservée |

## Permissions

L'appelant ne voit que ses propres sessions. Le serveur filtre le catalogue.

## Données et contrats

`GET /me/sessions?status=active`, complété par les demandes en attente ; les noms de comptes viennent de `GET /me/accounts`.

## Navigation et textes

Espace de clés `resume` dans le catalogue FR/EN du portail (ADR-0184). Durées par `Intl`.
