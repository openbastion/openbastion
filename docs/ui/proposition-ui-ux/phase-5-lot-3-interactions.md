# Phase 5 — Lot 3 : interactions et workflows

**Statut : terminé — 27 décembre 2026**

**Périmètre :** prototype `web/ui-prototype/` uniquement. Aucun changement dans l'Admin UI ou le User Portal de production, aucun contrat API modifié, aucune dépendance ajoutée.

## Objectifs

Rendre les transitions de parcours compréhensibles et cohérentes, fournir un retour visible après chaque action, représenter les états d'erreur et empêcher toute confusion entre une action locale de démonstration et une opération PAM réellement exécutée.

## Parcours livrés

### 1. Sessions et inspection — Admin UI

- Les relectures de snapshot présentent un état de chargement local (bouton désactivé et libellé explicite), puis reviennent à l'état prêt. Le timer est nettoyé au démontage du composant.
- La fin de session est présentée comme une simulation locale, précédée d'une confirmation. L'état local et son retour restent visibles même lorsque le tiroir d'inspection est fermé.
- Le verrouillage et la restitution ne changent que l'état de la maquette ; les messages précisent qu'aucune commande proxy, notification ou entrée d'audit n'est déclenchée.
- Les commandes de prise en main sont désactivées dans la liste, les cartes, le tiroir et le panneau de contrôle.
- Le panneau Sécurité rappelle explicitement que la prise en main reste désactivée jusqu'à la validation des prérequis ADR-0206.

### 2. Shadowing et step-up — Admin UI

- Le parcours disponible est l'observation en lecture seule (ADR-0205).
- Les modes Shared et Exclusive sont désactivés dans les contrôles radio et rejetés également par la validation du formulaire si un état non autorisé était injecté.
- Le texte de la maquette rappelle les quatre prérequis ADR-0206 : canal d'entrée RDP/VNC, attribution des entrées et enregistrements au demandeur réel et à l'administrateur opérateur, bandeau persistant visible avec consentement explicite, et restitution E2E.
- Le step-up, le bouton WebAuthn, les réponses de consentement, le refus et l'expiration sont des états de démonstration. Aucun défi cryptographique, appel WebAuthn, flux réel ou événement d'audit n'est produit.
- Les aperçus de notification sont explicitement statiques ; aucun bandeau n'est envoyé à un poste utilisateur.

### 3. Demandes d'accès — User Portal

- Le formulaire est suivi d'une étape de revue avec récapitulatif de la ressource, de la durée, du ticket déclaré et de la justification.
- La confirmation prépare uniquement un brouillon local. Elle n'envoie aucune demande, ne vérifie aucun ticket ITSM et n'accorde aucun accès.
- Toute modification invalide le récapitulatif préparé et revient au brouillon éditable.
- Les détails de l'historique fictif s'ouvrent dans le contexte de la liste et peuvent être refermés.
- La justification est validée sur sa longueur utile après suppression des espaces périphériques.

### 4. Approval Inbox — Admin UI

- Une décision nécessite une confirmation explicite.
- Un rejet exige un motif d'au moins huit caractères utiles.
- Les approbations/rejets restent des décisions préparées localement ; le texte n'affirme plus qu'une session est active, qu'un accès est créé ou qu'une décision a été transmise.
- Les scénarios de réponse serveur sont représentés sans appeler de backend :
  - **403** : refus sans modification de la file.
  - **409** : la demande concurrente est retirée de la file active et apparaît dans une liste réconciliée ; aucune décision locale n'est attribuée à l'opérateur.
  - **429** : les décisions sont désactivées jusqu'à la réinitialisation manuelle du scénario.
  - **503** : la demande reste en attente et peut être réessayée manuellement.
- La file présente un état de relecture locale et revient à l'état prêt après le délai de démonstration.

### 5. Audit Explorer — Admin UI

- La sélection est recalée sur le premier événement encore visible lorsqu'un filtre masque l'événement sélectionné.
- En l'absence de résultat, le détail précédent est masqué pour ne pas afficher un événement hors filtre.
- La copie de corrélation confirme le succès uniquement après résolution de l'API clipboard ; en cas d'indisponibilité, un message demande une copie manuelle.
- Les exports JSON/CSV restent annoncés comme simulés et précisent qu'aucun fichier n'est produit.

## Vérification Chromium

Chromium Headless 154, via DevTools Protocol, a exécuté **61 assertions réussies, 0 échec** :

| Groupe | Assertions | Résultat |
| --- | ---: | --- |
| Approbation, confirmation, motif et erreurs 403/409/429/503 | 13 | 13/13 |
| Demandes d'accès : validation, revue, préparation, édition et historique | 5 | 5/5 |
| Sessions : chargement, annulation, confirmation, feedback et garde-fou de prise en main | 7 | 7/7 |
| Audit : filtres, sélection, détail, copie et corrélation | 6 | 6/6 |
| Shadowing : modes ADR-0206 bloqués, step-up et observation en lecture seule | 5 | 5/5 |
| Régression responsive des cinq parcours × cinq largeurs | 25 | 25/25 |
| **Total** | **61** | **61/61** |

Largeurs testées pour Sessions, Inspection, Audit, Demandes et Approbations : **1440, 1280, 768, 375 et 320 px**. Aucun débordement horizontal de page n'a été détecté.

Vérifications techniques :

- `npm ci` : 27 paquets installés, 0 vulnérabilité signalée.
- `npm run build` : TypeScript strict et Vite réussis.
- `git diff --check` : réussi.
- Aucun paquet ajouté.
- Les parcours de démonstration n'émettent aucune requête métier ; seule la lecture explicite de l'onglet « API réelle » du tiroir d'inspection reste hors de ce périmètre de simulation.

## Garde-fous et limites

- Les actions de session, décisions, demandes, exports, notifications, MFA et WebAuthn sont des états locaux de maquette. Elles ne doivent pas être interprétées comme une preuve de fonctionnement backend.
- La prise en main partagée/exclusive demeure désactivée. Les critères ADR-0206 ne sont pas déclarés terminés par ce lot.
- Le parcours d'observation affiche des données fictives et un aperçu statique ; il n'ouvre pas de flux distant.
- Les réponses HTTP sont des scénarios UX simulés, pas des tests d'intégration HTTP.
- Chromium émulé ne remplace pas un test sur terminaux physiques, un audit WCAG complet, des tests lecteurs d'écran ou des tests de sécurité backend.

**Décision : Lot 3 terminé.** Les cinq parcours ont des transitions, validations, confirmations et retours cohérents ; les états sensibles restent explicitement locaux et les capacités ADR-0206 incomplètes restent bloquées.
