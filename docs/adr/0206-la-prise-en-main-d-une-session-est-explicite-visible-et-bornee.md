# ADR-0206 — La prise en main d'une session est explicite, visible, attribuée et bornée

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — Aucune capacité serveur ne permet à un administrateur d'agir dans la session d'un autre. Le prototype affiche une bannière que l'utilisateur peut masquer. Suppose ADR-0205. Écran [12](../ui/proposition-ui-ux/ecrans/12-admin-observation-prise-en-main.md).

**Décision**

1. Deux modes : partagé (les deux saisissent) et exclusif (les saisies du demandeur sont suspendues).
2. Droit distinct de l'observation, step-up MFA, motif, ticket, consentement par défaut, durée maximale de 15 minutes proposée.
3. Chaque entrée enregistrée porte son auteur. `session.takeover_started` précède la première entrée, `session.takeover_ended` clôt ; sans audit ni enregistrement, pas de prise en main.
4. Le contrôle revient au demandeur à la restitution, à l'échéance ou à la perte de l'administrateur.
5. La bannière du demandeur ne se masque pas. L'interface n'annonce un contrôle qu'après confirmation du serveur.
6. Refusé : prise en main silencieuse, saisie d'un secret par l'administrateur hors du mécanisme existant (ADR-0097), usage du presse-papiers au-delà de la politique du compte.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Les actions de l'administrateur s'exécutent sous le compte de la session : sur la cible, rien ne les distingue ; seule la trace d'OpenBastion le fait. L'enregistrement doit changer de format pour porter l'auteur. Risque de litige sur les responsabilités.

**Alternatives envisagées**

- **Terminer la session et ouvrir la sienne** : possible aujourd'hui, perd le contexte de l'utilisateur.
- **Mode exclusif seul** : plus simple à attribuer, mais empêche l'assistance conjointe.
