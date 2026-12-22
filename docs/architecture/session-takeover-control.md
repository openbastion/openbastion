# Prise en main de session — ADR-0206

La prise en main reprend le modèle de sécurité Shadow (ADR-0205) mais ajoute une capacité
distincte : l'administrateur agit dans la session graphique avec une identité vérifiée.

## Contrat serveur

- RDP et VNC uniquement.
- Deux modes : `shared` et `exclusive`.
- Deux droits distincts : `session:takeover` à la place de `session:observe`.
- Step-up MFA, justification et référence de ticket obligatoires.
- Consentement explicite par défaut ; une politique de notification seule reste explicite.
- Durée maximale de 15 minutes, imposée par le Broker, sans prolongation automatique.
- L'audit de début précède toute prise en main effective.
- La perte d'audit ou d'acquittement d'enregistrement restitue immédiatement le contrôle.
- Toute entrée conserve l'acteur réel (demandeur ou administrateur) dans la trace.

## Projections

`session_takeover_requests` porte la demande courante. `sessions.takeover_request_id` et
`sessions.takeover_state_digest` lient cette projection à la métadonnée signée ADR-0116.
Anciennes lignes sans état restent encodées comme avant.

## Restitution

La restitution est une transition serveur confirmée par `/takeover-requests/{requestId}/restore`.
L'expiration, la révocation et la perte de l'enregistrement utilisent les mêmes raisons terminales
et remettent le contrôle au demandeur. La fermeture seule du panneau UI ne déclare jamais la fin.
