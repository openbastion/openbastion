# 10 — États et erreurs communs

**Statut** [Interface] ; les messages par code des sessions du portail sont [Livré]. Règle commune à tous les écrans ; pas d'ADR propre.

![Dix états communs : chargement, vide, filtres, troncature, 409, 401, 403, 503, 429, réponse incertaine](../images/10-etats-et-erreurs.png)

| Cas | Comportement attendu |
| --- | --- |
| Chargement | Squelette ; actions dépendantes désactivées |
| Vide | Phrase explicite et action utile ; distinguer « rien » de « rien avec ces filtres » |
| `401` | Session expirée : retour à la connexion, destination conservée |
| `403` | « Vous n'avez pas ce droit », sans détail sur la ressource |
| `404` | Introuvable ; revenir à la liste |
| `409` | État changé ailleurs : proposer d'actualiser |
| `422` | Hors bornes : dire quoi réduire |
| `429` | Afficher `retryAfter` quand il est fourni |
| `503` | Service indisponible : rien n'a été fait, réessai manuel |
| Réponse incertaine | Vérifier la liste avant de réessayer |

## Règles

- Un clic, une requête. Aucune mutation rejouée automatiquement. Aucun succès avant la réponse du serveur.
- L'interface masque ou grise par confort ; le serveur décide. Capacités non chargées : actions désactivées.
- Navigation clavier complète, focus rendu à l'élément d'origine, annonces `aria-live`, jamais d'information par la seule couleur.
- Textes FR et EN ; le message brut du serveur n'est pas affiché. Dates et nombres par `Intl`, audit en UTC ISO 8601.
