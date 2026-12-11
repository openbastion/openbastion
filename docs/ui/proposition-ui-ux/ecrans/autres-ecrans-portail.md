# Portail : autres écrans à préserver

**Statut** [Livré]. Pas de maquette : ces écrans gardent leurs routes et leurs comportements.

## `/requests` — Demandes

- Fonctions : demander une session sur un compte du catalogue, suivre « Mes demandes ».
- Comportements : accordée, en attente ou refusée d'emblée ; `?account=<id>` préremplit le formulaire [Interface].
- États et erreurs : réponse incertaine, vérifier avant de renvoyer ; [table commune](10-etats-et-erreurs.md).
- Permissions : comptes de son catalogue. Pas de Break-Glass dans le portail.

## `/approvals` — Approbations

- Fonctions : lister les demandes en attente, approuver ou rejeter.
- Comportements : confirmation avant décision ; `409` si déjà décidée.
- Permissions : le serveur refuse ce qui n'est pas permis.

## `/activity` — Activité

- Fonctions : historique personnel, sur 7 ou 30 jours, 200 événements au plus.
- Données : chaîne d'audit vérifiée (`GET /me/activity`).
- Permissions : ses propres événements.

## `/profile` — Profil

- Fonctions : identité, clés (renommer), appareils de confiance (révoquer), codes de récupération quand ils sont activés.
- Permissions : son propre compte.

## Coque

Sept destinations, profil, thème, langue et déconnexion. « Mes accès » de la v1 correspond à `/resources`, « Activité récente » à `/activity`, « Favoris » à un filtre et à une section d'accueil. L'indicateur réseau permanent est [Cible].
