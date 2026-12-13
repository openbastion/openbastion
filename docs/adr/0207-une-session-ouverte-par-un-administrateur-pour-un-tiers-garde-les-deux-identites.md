# ADR-0207 — Une session ouverte par un administrateur pour un tiers garde les deux identités

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — Le demandeur d'une session est l'utilisateur du jeton ; la session n'a ni bénéficiaire distinct ni marque « ouverte par l'administration ». Écran et ticket sont réservés au demandeur. Les secrets dynamiques font l'objet d'ADR-0127 (proposé). Écran [07](../ui/proposition-ui-ux/ecrans/07-admin-demande-de-session.md).

**Décision**

1. La session porte `requestedBy` (l'administrateur) et `onBehalfOf` (le bénéficiaire). Le badge « Admin-Initiated » vient de ce champ.
2. Le ticket et l'écran sont réservés au **bénéficiaire** ; l'administrateur qui veut l'accès pour lui-même fait une demande ordinaire.
3. Droit distinct sur le compte, motif et ticket obligatoires. Les règles d'approbation du compte s'appliquent ; ni l'administrateur ni le bénéficiaire n'approuvent.
4. Option d'identité éphémère : compte créé sur la cible pour la session, profil `ro` ou `rw` appliqué par la cible, détruit à la fin. Destruction non confirmée : le compte est marqué à réconcilier et signalé.
5. `session.admin_launch_started` précède la création, avec les deux identités.
6. Refusé : profil `ro` seulement affiché sans être appliqué par la cible.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Le modèle de session change, et avec lui la recherche, l'audit, les revues et les rapports. L'identité éphémère demande un pilote par type de cible. Le choix du bénéficiaire suppose une lecture d'annuaire qui n'existe pas.

**Alternatives envisagées**

- **Le bénéficiaire fait sa demande, l'administrateur approuve** : livré aujourd'hui, et suffisant dans la plupart des cas.
- **L'administrateur ouvre et utilise la session d'un autre** : mêle les responsabilités.


## Précisions contractuelles — identité et attribution

Les champs `requestedBy` et `onBehalfOf` sont obligatoires et immuables après création ; ils proviennent respectivement du jeton vérifié et d'une sélection de bénéficiaire résolue côté serveur, jamais de valeurs libres acceptées sans contrôle. Les deux identités sont présentes dans les événements de création, d'approbation, de connexion, de transfert, de terminaison, de révocation et de rapport. Conformément à la décision, seul le bénéficiaire obtient le rattachement de session et le ticket ; l'administrateur demandeur ne peut pas les récupérer au titre de son rôle et doit utiliser une demande ordinaire pour son propre accès. L'interface ne doit pas déduire un droit de rattachement du seul rôle d'administrateur. Une identité éphémère n'est activée que si le connecteur cible sait réellement créer le compte, appliquer le profil et confirmer la suppression ; sinon l'option est indisponible et la session n'est pas présentée comme utilisant une identité éphémère. Une suppression non confirmée déclenche une alerte et une tâche de réconciliation auditée.
