# 03 — Portail : mes sessions et ticket SSH

**Statut** [Livré], à préserver · **Route** `/sessions` (`?open=<id>` en [Interface])

![Mes sessions avec le panneau du ticket SSH et les commandes de transfert](../images/03-portail-sessions-ticket.png)

## Fonctionnalités

| Fonctionnalité | Statut |
| --- | --- |
| Liste filtrable par état, pagination par curseur | [Livré] |
| Ticket SSH à usage unique pour un client natif | [Livré] |
| Transferts `sftp`, `scp`, `rsync` par le proxy | [Livré] (ADR-0170, ADR-0082) |
| Terminaison avec confirmation | [Livré] |
| Ouverture directe d'une session par l'URL | [Interface] |
| Terminal dans le navigateur | [Cible], [écran 11](11-portail-terminal-ssh.md) |

## Comportements et interactions

- Le ticket, l'hôte, le port et l'échéance s'affichent dans un panneau qui disparaît à l'expiration, au masquage ou quand on quitte la page. Rien n'est stocké.
- Le ticket sert une seule fois, pour une connexion.
- Le panneau dit ce qui est enregistré : nom, taille et SHA-256 de chaque fichier (SFTP, scp) ; pour rsync, dossier, options et résultat. Le contenu n'est pas conservé.
- Une page invalide renvoyée par le serveur est rejetée en entier.
- RDP et VNC : écran intégré ([écran 04](04-portail-ecran-rdp-vnc.md)), sans réouverture automatique.

## États et erreurs

`401`, `403`, `404`, `409` (état changé ailleurs), `429`, `503` (rien n'a été ouvert) : [table commune](10-etats-et-erreurs.md). `?open=<id>` inconnu ou non permis : la liste s'affiche avec « Introuvable ».

## Permissions

Ses propres sessions. Le ticket et l'écran sont réservés au demandeur d'une session active.

## Données et contrats

`GET /me/sessions`, `POST /sessions/{sessionId}/connect`.

## Navigation et textes

Jamais de ticket ni de jeton dans l'URL : `?open=` porte seulement l'identifiant de session.
