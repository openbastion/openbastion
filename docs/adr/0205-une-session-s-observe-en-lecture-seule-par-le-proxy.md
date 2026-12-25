# ADR-0205 — Une session s'observe en lecture seule, par le proxy, avec audit avant la première image

**Statut** `Accepté` · 15 décembre 2026. Décision approuvée par le propriétaire pour mise en œuvre. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; la mise en œuvre suit le contrat de `docs/architecture/session-shadow-observation.md`.

**Contexte** — Aucune capacité côté serveur ne permet de regarder une session en cours. Les prototypes ne changent qu'un état dans la page. Le flux d'écran a un seul lecteur, le demandeur (ADR-0071). Écran [12](../ui/proposition-ui-ux/ecrans/12-admin-observation-prise-en-main.md).

**Décision**

1. Le proxy rattache un observateur en lecture seule à une session enregistrée, par la Gateway. Toute entrée venant de lui est rejetée et ferme son rattachement. RDP et VNC d'abord ; SSH dans un second incrément.
2. Droit propre sur la ressource (ADR-0114), step-up MFA, motif et ticket obligatoires, durée maximale. Nul n'observe sa propre demande à ce titre.
3. `session.shadow_started` est écrit avant la première image, `session.shadow_ended` à la fin ; audit indisponible : refus ou fin immédiate.
4. La politique du compte dit si le consentement est demandé ou si la notification suffit. Le consentement est le défaut. Le demandeur voit une bannière non masquable : mode, administrateur, motif.
5. L'observateur ne ralentit pas le demandeur : s'il ne suit pas, c'est lui qui est coupé.
6. Éteint par défaut. Aucun élément d'interface en production avant livraison.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) L'observateur voit tout ce que le demandeur affiche, données personnelles comprises : le cadre juridique est à établir par l'exploitant. Un demandeur qui utilise un client SSH natif n'a pas de bannière web ; la notification devra passer par le terminal. Charge supplémentaire sur le proxy.

**Alternatives envisagées**

- **Rejeu seul** : livré, mais après coup.
- **Observation sans information du demandeur** : refusée par défaut ; seule une politique explicite pourrait s'en tenir à une notification.


## Précisions contractuelles — contrôle de l'observateur et durée Shadow

La durée Shadow est configurable par politique et imposée côté serveur, indépendamment de l'horloge du navigateur. La durée par défaut est de **30 minutes** ; la politique peut configurer une durée de 1 à 60 minutes. Le plafond absolu est de **60 minutes par session observée**, toutes prolongations et tous rattachements successifs de cette observation compris. Une déconnexion/reconnexion de l'observateur ou une nouvelle demande pendant la même session cible ne remet pas ce budget à zéro. Une valeur de politique supérieure à 60 minutes est rejetée.

Une prolongation n'est jamais automatique : elle exige une nouvelle autorisation explicite, une nouvelle vérification des droits, du step-up MFA et de la politique de consentement, ainsi qu'un événement d'audit dédié avant de poursuivre. Elle ne peut dépasser le temps restant avant le plafond global de 60 minutes. À épuisement du plafond, l'observation prend fin ; une nouvelle observation ne peut pas servir à contourner le plafond sur la même session cible.

La demande comporte une justification et une référence de ticket non secrète ; le serveur vérifie séparément le droit d'observer, le step-up MFA et la politique de consentement du compte. Le consentement reste le défaut ; une politique de notification seule doit être explicite, visible et autorisée. L'observateur ne reçoit aucun canal d'entrée : tout message clavier, souris, presse-papiers, redimensionnement ou contrôle provenant de son rattachement est rejeté et ce rattachement est fermé. Les événements de début, prolongation, refus et fin sont corrélés à l'observateur, au demandeur, à la session et au motif. Une indisponibilité de l'audit nécessaire à une transition Shadow ou du flux de diffusion ferme l'observation sans interrompre, à elle seule, la session du demandeur. En revanche, la perte de l'acquittement durable de l'enregistrement principal applique la politique record-or-refuse existante : le proxy termine la session graphique et sa connexion cible, et ne livre aucune image non enregistrée. Un observateur lent ou défaillant ne peut jamais provoquer cette terminaison de la session principale.


## Intégrité de la projection Shadow

Les demandes et budgets Shadow persistés dans PostgreSQL sont des projections de sécurité, pas une source d'autorité autonome. Le Session Broker lie l'état Shadow courant à la session cible au moyen d'un digest canonique (`SHA-256`) couvrant la demande courante et son budget (consommé, réservé, rattachement actif, révision). L'identifiant de la demande courante et ce digest sont inclus dans une extension optionnelle de l'attestation HMAC de la ligne `sessions` définie par ADR-0116. Chaque transition Shadow met à jour la projection et la ligne `sessions` dans une même transaction, incrémente sa révision et fait avancer la tête indépendante du service Audit. Toute lecture utilisée pour autoriser, décider, attacher, prolonger ou terminer une observation recalcule et compare le digest ; un écart, une régression ou une tête Audit indisponible bloque l'action. Le temps consommé est calculé par le Broker depuis `active_since` et son horloge serveur ; le callback du proxy confirme uniquement la fermeture et ne peut pas déclarer une durée. Les callbacks répétés retournent le résultat déjà persisté sans comptabilisation supplémentaire. Les anciennes lignes sans état Shadow conservent leur encodage HMAC à l'identique.

La base du Session Broker conserve des identifiants `TEXT` et aucune clé étrangère vers les utilisateurs ou comptes qui résident dans les bases d'autres microservices. Seule la relation avec `sessions` est locale et peut être contrainte par une clé étrangère.

**25 décembre 2026, réponse auditée une seule fois** — L'accord, le refus et la bannière affichée sont dus au journal dans la transaction qui les enregistre (`session_shadow_audit_outbox`), comme la fin. Avant, l'événement partait avant la transition : deux réponses simultanées en écrivaient deux, parfois « accepté » et « refusé », alors qu'une seule comptait. En échange, l'ouverture fait d'abord écrire tout ce qui est dû pour la session, ou refuse (`503`) : rien ne s'ouvre sur un accord absent du journal. Conséquence : Audit arrêté, une réponse est acceptée (elle était refusée), et c'est l'ouverture qui attend. Écarté : un événement de plus pour dire laquelle des deux réponses a perdu (le journal affirmerait d'abord un accord qui n'a pas eu lieu) ; garder la ligne verrouillée pendant l'appel à l'Audit (la session bloquée le temps d'un appel réseau).
