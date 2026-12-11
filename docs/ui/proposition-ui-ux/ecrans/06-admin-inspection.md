# 06 — Admin : tiroir d'inspection (clair et sombre)

**Statut** [Interface] · **Route** `/sessions/live?inspect=<id>` sous `/ui` · **Décision** [ADR-0198](../../../adr/0198-les-sessions-actives-se-lisent-dans-la-recherche-et-s-inspectent-dans-un-tiroir.md)

![Tiroir d'inspection, onglet Activité, thème clair](../images/06-admin-inspection.png)

![Même tiroir en thème sombre](../images/13-admin-inspection-sombre.png)

## Onglets

| Onglet | Contenu | Condition |
| --- | --- | --- |
| Résumé | Compte cible, protocole, demandeur, justification, ticket, échéance, décision | Droit de lire la session |
| Activité | Commandes enregistrées, lien vers le rejeu | `recordings.read` |
| Contrôle | Ouvrir son écran, saisir un secret, terminer (pied fixe) | Demandeur ou capacité correspondante |
| Sécurité | Approbation, Break-Glass et sa revue, lien vers les alertes | Selon capacités |

## Comportements et interactions

- Ouverture par « Inspecter » ou `Entrée` ; fermeture par `Échap`, avec retour du focus sur la ligne.
- L'en-tête porte l'identifiant copiable et le statut.
- Le tiroir reprend le détail et les actions du panneau existant de la vue `live`, qui reste en place.
- Une seule lecture à l'ouverture, actualisation sur demande, car les lectures sont auditées.
- L'activité est un **instantané** daté et paginé. Elle n'est jamais présentée comme un direct.
- L'écran et le ticket restent réservés au demandeur ; le tiroir le dit.

## États et erreurs

Chargement ; `403` (« ce refus est inscrit à l'audit ») ; `404` ; `503` (rien n'est affiché) ; enregistrement vide ; droit `recording:session:read` absent : onglet Activité non proposé.

## Données et contrats

`GET /sessions/{sessionId}`, `GET /sessions/{sessionId}/recording` (page de 20 par défaut, 100 au plus, audit `recording.read` avant de servir).

## Navigation et textes

`?inspect=<id>` est partageable : le destinataire ne voit que ce que ses droits permettent. Espace de clés `inspect`.

## Limite de la maquette

La maquette montre des noms, un nom de cible et l'heure de la demande, que `GET /sessions/{id}` ne renvoie pas ([écarts](../proposition.md#11-écarts-constatés-après-la-validation)).

## Hors périmètre

Télémétrie, politiques effectives résolues, `correlation_id`, tiroir utilisateur : [Cible]. Le lien vers le journal d'audit attend [ADR-0212](../../../adr/0212-le-journal-d-audit-se-lit-par-la-gateway.md).
