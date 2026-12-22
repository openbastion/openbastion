# ADR-0199 — L'Admin UI demande une session depuis une ressource, ticket SSH et Break-Glass compris

**Statut** `Accepté` · 14 décembre 2026. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; le go du propriétaire a été donné le 14 décembre 2026.

**Contexte** — Le formulaire de demande de l'Admin UI envoie compte, protocole, justification, durée et référence, mais pas `breakGlass`, alors que le contrat `POST /sessions` le prévoit et que le guide utilisateur le dit disponible. Ce formulaire s'ouvre par « Nouvelle demande » dans les sessions, pas depuis la liste des ressources. Le ticket SSH et ses commandes ne sont présentés que dans le portail. Touche ADR-0009, 0011, 0191, 0193 (break-glass), ADR-0067, ADR-0134. Écran [07](../ui/proposition-ui-ux/ecrans/07-admin-demande-de-session.md).

**Décision**

1. « Demander une session » depuis une ressource ou un compte ouvre le formulaire, compte et protocole verrouillés. La durée est bornée côté navigateur à 480 minutes (et par le Broker depuis le 22 décembre 2026, voir les précisions contractuelles).
2. Après accord, l'administrateur, qui est le **demandeur**, ouvre son écran ou obtient un ticket. Le panneau de ticket du portail passe dans un paquet partagé.
3. Le champ Break-Glass est proposé avec `sessions.breakglass`, jamais pour RDP ni VNC ; justification de 10 caractères au moins ; la durée suit `BREAKGLASS_MAX_MINUTES` et l'approbation `BREAKGLASS_APPROVAL`, tous deux appliqués par le serveur.
4. Aucun contrat serveur nouveau.
5. Refusé : session au nom d'un tiers (ADR-0207), connexion directe, test de connectivité depuis le navigateur.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Le formulaire ne connaît pas `BREAKGLASS_MAX_MINUTES` : un dépassement ne se découvre qu'à la réponse. La capacité globale ne dit pas pour quels comptes la dérogation sera permise ; le serveur peut refuser après saisie.

**Alternatives envisagées**

- **Retirer la mention du guide utilisateur** au lieu d'ajouter le champ : écartée par la validation, qui retient la correction.
- **Connexion immédiate depuis la ressource** : contournerait justification et approbation.


## Précisions contractuelles — autorité serveur

~~La borne de 480 minutes décrite dans le formulaire est explicitement une borne navigateur. Elle ne doit pas être présentée comme une limite globale du Broker.~~ **Amendé le 22 décembre 2026** ([PR #594](https://github.com/openbastion/openbastion/pull/594)) : pour une session ordinaire, la borne de 1 à 480 minutes, avec 60 par défaut, est une limite globale du Broker. OpenAPI annonçait déjà le maximum et le défaut, sans que le serveur les tienne. Le Broker refuse (`400`) une durée hors bornes à la création et n'approuve plus (`403`) une demande en attente hors bornes ; des tests couvrent ces refus. Le formulaire ne fait que les devancer. Une demande Break-Glass suit `BREAKGLASS_MAX_MINUTES`, pas cette borne.

Le Session Broker reste responsable des validations de durée déjà prévues par son contrat et par la configuration de plateforme/compte ; l'Admin UI ne peut ni les élargir ni les remplacer. Avant d'ajouter une nouvelle limite globale ou une nouvelle politique de durée, il faut la définir dans un ADR et dans OpenAPI, puis couvrir les refus par des tests de contrat. Les erreurs de validation doivent être structurées et ne pas révéler de politique interne.

Pour Break-Glass, la visibilité du contrôle dépend de `sessions.breakglass`, mais l'affichage ne préjuge jamais de l'éligibilité du compte. Le Broker vérifie la politique nommée, la justification, `BREAKGLASS_MAX_MINUTES`, `BREAKGLASS_APPROVAL` et l'approbation distincte. L'interface affiche le refus serveur sans transformer une demande refusée en session active. L'émission du ticket intervient après les contrôles de session, MFA et approbation applicables, selon le contrat de connexion du Broker ; elle ne doit pas être décrite comme une capacité SSH générique si le protocole ou la route n'est pas explicitement couvert.


## État de mise en œuvre

**Incrément 1 — Admin UI, Break-Glass et ticket SSH partagé (14 décembre 2026).**

- Les vues Ressources et Comptes exposent une action de demande de session. Le formulaire ouvert depuis une ressource reçoit son identifiant et son protocole en lecture seule ; il ne relance pas une découverte de comptes et ne permet pas de substituer une autre identité cible.
- Le formulaire borne la durée à 1–480 minutes. Le choix Break-Glass n'est visible que si `sessions.breakglass` est accordé et que le protocole est SSH. Il exige une justification d'au moins dix caractères. Le client ne confère aucun privilège : le Gateway et le Session Broker restent responsables de la validation, de `BREAKGLASS_MAX_MINUTES` et de l'approbation indépendante.
- `SessionTicketPanel` est mutualisé dans `@openbastion/ui` et utilisé par le User Portal et l'Admin UI. Depuis le détail d'une session SSH active, seul le demandeur voit l'action d'obtention du ticket. La réponse est validée avant affichage ; le panneau disparaît à expiration ou à la demande. Aucun stockage persistant ni journalisation côté navigateur du ticket n'est ajouté.
- Aucun contrat serveur ni aucune autorisation serveur ne sont affaiblis ou remplacés par ces contrôles d'interface.

Validation locale : Admin UI — 497 tests, typecheck et build réussis ; User Portal — 280 tests, typecheck et build réussis. L'avertissement de taille du bundle Admin UI (>500 kB) reste présent et n'est pas introduit comme critère fonctionnel de cet ADR.
