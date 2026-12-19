# 06 — Admin : tiroir d'inspection (clair et sombre)

**Statut** [Livré] · **Route** `/sessions/live?inspect=<id>` sous `/ui` · **Décision** [ADR-0198](../../../adr/0198-les-sessions-actives-se-lisent-dans-la-recherche-et-s-inspectent-dans-un-tiroir.md)

![Tiroir d'inspection, onglet Activité, thème clair](../images/06-admin-inspection.svg)

![Même tiroir en thème sombre](../images/13-admin-inspection-sombre.svg)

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
- L'activité est un **instantané** daté et paginé (20 entrées par page, jusqu'à la limite contractuelle de 100). L'heure de lecture est affichée ; elle n'est jamais présentée comme un direct.
- Les actions d'écran et les secrets restent soumises aux règles du composant existant et du serveur ; le tiroir ne révèle aucune valeur secrète.
- La capacité `recordings.read` ne fait qu'indiquer si l'onglet Activité peut être proposé ; le Command Recorder vérifie le droit exact `recording:session:read` pour la session.

## États et erreurs

Chargement ; `403` (« ce refus est inscrit à l'audit ») ; `404` ; `503` (rien n'est affiché) ; enregistrement vide ; droit `recording:session:read` absent : onglet Activité non proposé ou refusé pour la ressource exacte. Aucune donnée précédemment chargée n'est conservée après un refus.

## Données et contrats

`GET /sessions/{sessionId}` (identité vérifiée injectée par le Gateway), `GET /sessions/{sessionId}/recording` (page de 20, 100 au plus ; décision d'accès et audit `recording:session:read` par le Command Recorder avant de servir).

## Navigation et textes

`?inspect=<id>` est partageable : le destinataire ne voit que ce que ses droits permettent. Espace de clés `inspect`.

## Réalisation

- [Livré] Ouverture par `?inspect=<id>` et par le bouton « Inspecter » ; fermeture par bouton ou `Échap`, avec restauration du focus vers la ligne.
- [Livré] Lecture du détail à l'ouverture, quatre onglets, activité chargée à la demande, pagination 20 et actualisation manuelle.
- [Livré] États d'erreur fermés, capacités UI utilisées comme indications uniquement ; autorisation de la ressource exacte conservée côté serveur.

## Limite de la maquette

La maquette montre des noms, un nom de cible et l'heure de la demande, que `GET /sessions/{id}` ne renvoie pas ([écarts](../proposition.md#11-écarts-constatés-après-la-validation)).

## Hors périmètre

Télémétrie, politiques effectives résolues, `correlation_id`, tiroir utilisateur : [Cible]. Le lien vers le journal d'audit attend [ADR-0212](../../../adr/0212-le-journal-d-audit-se-lit-par-la-gateway.md).
