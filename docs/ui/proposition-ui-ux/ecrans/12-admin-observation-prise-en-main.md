# 12 — Admin : observation et prise en main (cible)

**Statut** [Cible] : aucune capacité côté serveur. **Aucun bouton en production** · **Route** `/sessions/:sessionId/observe`, créée avec la fonction · **Décisions** [ADR-0205](../../../adr/0205-une-session-s-observe-en-lecture-seule-par-le-proxy.md), [ADR-0206](../../../adr/0206-la-prise-en-main-d-une-session-est-explicite-visible-et-bornee.md)

![Maquette cible : choix du mode côté administrateur, consentement et bannière côté utilisateur](../images/12-cible-observation-prise-en-main.png)

## Modes

| Mode | Principe | ADR |
| --- | --- | --- |
| Observation (Shadow) | Lecture seule, aucune entrée injectée | 0205 |
| Contrôle partagé | Administrateur et utilisateur agissent, chaque entrée attribuée | 0206 |
| Contrôle exclusif | Entrées de l'utilisateur suspendues, restitution explicite | 0206 |

## Comportements et interactions

- Motif et ticket obligatoires ; step-up MFA avant l'envoi ; durée maximale.
- États affichés : demande envoyée, attente du consentement, refusée ou expirée, observation, contrôle, restitution, fin.
- L'interface n'annonce jamais « contrôle obtenu » avant la confirmation du serveur.
- Côté utilisateur : demande de consentement ou notification selon la politique, puis une bannière avec le mode, l'administrateur et le motif, **non masquable**.

## États et erreurs

Refus, expiration, audit ou enregistrement indisponible : aucune intervention, ou fin immédiate de l'intervention en cours.

## Permissions

Politiques distinctes pour observer et pour prendre la main.

## Limite de la maquette

Elle illustre l'intention. Noms, durées et motifs sont des données d'illustration.
