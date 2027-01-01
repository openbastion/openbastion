# Mise à jour de la plateforme

- Les contrats REST (`/api/v1`) et gRPC (`proto/`) évoluent de façon additive uniquement (`docs/api/grpc/README.md` §1) — une mise à jour mineure n'exige jamais de migration cliente.
- Avec Docker Compose : reconstruire l'image puis `up -d --build --wait`.
- Avec Kubernetes : `helm upgrade`, voir [`kubernetes.md`](kubernetes.md#6-mettre-à-jour).
- ~~Toujours mettre à jour PostgreSQL (migrations de schéma) avant les services applicatifs qui en dépendent, jamais l'inverse.~~ Depuis ADR-0030, **chaque service applique lui-même ses migrations au démarrage** : une fois chacune, en transaction, sous un verrou propre au service (des réplicas qui démarrent ensemble s'attendent, aucun ne tombe). Mettre à jour PostgreSQL lui-même (la version du serveur) reste un geste séparé, avant les services.
- **Lire la version du schéma d'une base** : `SELECT component, version, name, applied_at FROM schema_migrations ORDER BY component, version;`. Le journal de démarrage dit aussi « schema migrations [N…] applied, schema now at version N » quand il en applique.
- **Revenir à un binaire précédent** est possible : les migrations sont additives par défaut, le service démarre sur une base plus récente et le journal le dit (« WARNING the database has schema migrations […] that this binary does not know »). Il n'y a pas de migration descendante : revenir sur un schéma, c'est restaurer une sauvegarde.
- **Ne jamais modifier une ligne de `schema_migrations` ni un fichier de migration publié** : le service refuserait de démarrer (voir §10).
- **Mise à jour vers l'attestation des métadonnées de session (ADR-0116, migration `007_metadata_attestation.sql` du Session Broker)** : elle exige une **fenêtre de maintenance**. La migration refuse de s'appliquer, et le Broker de démarrer, tant qu'une session est en attente ou active, qu'une expiration reste à auditer, ou qu'une fin de session reste à dire au Vault : terminer les sessions, laisser le Broker de la version précédente finir ses balayages, puis mettre à jour. Le Broker exige aussi `SESSION_METADATA_HMAC_KEY_FILE` (voir `configuration.md`). L'historique existant est marqué `legacy_unverified` : visible en lecture seule, jamais reconnecté, décidé, terminé ni signé après coup.

## ADR-0251 (e) — hôtes Windows et macOS

- Rien à faire sans Host Telemetry, et rien pour les agents Linux déjà installés.
- **Mettez à jour `host-telemetry` avant d'installer un agent Windows ou macOS** : l'ancien refuse ses événements.

## ADR-0251 (d) — installation des hôtes surveillés

