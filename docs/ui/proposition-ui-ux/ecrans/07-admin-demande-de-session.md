# 07 — Admin : demander une session depuis une ressource

**Statut** [Livré] ; champs verrouillés et panneau du ticket SSH [Interface] ; session pour un tiers [Livré] ; identité éphémère [Cible] · **Route** `/access/resources` ; `/sessions/live?request=<accountId>` · **Décision** [ADR-0199](../../../adr/0199-l-admin-ui-demande-une-session-depuis-une-ressource-ticket-et-break-glass-compris.md)

![Formulaire de demande ouvert depuis la liste des ressources](../images/07-admin-demande-de-session.svg)

## Fonctionnalités

| Fonctionnalité | Statut |
| --- | --- |
| Demande de session, approbation, écran RDP/VNC du demandeur | [Livré] |
| « Demander une session » depuis une ressource ou un compte | [Interface] |
| Panneau de ticket SSH dans l'Admin UI | [Interface] |
| Champ Break-Glass | [Interface], contrat existant |
| Session au nom d'un tiers, badge « Admin-Initiated » | [Livré], [ADR-0207](../../../adr/0207-une-session-ouverte-par-un-administrateur-pour-un-tiers-garde-les-deux-identites.md) |
| Identité éphémère | [Cible], ADR à part |
| Test de connectivité, connexion directe | [Écarté] |

## Comportements et interactions

- Le bouton « Nouvelle demande » des sessions reste ; le même formulaire s'ouvre aussi depuis une ressource ou un compte.
- La fenêtre s'intitule « Demander une session » ; le formulaire ne répète pas ce titre à l'écran.
- Depuis une ressource, compte et protocole sont présélectionnés et verrouillés.
- Champs : justification, durée (480 minutes au plus), référence d'approbation (128 caractères au plus, jamais de secret).
- L'administrateur est le **demandeur** : il ouvre ensuite son écran (RDP, VNC) ou obtient un ticket (SSH).
- Break-Glass : proposé avec le droit `sessions.breakglass`, jamais pour RDP ni VNC. Justification de 10 caractères au moins. Par défaut, une seconde personne approuve. Sa durée est bornée par `BREAKGLASS_MAX_MINUTES`, et il est indisponible si la plateforme ne le fixe pas.
- **Pour une autre personne** (droit `sessions.createOnBehalf`) : « Session pour » passe de « Moi » à « Une autre personne ». L'administrateur cherche la personne (`users.read`) ou saisit son identifiant. Ticket obligatoire, justification de 10 caractères à 256 octets, pas de Break-Glass. Lui n'aura ni écran ni ticket.
- Le badge « Ouverte par un administrateur » et le nom de la personne apparaissent dans les listes, le détail et la décision.
- Un clic, une requête : bouton désactivé pendant l'envoi.

## États et erreurs

| Cas | Comportement |
| --- | --- |
| Accordée | Proposer l'écran ou le ticket |
| En attente | Dire qui doit décider et avant quand |
| Refusée | Dire que le serveur refuse, sans détail sur la ressource |
| `409` Break-Glass sur RDP ou VNC | Le champ n'est pas proposé ; un refus du serveur reste expliqué |
| Refusée, pour un tiers | Dire quoi faire selon le code ; ne pas dire pourquoi la personne n'est pas éligible |
| Réponse incertaine | Vérifier « Mes sessions » avant de renvoyer |

## Permissions

`sessions.create`, ou `sessions.createOnBehalf` pour une autre personne ; `accounts.list` pour la vue Ressources. Le serveur reste juge.

## Données et contrats

`POST /sessions` (`breakGlass` existe déjà au contrat ; le formulaire actuel ne l'envoie pas), `POST /sessions/on-behalf`, `GET /directory/users/search`, `POST /sessions/{sessionId}/connect`.

## Limite de la maquette

La case Break-Glass y est marquée « À confirmer » ; la décision de la validation est de la corriger (ADR-0199).