- Rien à faire sans hôte surveillé : le chart et Compose laissent Host Telemetry éteint.
- **Kubernetes** : créez la base, le certificat et le secret de `host-telemetry` **avant** `monitoredHosts.enabled` ([guide](kubernetes.md#12-hôtes-surveillés)).
- **Docker Compose** : `init-monitored-hosts.sh` ajoute au `.env` existant le mot de passe de sa base, puis le second fichier l'allume ([guide](../../deploy/docker-compose/README.md#monitored-hosts-adr-0251)).
- **Host Telemetry déjà lancé à la main** : gardez sa base, et la même adresse pour les agents. Changée, chacun est à réenrôler.

## ADR-0251 (c) — comptes, clés et fichiers surveillés

- Rien à faire sans Host Telemetry.
- **Mettez à jour `host-telemetry` avant les agents.** L'ancien refuse les nouveaux événements : l'agent attend alors, et l'hôte devient `silent`.
- La migration 003 de `host-telemetry` ajoute trois colonnes.
- Les clés SSH autorisées ne sont surveillées que si vous le demandez, sur chaque hôte : `install.sh --watch-keys` ([ce que cela donne](../administration/host-monitoring.md#surveiller-aussi-les-clés-ssh-autorisées)).

## ADR-0251 (b) — connexions hors du bastion

- Rien à faire sans Host Telemetry.
- **Avec** : mettez à jour `session-broker` et `audit-service` d'abord, puis `host-telemetry`, et renseignez [`HOST_TELEMETRY_BASTION_ADDRESSES`](configuration.md#host-telemetry-et-le-security-agent-adr-0251). Sans elle, chaque session à mot de passe déclenche une fausse alerte.
- **Mettez aussi à jour l'agent de chaque hôte** : la version précédente ne reconnaissait pas le numéro d'un certificat d'OpenBastion.
- La migration 002 de `host-telemetry` ajoute des colonnes. Les connexions déjà reçues restent sans origine, et n'alertent pas.

## ADR-0251 (a) — hôtes surveillés

- Rien à faire, et rien ne change, tant que vous n'allumez pas Host Telemetry ([configuration](configuration.md#host-telemetry-et-le-security-agent-adr-0251)).

## ADR-0250 (d) — installation des sites isolés

- Rien à faire sans site isolé : le chart et Compose laissent Agent Control éteint.
- **Kubernetes** : créez la base, le certificat et le secret d'`agent-control` **avant** `remoteSites.enabled` ([guide](kubernetes.md#11-sites-isolés)).
- **Docker Compose** : `init-remote-sites.sh` ajoute au `.env` existant le mot de passe de sa base, puis le second fichier l'allume ([guide](../../deploy/docker-compose/README.md#remote-sites-adr-0250)).
- **Agents déjà installés à la main sous Linux** : arrêtez votre service, puis `install.sh`. Il garde `/etc/openbastion-agent` et l'enrôlement, et le rend au compte `openbastion-agent` : `chown -R openbastion-agent: /etc/openbastion-agent` si votre compte portait un autre nom.

## ADR-0250 (c) — écrans et alerte des sites isolés

- `agent-control` applique la migration 002, une table de plus. Rien à faire sans Agent Control.
- Mettez à jour l'**Audit Service d'abord** : l'ancien enregistre `agent.site_down` mais ne le pousse pas.
- Mettez à jour `agent-control` **avant** l'Admin UI, et les agents avant d'utiliser le texte d'enrôlement de l'écran : un agent plus ancien n'en lit que la forme JSON de l'API.

## ADR-0250 (a) — sites isolés, pour SSH

- Rien ne change tant que vous n'allumez pas Agent Control.
- `password-vault` applique la migration 028. Elle remplace l'unicité « adresse et nom » d'un compte par « site, adresse et nom » : aucun compte existant n'est touché.
- **Pour l'allumer**, mettez d'abord à jour `authorization`, `audit-service`, `password-vault`, `session-broker`, `ssh-proxy` et `api-gateway`, puis suivez [la configuration](configuration.md#agent-control-et-lagent-adr-0250). Un composant resté en arrière fait refuser les sessions des comptes d'un site ; les autres comptes ne sont pas concernés.
- **Avant de revenir à une version plus ancienne**, retirez les comptes d'un site : un Vault ancien ne lit pas leur site et les traiterait comme directs.

## ADR-0249 — une lecture de l'audit ne vérifie plus que ce qu'elle sert

- Rien à faire : pas de migration, pas de réglage.
- `scanned_events` et `archived_events` comptent les événements lus pour la réponse, et non plus toute l'histoire. Un script qui s'en sert pour compter les événements d'audit doit changer.
- Prévoyez environ 12 Mio de mémoire de plus pour l'Audit Service par 100 000 injections, archivées comprises.
- **Après le démarrage, le journal, « Mon activité », le relevé et la liste des injections attendent la première vérification complète**, environ 8 secondes par million d'événements. Au-delà de 30 secondes, la Gateway répond une erreur : réessayez.

## ADR-0248 — une ligne enregistrée ne revérifie plus toute la chaîne d'audit

- Rien à faire : pas de migration, pas de réglage obligatoire. `AUDIT_FULL_CHECK_SECONDS` vaut 300.
- **Déclarez l'alerte** si ce n'est pas fait (`ALERT_NOTIFY_URL`) : `audit.chain_unverified` dit que les sessions ne s'enregistrent plus.
- Au démarrage, l'Audit Service relit toute la chaîne une fois, en arrière-plan : environ 8 secondes par million d'événements. L'enregistrement n'attend pas la fin s'il y a une ancre.
- **Relire un enregistrement, en revanche, l'attend** : pendant ce temps, la relecture peut répondre `503`. Réessayez.
- Prévoyez environ 200 Mio de mémoire pour l'Audit Service par million d'enregistrements, archivés compris.

## ADR-0247 — l'Audit Service reconnaît un événement renvoyé

- La migration `009_audit_event_requests.sql` ajoute une petite table à l'Audit Service, sans fenêtre de maintenance. Rien d'autre à faire.
- L'explorateur de fichiers du portail attend le retour de l'Audit Service, 30 secondes au plus, une fois l'Audit Service **et** le SSH Proxy à jour. L'ordre est libre : devant un Audit Service plus ancien, le proxy coupe comme avant.
- Reconstruisez aussi le User Portal : l'ancien écran abandonne après 15 secondes et n'affiche pas l'avis d'attente. **Il n'envoyait aucun fichier** : le proxy refusait sa demande. Si l'explorateur vous est utile, cette mise à jour est nécessaire.
- La mise à jour remplace aussi la Gateway, par laquelle passe l'explorateur : il se ferme alors, et la personne le rouvre.
- **Mettez aussi la Gateway à jour.** Avec Redis pour registre, l'ancienne coupait les terminaux et les explorateurs du navigateur au bout d'une à deux secondes sans révocation : elle prenait ce silence pour une panne de Redis.

## ADR-0203 — base dédiée à l'API Gateway

Les installations Docker Compose créées avant ADR-0203 doivent ajouter le secret PostgreSQL propre à l'API Gateway avant le prochain démarrage de la pile :

```sh
deploy/docker-compose/init-api-gateway.sh
docker compose -f deploy/docker-compose/docker-compose.yml up -d --build --wait
```

Le script ajoute uniquement PG_PASSWORD_API_GATEWAY au fichier .env existant, sans remplacer les autres clés ; il conserve le fichier en mode 0600. Les nouvelles installations reçoivent ce secret directement via init.sh. Au démarrage, postgres-start.sh crée ou met à niveau le rôle api_gateway et sa base dédiée depuis le socket local ; le mot de passe superutilisateur PostgreSQL reste dans le conteneur PostgreSQL. La migration 001_snippets.sql est ensuite appliquée par la Gateway elle-même.

## ADR-0222 — adresses de cibles refusées par défaut

**Avant de mettre à jour**, vérifiez l'hôte de vos comptes. Une cible jointe par l'une de ces adresses n'est plus connectée, et son mot de passe n'est plus renouvelé, tant que vous ne déclarez pas d'exception :

- `100.64.0.0/10` : **Tailscale** et certains opérateurs ;
- `127.0.0.0/8` et `::1` : une cible sur la machine du proxy ;
- `169.254.0.0/16` et `fe80::/10` : lien local.

Les adresses privées habituelles (`10.…`, `172.16.…`, `192.168.…`) ne changent pas.

Pour garder une de ces cibles, donnez la même valeur à `ssh-proxy`, `rdp-vnc-proxy`, `database-proxy`, `kubernetes-proxy` et `password-vault`. Avec Docker Compose, une ligne dans `.env` suffit :

```sh
TARGET_ALLOWED_CIDRS=100.64.0.0/10
```

Pour repérer un compte oublié après la mise à jour, cherchez `session.target_refused` et `vault.target_refused` dans l'audit. Le détail des deux variables est dans [`configuration.md`](configuration.md#adresses-que-les-cibles-peuvent-avoir-adr-0222).

Un client SSH ne reçoit plus le texte de l'erreur réseau (« connection refused », « timeout ») : il lit `target_unreachable`. La cause est dans le journal du proxy.

## ADR-0223 — les sessions ouvertes sont réévaluées

**Avant de mettre à jour**, vérifiez que le Session Broker reçoit `AUTHENTICATION_URL` et que ce service est joignable : chaque `connect` en dépend maintenant et répond `503` sans lui. Les fichiers Compose livrés la donnent.

- **Mettez à jour Authentication et l'Audit Service avant le Session Broker.** Un Authentication plus ancien refuse sa question au Broker : aucune connexion ne passerait, et les sessions ordinaires ouvertes seraient coupées après la grâce.
- **Les sessions déjà ouvertes sont vérifiées dès le démarrage** du nouveau Broker. Celles dont le droit a disparu depuis leur ouverture sont coupées.
- Une politique `deny` trop large coupe désormais les sessions en cours en une minute environ. Vérifiez sa portée avant de l'ajouter.
- La migration `017_session_reevaluations.sql` ajoute une table et ne demande pas de fenêtre de maintenance.

### Faire approuver une commande SSH (`review`, ADR-0228)

- **Donnez `SESSION_BROKER_URL` au SSH Proxy**, et ouvrez-lui l'accès au Session Broker (sa socket sur une même machine, son port sinon). Les fichiers Compose livrés le font. Sans cela, toute ligne sous `review` est refusée ; rien d'autre ne change.
- **Mettez à jour le Vault en dernier**, après Workflow Service, Command Recorder, Session Broker, SSH Proxy et Gateway : lui seul permet d'enregistrer `review`, et un proxy plus ancien refuserait la connexion à ces comptes. Avant de revenir en arrière, retirez `review` des politiques.
- Accordez `command:review` sur `command-review:account:{id}` avant de poser la première règle : sans approbateur, `review` vaut `deny`.

### Coupure en quelques secondes : les changements sont signalés

- **Donnez `SESSION_BROKER_URL` à Authentication, Authorization et au Password Vault**, et ouvrez-leur l'accès au Session Broker (sa socket sur une même machine, son port sinon). Les fichiers Compose livrés le font. Sans cela, rien ne tombe en panne : la coupure attend le balayage, et chaque service écrit une fois dans son journal qu'il ne peut pas prévenir le Broker.
- L'ordre de mise à jour ci-dessus ne change pas. Un Broker plus ancien refuse ces appels ; les changements lui sont représentés pendant une heure.
- Quatre migrations ajoutent des tables, sans fenêtre de maintenance : `018_reevaluation_requests.sql` (Broker), `004_access_changes.sql` (Authorization), `018_access_changes.sql` (Authentication), `014_access_changes.sql` (Vault).
- Une politique `deny` trop large coupe maintenant les sessions en cours en une ou deux secondes, au lieu d'une minute.

## ADR-0229 — un compte désactivé n'entre plus, chaque requête relit le compte

- **Les comptes déjà désactivés en SQL sont coupés dès le démarrage** : leurs connexions et leurs jetons sont refusés. Avant la mise à jour, relisez `SELECT username, disabled_at FROM users WHERE disabled_at IS NOT NULL` : un compte rempli par erreur, et qui servait encore, ne passera plus.
- **Les jetons en cours restent valables**, et **personne n'est déconnecté** par la mise à jour. Un rôle retiré en base depuis la connexion cesse aussitôt.
- **Mettez toutes les répliques d'Authentication à jour avant de vous servir de `user disable`.** Une réplique plus ancienne accepte encore les jetons du compte et le laisse se connecter.
- **La base d'Authentication sert désormais à chaque requête authentifiée.** La Gateway et Authentication se mettent à jour dans n'importe quel ordre ; une Gateway plus ancienne répond `401` au lieu de `503` pendant une panne.
- `user create` demande maintenant un Audit Service qui répond.
- La migration `019_user_disable.sql` ajoute une colonne avec valeur par défaut et une table, sans fenêtre de maintenance.

## ADR-0229 — les annuaires LDAP et Active Directory sont relus toutes les 15 minutes

- **La première passe a lieu au démarrage.** Elle retire les rôles des comptes déjà partis, désactivés ou sortis de leurs groupes depuis leur dernière connexion, et coupe leurs sessions. Rien n'est appliqué si cela en touche au moins 10 et plus de la moitié ([`user-accounts.md`](../administration/user-accounts.md)).
- **Avant la mise à jour, vérifiez que le compte de service lit bien tous les comptes et leurs groupes.** Sur OpenLDAP, indexez `entryUUID`.
- Mettez l'Audit Service à jour d'abord : une version plus ancienne enregistre l'alerte `auth.directory_resync_failed` sans la pousser.
- Une réplique d'Authentication plus ancienne ne relit rien et ne gêne pas les autres.
- La migration `020_directory_resyncs.sql` ajoute une table, sans fenêtre de maintenance.

## ADR-0229 — les comptes s'administrent par l'API publique

- **Avant la mise à jour, relisez vos politiques larges.** Une politique `allow` sur `*`, `directory:*` ou `directory:user-admin` donne aussitôt l'administration des comptes. Pour l'interdire à un rôle, ajoutez une politique `deny` sur `directory:user-admin` et sur `directory:role:*`.
- Sans politique, rien n'est ouvert : la CLI reste la seule voie.
- **Mettez Authentication à jour avant la Gateway.** Dans l'autre sens, les nouvelles routes répondent `404` ou `503`, le reste fonctionne.
- La migration `021_user_administration.sql` ajoute une table et deux colonnes, et remplace trois contraintes de deux petites tables de défis, sans fenêtre de maintenance.
- **L'onglet `Utilisateurs` de l'Admin UI** paraît pour qui a le droit de lire les comptes, et `J'ai un code d'activation` sur les pages de connexion. Une Gateway plus ancienne que l'Admin UI laisse l'onglet caché.
- **La migration 021 répare aussi l'observation d'une session** (Shadow, ADR-0205) : sur PostgreSQL, son second facteur échouait toujours.

## ADR-0236 — une politique peut porter des conditions

- **Mettez à jour dans cet ordre : Authentication, Authorization (toutes les répliques), Session Broker, Password Vault, Gateway, Admin UI et User Portal.** Un Vault à jour devant une ancienne Authorization répond `503` au catalogue des comptes (`GET /me/accounts`). Dans un autre ordre, les autres accès tiennent.
- **Ne créez de politique à conditions qu'une fois tout à jour.** Une ancienne Authorization ne la voit pas et n'accorde rien par elle. Un ancien Broker reste juste sur le droit, mais ne ferme pas la session à la fin de l'horaire annoncée, et ne laisse pas passer l'urgence.
- **Pour limiter un accès à un réseau, réglez `TRUSTED_PROXY_CIDRS`** : vos proxys inverses, ou `none` s'il n'y en a pas ([`configuration.md`](configuration.md)). Docker Compose la transmet maintenant.
- **Pour exiger un second facteur, chacun doit se reconnecter** : un jeton d'avant la mise à jour ne dit pas qu'il en a eu un.
- Migrations sans fenêtre de maintenance : `007` d'Authorization ajoute une table et une colonne ; `022_session_access_context.sql` du Session Broker ajoute trois colonnes avec valeur par défaut. Sans politique à conditions, rien ne change.
- **Revenir en arrière** : retirez d'abord les politiques à conditions. Une ancienne Authorization les ignore, donc personne n'entre par elles. Un ancien Broker ne vérifie pas les sessions qui ont gardé des faits de requête : terminez-les avant.

## ADR-0232 — créer une politique `allow` demande le second facteur

- **Donnez `AUTHENTICATION_URL` à l'Authorization Service** si ce n'est pas fait (ADR-0231). Sans cela, **aucun `allow` ne se crée** (`503`), même dans une installation sans second facteur.
- **Mettez à jour Authentication, puis Authorization, puis la Gateway et l'Admin UI.** Une Authorization à jour devant une Authentication ancienne répond `503` à tout `allow` ; une Admin UI ancienne montre le `428` sans pouvoir y répondre. Rien n'est créé à tort.
- **Si l'installation a un second facteur** : un administrateur qui n'en a pas, ou qui se connecte par OIDC, ne crée plus d'`allow`. Vérifiez avant la mise à jour qu'il en reste un enrôlé. Vos scripts qui créent des politiques doivent répondre au `428`.
- Sans second facteur dans l'installation, rien d'autre ne change.
- La migration `024_policy_creation_step_up.sql` d'Authentication remplace une contrainte d'une petite table de défis, sans fenêtre de maintenance.

## ADR-0231 — une politique se retire par l'API

- **Donnez `AUTHENTICATION_URL` à l'Authorization Service**, et ouvrez-lui le réseau vers Authentication. Les fichiers Compose livrés le font. Sans cela, seul le retrait d'un `deny` échoue (`503`).
- **Mettez à jour Authentication avant Authorization, et Authorization avant la Gateway.** Dans un autre ordre, un retrait répond `404` ou `503` ; rien n'est retiré à tort.
- **Créez la politique `authz:policy:withdraw`** pour vos administrateurs (commande dans [`access-policies.md`](../administration/access-policies.md#retirer-une-politique-adr-0231)). L'amorçage ne la donne pas.
- La migration `006_withdrawn_policies.sql` d'Authorization ajoute une table ; la migration `023_policy_withdrawal_step_up.sql` d'Authentication remplace une contrainte d'une petite table de défis. Pas de fenêtre de maintenance.
- Un réplica d'Authorization d'avant la mise à jour n'applique pas une politique retirée : elle a quitté la table qu'il lit.

## ADR-0228 — les politiques de commande SSH

- **Mettez à jour dans cet ordre : Vault, tous les SSH Proxy, Session Broker, Gateway, Admin UI.** Un nouveau Broker devant un ancien Vault refuse **toute** connexion SSH, même sans politique. Devant un ancien proxy, il refuse les comptes qui ont une politique.
- **N'enregistrez pas de politique avant la fin de la mise à jour** : un ancien Broker l'ignore, et la session s'ouvre sans elle.
- La migration `017_command_policy.sql` ajoute au Vault une colonne avec valeur par défaut (tout est permis). Rien ne change pour les comptes existants.
- Avant de mettre un `deny` sur un compte, prévenez ses opérateurs : complétion, historique, éditeurs et lettres accentuées ne passent plus. Voir [Politique de commande](../administration/privileged-accounts.md#politique-de-commande-adr-0228).

## ADR-0227 — le journal d'audit peut partir vers un SIEM

- **Rien ne change sans configuration** : aucune connexion sortante, et le démarrage le dit.
- La migration `008_audit_export_cursor.sql` ajoute une table, sans fenêtre de maintenance.
- **Un Audit Service plus ancien n'attend pas l'export pour archiver.** Après un tel retour en arrière, si la série s'arrête sur `chain_mismatch`, changez `AUDIT_EXPORT_NAME`, avec `AUDIT_EXPORT_START=oldest` pour envoyer ce qui est encore en base.
- **Après avoir restauré une sauvegarde de la base, changez `AUDIT_EXPORT_NAME`** : la série enverrait des numéros déjà utilisés avec d'autres hash, et le SIEM y verrait une réécriture.

## ADR-0193 — l'alerte de revue break-glass en retard part enfin

L'alerte `session.breakglass_review_overdue` et son webhook `breakglass.review_overdue` n'étaient jamais envoyés : l'Audit Service refusait l'événement. **Au premier démarrage du Session Broker corrigé, toutes les revues déjà en retard sont signalées d'un coup**, une fois chacune. Pour en réduire le nombre, faites les revues en attente avant la mise à jour (Admin UI, Sessions, `Revues d'urgence`).

Les détails de l'événement s'appellent `requested_by`, `approved_by` et `due_hours`.

## ADR-0206 — des frappes lisibles dans l'audit, à purger

Les versions construites depuis `91d2fbc` (24 décembre 2026) et avant ce correctif écrivaient, pour **chaque** entrée de **toute** session RDP ou VNC, un SHA-256 nu de l'entrée, même avec la prise en main désactivée. Une frappe a trop peu de valeurs possibles : qui lit ces empreintes retrouve ce qui a été tapé, mots de passe compris.

- **Si une telle version a servi**, considérez comme connus des lecteurs de l'audit et de la chronologie vidéo les mots de passe tapés dans ces sessions, et changez-les.
- Les lignes sont dans l'audit (`session.screen_input_attempted`, détail `input_sha256`) et dans `video_recording_events` (`event_type = 'screen_input'`). La mise à jour ne les réécrit pas : la chaîne d'audit est vérifiée. Restreignez leur lecture jusqu'à leur archivage.
- Rien à configurer : le correctif s'applique dès le redémarrage du proxy RDP/VNC.

## ADR-0206 — un index de plus au Video Recorder

La migration `009_video_marker_index.sql` crée un index partiel sur `video_recording_events` au démarrage du Video Recorder. Les écritures dans la table attendent pendant sa création : 0,13 s mesurées sur un million de lignes. Mettez le Video Recorder à jour avant la Gateway, et la Gateway avant l'Admin UI : une ancienne Gateway refuse `kind=markers`.

## ADR-0206 — la durée maximale d'une prise en main, par compte

La migration `015_takeover_max_minutes.sql` ajoute au Vault une colonne avec valeur par défaut (15), sans fenêtre de maintenance. Mettez le Vault à jour **avant** le Session Broker : un nouveau Broker devant un ancien Vault refuse toute prise en main (`503`), faute de connaître la durée maximale. L'observation (ADR-0205) n'est pas touchée. Sans effet tant que la prise en main reste désactivée, ce qui est le défaut.

## ADR-0206 — la prise en main peut être mise en service

- **Rien ne change sans configuration** : elle reste désactivée, et une installation Compose dont le `.env` n'a pas les secrets `TAKEOVER_ATTACH_REDIS_*` démarre comme avant. Pour l'activer : [guide](../administration/session-takeover.md).
- **`MFA_REQUIRED_ROLES`, `MFA_SECRET_KEY_HEX`, `MFA_PHISHING_RESISTANT_ROLES`, `WEBAUTHN_RP_ID` et `WEBAUTHN_ORIGINS` du `.env` sont maintenant transmises** à Authentication par Compose, qui les ignorait. Si votre `.env` les contient déjà, le second facteur devient exigé dès cette mise à jour : préparez les codes d'enrôlement avant.
- Un second facteur refusé pendant une demande d'observation ou de prise en main répond `403` avec sa raison, et non plus `503`.

## API Gateway — un corps de requête pouvait porter une fausse identité

**Mettez l'API Gateway à jour sans attendre.** La Gateway remplace les champs d'identité d'un corps par ceux du jeton, mais elle ne reconnaissait que leur écriture exacte. Un client pouvait écrire `actorroles` au lieu de `actorRoles`, et le service derrière suivait sa valeur. **Toute personne connectée** pouvait ainsi créer une politique (`POST /policies`), enregistrer un compte à privilèges (`POST /vault/accounts`), ou ouvrir une session avec les rôles et l'identité d'une autre (`POST /sessions`). Toutes les versions d'avant ce correctif sont concernées. Il faut un jeton valide : une personne non connectée ne pouvait rien.

- Rien à configurer, et aucun autre service à mettre à jour.
- **Contrôlez ce qui a été créé** : politiques et comptes que personne ne reconnaît, sessions que la personne nommée n'a pas demandées. Le champ `createdBy` d'une politique et le demandeur d'une session pouvaient être faux : ne vous y fiez pas pour écarter un doute.
- Un corps qui n'est pas un objet JSON (`null`) est maintenant refusé en `400` sur ces trois routes.

## ADR-0234 — les sessions changées pendant une panne de l'Audit Service

La migration `021_session_metadata_unattested.sql` ajoute une table au Session Broker, sans fenêtre de maintenance ni réglage.

- **Mettez à jour tous les réplicas du Session Broker, l'Audit Service en marche.** Un ancien réplica n'écrit pas les nouvelles entrées : une session qu'il change pendant une panne reste bloquée comme avant.
- Les sessions déjà bloquées avant la mise à jour le restent.
- L'Audit Service n'a pas à être mis à jour.

## ADR-0235 — les services d'une même machine passent des ports aux sockets Unix

**Avec Docker Compose** : terminez les sessions ouvertes, puis lancez le `up` habituel. Les onze services internes n'ouvrent plus de port ; 8080 et 2222 ne changent pas. Les commandes `openbastion-cli` prennent la nouvelle adresse :

```sh
-authn unix:///run/openbastion/authentication/internal.sock
-audit unix:///run/openbastion/audit-service/internal.sock
```

- **Mettez à jour tous les services ensemble**, ce que fait `up`. Une ancienne Gateway refuse la socket que donne un nouveau Session Broker.
- **Si vous avez votre propre fichier Compose**, ou un fichier de surcharge avec `PORT` ou des adresses `https://…:808x`, il continue de fonctionner tant que le service et ses appelants gardent tous les deux le port. Un `PORT` donné à un seul côté rend le service injoignable.

**Sans Docker Compose**, un service sans `PORT` ne s'ouvre plus sur son port habituel. Avant de mettre à jour, choisissez :

- **garder les ports** : donnez `PORT` à chaque service interne (et `GRPC_PORT` au Video Recorder), et à chaque appelant l'adresse `https://hôte:port` de ses pairs, y compris sur `127.0.0.1`. **C'est le seul choix sur plusieurs machines ou sur Kubernetes** ;
- **passer aux sockets** : créez `/run/openbastion/<service>`, en `0750`, un par service ([configuration](configuration.md#adresses-internes--port-ou-socket-unix-adr-0235)).

Un service à qui il manque les deux refuse de démarrer et le dit dans son journal. Les sondes sans `--port` suivent d'elles-mêmes. Pour revenir en arrière, remettez `PORT` et les adresses `https://`.

## ADR-0237 (f) — clients natifs PostgreSQL

Rien ne change tant que vous ne les allumez pas. Pour les allumer, mettez à jour `database-proxy`, puis `session-broker`, puis `api-gateway` et les consoles, et donnez ensuite les variables `DATABASE_NATIVE_*` ([configuration](configuration.md)). Dans un autre ordre, la demande de ticket est refusée : aucune connexion ne s'ouvre à moitié.

## ADR-0237 (g) — clients natifs Redis et Valkey

Même ordre : `database-proxy`, `session-broker`, `api-gateway` et les consoles. Ajoutez ensuite `redis=…` à `DATABASE_NATIVE_LISTEN` et à `DATABASE_NATIVE_PUBLIC_ENDPOINT` ; sans cela, rien ne change. Le fichier Compose `docker-compose.native-database.yml` publie aussi ce port (`16379`) : gardez votre propre copie si vous ne voulez que PostgreSQL.

## ADR-0237 (h) — clients natifs MySQL et MariaDB

Même ordre, et `mysql=…` à ajouter aux deux mêmes variables ; sans cela, rien ne change. Le fichier Compose `docker-compose.native-database.yml` publie aussi ce port (`13306`).

## ADR-0237 (i) — clients natifs MongoDB

Même ordre, et `mongodb=…` à ajouter aux deux mêmes variables ; sans cela, rien ne change. Le fichier Compose `docker-compose.native-database.yml` publie aussi ce port (`37017`).

## ADR-0237 (j) — clients natifs SQL Server

Même ordre, et `sqlserver=…` à ajouter aux deux mêmes variables ; sans cela, rien ne change. Le fichier Compose `docker-compose.native-database.yml` publie aussi ce port (`11433`).

## ADR-0238 (a) — shell dans un pod Kubernetes

Rien ne change tant que vous n'allumez pas le service. Pour l'allumer : émettez le certificat `kubernetes-proxy`, mettez à jour `password-vault` (migration 023), `audit-service` et `command-recorder`, démarrez `kubernetes-proxy`, puis `session-broker`, `api-gateway` et les consoles. Dans un autre ordre, la connexion est refusée ; rien ne s'ouvre à moitié. Les variables sont dans [la configuration](configuration.md).

La migration ne touche aucun compte existant. Un ancien Vault remis en service après elle ne connaît pas ce protocole : désactivez ces comptes avant de revenir en arrière.

## ADR-0238 (b) — choix du pod par étiquettes

Aucune migration, aucune variable. Mettez à jour `password-vault`, `kubernetes-proxy`, `api-gateway`, puis les consoles, **avant** d'enregistrer un compte par étiquettes. Un composant resté en arrière refuse ces comptes ou ces sessions ; il n'ouvre rien à leur place. Les comptes qui nomment leur pod ne changent pas.

Avant de revenir en arrière, désactivez les comptes par étiquettes : l'ancien Vault ne sait pas les lire.

## ADR-0238 (c) — politiques de commande dans un pod

- **Donnez `SESSION_BROKER_URL` au Kubernetes Proxy**, et ouvrez-lui l'accès au Session Broker. Le fichier Compose livré le fait. Sans cela, toute ligne sous `review` est refusée ; rien d'autre ne change.
- **Mettez à jour le Vault en dernier**, après `audit-service`, `kubernetes-proxy` et `session-broker` : lui seul permet de poser une politique sur un compte Kubernetes. Un proxy ancien ferait refuser la connexion à ces comptes.
- Aucune migration. Les comptes sans politique ne changent pas.
- **Avant de revenir en arrière, retirez ces politiques.** Un ancien Session Broker ne les lit pas : les sessions s'ouvriraient sans elles.

## ADR-0240 — un compte de base de données par session

Rien ne change tant que l'option est éteinte ; les migrations 025 et 026 du Vault se font seules. Pour l'allumer, mettez d'abord à jour `password-vault`, `session-broker` et `database-proxy`, puis donnez `DATABASE_PER_SESSION_ACCOUNTS` et `TARGET_TLS_ROOTS_FILE` au Vault ([configuration](configuration.md)) et ouvrez-lui le réseau des bases. Avec un Broker plus ancien, un compte réglé ainsi n'ouvre aucune session ; avec un Database Proxy plus ancien, le workbench s'ouvre mais un client natif est refusé.

**Avant de revenir à une version plus ancienne**, terminez les sessions et attendez que `vault_session_accounts` soit vide : une version sans ADR-0240 ne supprime pas ces comptes.

## Nombre de volumes de SeaweedFS (30 décembre 2026)

Ne concerne que Docker Compose avec `--profile recording`. `-volume.max` passe de `0` à `1000`. Relancez votre commande `up` habituelle, avec ce profil : `seaweedfs` est recréé, et les écrans sont indisponibles pendant ce temps.

- Les enregistrements présents sont gardés. Une installation bloquée par l'ancien réglage écrit de nouveau dès ce redémarrage.
- La capacité est au plus de 30 000 Gio (1000 volumes de 30 Gio). Si votre stockage dépasse déjà cette taille, augmentez le nombre avant de mettre à jour : les volumes présents resteraient lisibles, mais aucun nouveau ne serait créé.
- L'ancien réglage pouvait laisser jusqu'à 30 Go libres sur un grand disque. SeaweedFS peut maintenant le remplir (il vise 1 % d'espace libre, sans le garantir) : surveillez le disque, surtout s'il porte aussi PostgreSQL.

## ADR-0242 (b) et (c) — cibles déclarées dans Kubernetes

Rien ne change tant que `targetDiscovery.enabled` est faux et `network.clusterServices` vide. Aucune migration. Pour les allumer, suivez le [guide](kubernetes.md#9-déclarer-les-cibles-depuis-kubernetes) : le type et le certificat d'abord, puis `helm upgrade`. **Avant de revenir à une version plus ancienne**, retirez les comptes qui visent un service du cluster : ils n'ouvriraient plus de session.

## ADR-0243 (a) — le retour OIDC lié à son onglet

La migration `025` de l'Authentication Service ajoute une colonne, sans rien réécrire. Rien à configurer. Une connexion OIDC en cours au moment de la mise à jour est à recommencer. L'ordre des deux services est libre : le lien n'est vérifié qu'une fois l'Authentication Service et la Gateway à jour, et une connexion servie par deux versions de la Gateway peut être à recommencer. Un client qui appelle `/auth/oidc/*` sans page, un script par exemple, continue de fonctionner sans changement.

## ADR-0243 (b) — connexion SAML

La migration `026` ajoute une table. Rien ne change tant que `IDENTITY_PROVIDERS_FILE` n'a pas de liste `saml`. Mettez à jour l'Authentication Service, la Gateway **et** les deux applications avant d'en déclarer une : une ancienne Gateway n'a pas les routes, et refuse la liste des comptes (`503`) dès qu'un compte SAML existe. **Avant de revenir à une version plus ancienne**, retirez la liste `saml` : le fichier serait refusé, et le service ne démarrerait pas.

## ADR-0244 (a) — les départs par SCIM

La migration `027` ajoute deux tables et une colonne vide à `users`. Rien ne change tant qu'aucune entrée de `IDENTITY_PROVIDERS_FILE` ne porte `scim`. Mettez à jour l'**Audit Service d'abord** : l'ancien enregistre `auth.scim_token_expiring` mais ne le pousse pas. Ensuite l'Authentication Service, **toutes ses répliques**, puis la Gateway, et seulement alors déclarez `scim` : une ancienne réplique laisserait entrer une personne annoncée partie. **Avant de revenir à une version plus ancienne**, retirez `scim` du fichier : il serait refusé, et le service ne démarrerait pas.

## ADR-0244 (b) — les groupes SCIM et la garde de masse

La migration `028` ajoute quatre tables et une colonne vide à `users`. Rien ne change sans `scim` dans `IDENTITY_PROVIDERS_FILE`. Même ordre que pour (a) : l'**Audit Service d'abord**, sinon `auth.scim_departures_held` est enregistré sans être poussé ; puis toutes les répliques de l'Authentication Service, puis la Gateway. Si `scim` est déjà déclaré, une coupure de plus de la moitié des comptes d'un fournisseur en une heure attend désormais un administrateur. **Avant de revenir en arrière**, arrêtez la synchronisation des groupes chez le fournisseur : l'ancienne version répond `404` à `/Groups` et n'a pas de garde.

## ADR-0244 (c) — l'état SCIM dans l'Admin UI

La migration `029` ajoute une colonne vide, `scim_tokens.last_used_at`. Mettez à jour l'**Authentication Service d'abord**, puis la Gateway : l'inverse laisse la carte SCIM des paramètres répondre `503`, sans autre effet. « Dernière requête » reste vide jusqu'au premier appel du fournisseur après la mise à jour. Rien à faire pour revenir en arrière.

## ADR-0252 — une alerte quand un fournisseur SCIM n'appelle plus

La migration `030` ajoute une table et une colonne vide. Mettez à jour l'**Audit Service d'abord** : l'ancien enregistre `auth.scim_provider_silent` et `auth.scim_provider_heard` sans les pousser. L'ordre des autres est libre. **L'alerte est allumée** pour chaque fournisseur qui déclare `scim` : un fournisseur muet depuis plus de 7 jours est dit une heure après la mise à jour. Pour l'éviter, réglez `silence_alert_hours` avant. **Avant de revenir à une version plus ancienne**, retirez ce champ du fichier : il serait refusé, et le service ne démarrerait pas.
