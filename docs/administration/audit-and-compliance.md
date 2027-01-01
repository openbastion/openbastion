# Supervision et audit courant

- **Dashboards** : Grafana préconfiguré (`docs/architecture/system-overview.md`) expose l'activité par service, le taux d'échec d'authentification, le nombre de sessions actives.
- **Consultation de l'audit** : voir « Journal d'audit » plus bas (ADR-0212).

- **Terminer une session active** en cas de doute :

```sh
curl -X DELETE https://bastion.example.com/api/v1/sessions/{sessionId} \
  -H "Authorization: Bearer $RESPONDER_TOKEN"
```

- **Ouvrir une session pour une autre personne** (ADR-0207) : dans l'Admin UI, « Demander une session », puis « Session pour : Une autre personne » ; ou par l'API, `POST /sessions/on-behalf`. Un motif et un ticket sont obligatoires. Chercher la personne par son nom demande `directory:user:read` ; sinon, saisir son identifiant. Il faut une politique `session:create-on-behalf` sur `session-on-behalf:account:<id>`, et la personne doit déjà avoir accès au compte. Une politique `*` couvre aussi cette ressource.
- **Terminer plusieurs sessions d'un coup** (50 au plus, motif obligatoire, ADR-0224) : dans l'Admin UI, Sessions, onglet En direct, cochez-les puis « Terminer la sélection ». Par l'API :

```sh
curl -X POST https://bastion.example.com/api/v1/sessions/terminate \
  -H "Authorization: Bearer $RESPONDER_TOKEN" -H 'Content-Type: application/json' \
  -d '{"sessionIds":["<id-1>","<id-2>"],"reason":"INC-42 : compte compromis"}'
```

  `200` veut dire « lot traité », pas « tout est coupé » : lisez le résultat de chaque session. `unavailable` : la session est encore active, renvoyez le même lot. `forbidden` : il vous manque le droit ci-dessous sur ce compte. Le motif reste dans l'audit : n'y écrivez pas de secret.

**Qui peut terminer une session (ADR-0017).** Deux catégories de personnes, et rien d'autre :

1. **Le demandeur** de la session, sans aucune politique : on peut toujours mettre fin à ce qu'on a ouvert.
2. **Quiconque détient une politique sur la ressource `session-terminate:account:<id du compte>`**. Elle est refusée par défaut, et son préfixe est distinct de `vault:`, `breakglass:` et `breakglass-approve:` : *pouvoir approuver une urgence, ou demander l'accès, n'est pas pouvoir terminer la session de quelqu'un d'autre*. Le rôle `platform-admin` ne l'accorde pas à lui seul : sans politique, un administrateur reçoit `403` comme tout le monde.

Pour donner ce pouvoir à une astreinte, sur un compte :

```sh
curl -X POST https://bastion.example.com/api/v1/policies \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"name": "oncall-can-end-prod-db-01-sessions", "role": "oncall",
       "resourcePattern": "session-terminate:account:<id-de-prod-db-01>",
       "actionPattern": "session:terminate", "effect": "allow"}'
```

Un `*` final est un préfixe : `session-terminate:account:*` couvre **tous** les comptes — réservez-le à un rôle d'urgence réellement transverse, et gardez à l'esprit que `*` seul, ou `session*`, couvrent aussi cette ressource. Un refus explicite (`effect: deny`) l'emporte toujours.

Ce que l'on voit dans l'audit : la terminaison (`session.terminate`) est écrite **sous le nom de celui qui l'a demandée** — pas du demandeur de la session ; un refus l'est aussi (échec), sous le nom de l'appelant refusé. Une session inconnue (`404`) ou qui n'est pas active (`409`) n'écrit rien. L'ordre des vérifications est : la session existe, l'appelant en a le droit, la session est active — un appelant sans droit reçoit donc le même `403` pour une session active ou terminée, et n'apprend rien de son état. Si l'Authorization Service ne répond pas, la réponse est `503` et **rien n'est terminé** (le demandeur, lui, n'a pas besoin du service pour mettre fin à sa propre session).

**Qui peut lire une session (ADR-0019).** Trois catégories de personnes, et rien d'autre :

1. **Le demandeur** de la session, sans aucune politique et sans que l'Authorization Service soit consulté.
2. **La personne qui l'a décidée** (approbation ou rejet d'une demande break-glass), pour **cette** session seulement.
3. **Quiconque détient une politique sur la ressource `session-read:account:<id du compte>`** (action `session:read`). Elle est refusée par défaut, et son préfixe est distinct de `vault:`, `breakglass:`, `breakglass-approve:` et `session-terminate:` : *pouvoir approuver une urgence, ou terminer une session, n'est pas pouvoir lire celle de quelqu'un d'autre*. Un approbateur qui n'est ni le demandeur ni le décideur reçoit `403` : il voit ce qu'il peut décider par la liste `GET /sessions?status=pending_approval`.

**Changement de comportement à l'installation de cette version :** avant, tout utilisateur authentifié lisait toute session ; maintenant, un auditeur ou une équipe de sécurité qui lisait les sessions des autres reçoit `403` tant que vous ne lui avez pas écrit de politique. Aucune n'est créée par défaut.

```sh
curl -X POST https://bastion.example.com/api/v1/policies \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"name": "secops-can-read-prod-db-01-sessions", "role": "secops",
       "resourcePattern": "session-read:account:<id-de-prod-db-01>",
       "actionPattern": "session:read", "effect": "allow"}'
```

Un `*` final est un préfixe : `session-read:account:*` couvre **tous** les comptes — et donc les **justifications d'urgence** de toutes les demandes ; réservez-le à un rôle réellement transverse, et gardez à l'esprit que `*` seul, ou `session*`, couvrent aussi cette ressource. Un refus explicite (`effect: deny`) l'emporte toujours. **Lire une session n'est pas lire ce qui s'y est tapé** : les commandes enregistrées restent derrière le rôle auditeur du Command Recorder.

Ce qui se passe : si l'Authorization Service ne répond pas, un tiers reçoit `503` (jamais une lecture faute de réponse) ; le demandeur et le décideur ne dépendent pas de lui. Le refus (`403`) est le même pour tous et ne dit rien de la session — ni le compte, ni le demandeur, ni la justification, ni l'état. **Une lecture servie à un titulaire de politique est un événement** `session.read` en succès (auteur = celui qui a lu, ressource = `session` et l'identifiant lu), écrit avant d'être servi et sans budget (ADR-0021) : c'est ce que vous relisez pour savoir **qui a lu quoi**. Celle du demandeur et celle du décideur n'écrivent rien. Un **refus** (`403`) en écrit un aussi, en échec, borné par identité (ADR-0020) : `session.read`, `success=false`, auteur = l'appelant refusé, ressource = `session` et l'identifiant sondé — c'est ce que vous relisez pour repérer une sonde. Un `404` (identifiant inconnu), un `503` ou un appelant sans nom n'écrivent rien ; **si l'audit ne répond pas, la lecture d'un titulaire de politique est un `503`** (rien n'est servi). Au-delà du budget (`SESSION_READ_AUDIT_BURST`, puis `SESSION_READ_AUDIT_RATE_PER_MINUTE`, voir `docs/administration/approval-workflows.md`), le refus reste identique mais n'est plus écrit un par un : cherchez la ligne « refused reads by user … are no longer written to the audit one by one » dans le journal du Broker, qui nomme l'identité (limites : `docs/deployment/configuration.md`, « Ce qui reste faux »).

**Ce qui se passe quand on termine (ADR-0018).** Terminer, c'est couper : le Broker dit d'abord au SSH Proxy de révoquer la session, et ne la marque terminée qu'après sa confirmation.

- L'opérateur connecté lit « `openbastion: session ended because it was terminated.` » (sans savoir qui l'a décidé), et sa connexion se ferme. Un ticket de connexion pas encore utilisé ne sert plus ; un `connect` en cours au même instant ne laisse pas de ticket. La session ne peut plus être établie, jusqu'à l'heure où elle aurait expiré de toute façon.
- Dans l'audit : `session.terminate` du Broker (au nom de celui qui a terminé), puis, pour **chaque connexion coupée**, `session.revoked` et `session.terminate` du proxy (le credential est purgé). Un arrêt du proxy, lui, **n'est pas** une révocation et n'écrit pas `session.revoked`.
- **Si le proxy est injoignable** (ou ne confirme pas dans les 5 secondes) : `503`, **la session reste `active`**, et un événement `session.terminate` en **échec** est écrit sous le nom de l'appelant — la tentative est tracée. Renouvelez le même appel quand le proxy est revenu : il aboutit. Tant que ce n'est pas fait, la session est ouverte ; si c'est urgent, coupez la connexion au niveau réseau ou arrêtez le proxy, puis terminez.
- **Le Broker termine aussi de lui-même** une session dont le droit a disparu (ADR-0223). L'événement `session.terminate` est alors sans auteur et porte `reason` : `access_revoked`, avec `cause` (`user_inactive`, `account_disabled`, `policy` ou `capability`), ou `reevaluation_unavailable`, avec en `cause` le service qui ne répondait plus. Si un changement signalé a déclenché la vérification, `cause_event_id` porte son identifiant (`chg_…`), que le journal du service qui l'a fait donne avec la politique, l'utilisateur ou le compte. L'audit en panne ne retarde pas la coupure : l'événement est écrit ensuite.
- Une terminaison **refusée** (`403`), d'une session inconnue (`404`) ou qui n'est pas active (`409`) ne contacte pas le proxy.
- Le proxy se souvient de la révocation pendant le temps qu'il restait à la session (plus une minute, au plus 7 jours), **en mémoire** : s'il redémarre, il oublie — sans conséquence, puisque le Broker n'émet plus de ticket pour une session terminée.

## Clé de la chaîne d'audit (ADR-0027)

Chaque événement d'audit est signé (HMAC-SHA256) avec la **clé de chaîne** de l'Audit Service : sans elle, personne ne peut réécrire la chaîne en base de façon qu'elle se vérifie encore.

- **`AUDIT_CHAIN_KEY_HEX`** — 64 chiffres hexadécimaux (32 octets ; `openssl rand -hex 32`). **Obligatoire avec `DATABASE_URL`** : sans elle, ou avec une valeur qui n'est pas une clé, l'Audit Service refuse de démarrer en nommant la variable (jamais la valeur). En mémoire (sans base), une clé aléatoire est tirée au démarrage et l'annonce le dit.
- **`AUDIT_CHAIN_PREVIOUS_KEYS_HEX`** — clés précédentes, séparées par des virgules, gardées **pour vérifier** ce qu'elles ont signé, jamais pour signer. **Rotation** : mettre la nouvelle clé dans `AUDIT_CHAIN_KEY_HEX`, l'ancienne dans `AUDIT_CHAIN_PREVIOUS_KEYS_HEX`, redémarrer ; la ligne de démarrage dit l'identifiant de la clé courante et le nombre de clés tenues (« signed with key b6e8…, 2 key(s) held »). Chaque événement porte l'identifiant (`chain_key_id`) de la clé qui l'a signé, jamais la clé.
- **Une clé perdue rend l'histoire qu'elle a signée invérifiable, définitivement** : `verify-chain` répond `409` « signed with chain key …, which this service does not hold ». Sauvegarder chaque clé **hors de la base et hors des sauvegardes de la base** (`docs/deployment/backup-restore.md`), pour toute la durée de rétention de l'audit.
- Chaque événement porte aussi **le service qui l'a écrit** (`emitter`), tiré de son certificat mTLS — jamais du corps de la requête ; vide quand `INTERNAL_TLS=disabled`.

## Ancrage de la chaîne hors de la base (ADR-0028)

L'Audit Service écrit périodiquement une **ancre** — l'identifiant et le hash du dernier événement qu'il a écrit, sous un HMAC avec la clé de chaîne — dans un fichier en ajout seul, **hors de la base**. `verify-chain` vérifie chaque ancre et exige que l'événement ancré soit encore dans la chaîne, avec le même hash : une chaîne réécrite (même entièrement, dans un format sans clé) ou tronquée avant la dernière ancre est un `409`.

- **`AUDIT_ANCHOR_FILE`** — chemin **absolu** du fichier d'ancres, **obligatoire avec `DATABASE_URL`** (refus de démarrer sans lui, ou si son répertoire n'existe pas). Il doit être **là où la base n'a aucun pouvoir** : un autre volume, idéalement un montage en ajout seul (WORM) ou une destination répliquée hors de l'hôte de la base ; quelqu'un qui peut écrire à la fois dans la base et dans ce fichier peut tout réécrire. Le fichier est créé au démarrage (droits 0600) puis seulement complété ; **un fichier qui a disparu n'est jamais recréé** : `verify-chain` répond `503` (la chaîne ne peut pas être garantie).
- **`AUDIT_ANCHOR_INTERVAL_SECONDS`** — période d'ancrage, **60** par défaut, de 1 à 3600 (hors bornes : refus de démarrer). Une ancre n'est écrite que si la tête a avancé. **Ce qui a été écrit depuis la dernière ancre** peut encore être tronqué sans être vu : la période est la fenêtre d'exposition.
- Un échec d'écriture d'une ancre n'arrête pas l'audit (les événements restent signés) : une ligne de journal par épisode (« anchoring the head of the chain failed »), puis « works again ».

## Vérification complète de la chaîne, en continu (ADR-0248)

L'Audit Service revérifie toute la chaîne au démarrage, puis toutes les 5 minutes : événements, ancres, archives et points signés. Il le fait même sans session ouverte. Entre deux passes, chaque ligne enregistrée ne vérifie que ce qui la précède de peu : son coût ne grandit plus avec le journal. Relire un enregistrement non plus : le service garde en mémoire la dernière preuve de chacun.

- **Si la vérification échoue, plus aucune ligne ne s'enregistre et plus aucun enregistrement n'est servi** : les sessions se coupent. L'alerte `audit.chain_unverified` part une fois par épisode ([`notifications.md`](notifications.md)). Le service réessaie toutes les 10 secondes et reprend seul dès que la chaîne se vérifie.
- Si aucune vérification n'aboutit pendant trois fois le délai (base illisible, par exemple), l'enregistrement s'arrête aussi.
- **Un ancien événement modifié dans la base se voit donc en 5 minutes environ, 15 au pire**, et non plus à la ligne suivante. Un événement récent modifié ou supprimé arrête toujours la ligne suivante.
- **`AUDIT_FULL_CHECK_SECONDS`** — le délai, **300** par défaut, de 60 à 3600 (hors bornes : refus de démarrer). Le service attend au moins dix fois la durée de la passe précédente : sur un très grand journal, le délai s'allonge seul. Le journal du service dit chaque durée et l'attente suivante.
- **Durée mesurée** : environ 8 secondes par million d'événements, sur 4 cœurs, sans charger le journal en mémoire. `verify-chain` coûte autant, et répond `503` si la base ne répond pas.
- **Après un redémarrage, relire un enregistrement attend la fin de la première vérification**, archives comprises : jusque-là, un enregistrement peut être refusé (`503`). Il suffit de réessayer. Enregistrer n'attend pas.
- **Mémoire** : environ 200 Mio par million d'enregistrements, archivés compris. Elle ne diminue pas.

## Export du journal vers un SIEM (ADR-0227)

**Désactivé par défaut** (le démarrage le dit). Activé, l'Audit Service envoie chaque événement du journal, dans l'ordre, à un collecteur HTTPS : Vector, Fluent Bit, Logstash ou un point d'entrée du SIEM. Aucun détail ne part (ni motif, ni ticket, ni adresse source), et le nom saisi à une connexion refusée est retenu.

- **`AUDIT_EXPORT_URL`** — `https`, ou `http` vers une adresse de bouclage. Seuls le schéma et l'hôte sont écrits au journal du service.
- **`AUDIT_EXPORT_NAME`** — le nom de la série : 1 à 32 caractères parmi `a-z`, `0-9` et `-`. En changer ouvre une nouvelle série, numérotée à partir de 1.
- **`AUDIT_EXPORT_START`** — `now` (défaut) ou `oldest` : le plus ancien événement encore en base. Lu seulement à l'ouverture d'une série.
- **`AUDIT_EXPORT_CERT_FILE` et `AUDIT_EXPORT_KEY_FILE`** (certificat client), ou **`AUDIT_EXPORT_TOKEN_FILE`** (jeton de 16 à 4096 caractères, envoyé en `Authorization: Bearer`). L'un des deux est exigé, les deux sont possibles. Ils sont relus sur disque : un renouvellement ne demande pas de redémarrage.
- **`AUDIT_EXPORT_CA_FILE`** — facultatif : l'autorité du collecteur. Sans lui, celles du système.
- **Tout ou rien** : une configuration partielle, mal formée ou sans `DATABASE_URL` est un refus de démarrer.

La mise en place pas à pas, avec une configuration de Vector et les règles du SIEM, est dans [`siem-export.md`](siem-export.md).

**Réglez le collecteur pour ne répondre `2xx` qu'après avoir écrit.** Ce qu'il acquitte puis perd n'est pas renvoyé ; le trou se voit, il ne se répare pas seul.

Chaque requête porte des lignes JSON (`application/x-ndjson`) : 500 événements et 1 Mio au plus.

```json
{"schemaVersion":1,"kind":"event","export":"siem","sequence":42,"id":"evt_…","at":"2026-12-24T09:00:00Z","actorId":"usr_…","action":"session.connect","result":"success","resourceType":"session","resourceId":"ses_…","resourceWithheld":false,"emitter":"session-broker","hash":"…","previousHash":"…"}
{"schemaVersion":1,"kind":"heartbeat","export":"siem","lastSequence":42,"lastHash":"…","at":"2026-12-24T09:01:00Z","pending":0}
```

Ce que le SIEM doit surveiller, par `export` :

- **un numéro absent** dans la suite des `sequence`, ou un `previousHash` différent du `hash` de la ligne d'avant : une ligne a été perdue ou effacée ;
- **un même numéro avec un autre `hash`** : une réécriture, ou une base rendue à une sauvegarde plus ancienne ;
- **aucun `heartbeat` depuis quelques minutes** : l'export est arrêté ou coupé. Il en part un toutes les 60 secondes ;
- **`audit.export_stopped`**, ou un `audit.export_started` que personne n'attendait : il est écrit à l'ouverture et à chaque changement d'hôte. L'hôte et le code d'une panne sont dans la chaîne (`audit_events.details`) et dans le journal du service ; ni l'écran `Journal` ni le SIEM ne les reçoivent.

Une ligne peut arriver deux fois, toujours identique : dédoublonnez sur `export` et `sequence`.

| Ce qui arrive | Ce que vous voyez |
|---|---|
| Le collecteur ne répond pas, ou répond autre chose que `2xx` | Les événements s'écrivent ; « the export stopped » une fois par épisode ; nouvel essai après 1 s, puis deux fois plus tard à chaque fois, 60 s au plus. Après 15 minutes, `audit.export_failing` (`unreachable` ou `refused`) dans la chaîne et par le webhook d'alerte |
| Le collecteur répond `413` | Le lot est coupé en deux, puis regrossit |
| Un événement en base ne se vérifie pas | L'export s'arrête juste avant lui : `audit.export_failing` (`chain_mismatch`) aussitôt. Il ne repart qu'au redémarrage |
| Le curseur a été changé en base | `audit.export_failing` (`cursor_moved`) aussitôt |
| Un mois à archiver n'est pas encore livré | « refused: … not yet delivered to the export » : il reste en base |

**Un collecteur mort fait grossir la base** au-delà de la rétention voulue. Réparez-le, ou retirez la configuration : `audit.export_stopped` est alors écrit dans la chaîne, et l'archivage reprend.

### Vérifier ce que le SIEM a gardé

Depuis une autre machine que celle de l'Audit Service, sans la clé de chaîne. Exportez du SIEM les lignes telles qu'elles ont été reçues, une par ligne, battements compris :

```sh
audit-service verify-export --file /copie/siem.ndjson
DATABASE_URL=… audit-service verify-export --file /copie/siem.ndjson   # et la base, en lecture seule
```

- L'ordre et les doublons ne comptent pas, ni les champs ajoutés par le SIEM. `--file -` lit l'entrée standard ; `--export <nom>` ne garde qu'une série.
- **Sans la base**, il trouve une ligne absente, deux lignes différentes sous un même numéro et un lien rompu. Une ligne modifiée qui garde son `hash` ne se voit pas.
- **Avec `DATABASE_URL`**, chaque ligne est comparée à l'événement en base : une ligne modifiée se voit, et un passé réécrit aussi, même avec la vraie clé. Un rôle limité à ces colonnes suffit :

```sql
GRANT SELECT (seq, id, ts, actor_id, action, resource_type, resource_id, success, prev_hash, hash, emitter) ON audit_events TO auditeur;
```

- Un désaccord est une erreur (code de sortie 1) qui nomme les lignes, 20 au plus, puis compte les autres.
- **Lisez les `WARNING`** : début absent, aucun battement (la fin peut manquer), ou lignes non comparées parce que leurs mois sont archivés. Pour ces mois, utilisez `verify-archive` ou `verify-checkpoints`.
- **Lisez la date du dernier battement** : si l'export a été coupé, ou si la fin et ses battements ont été retirés ensemble, seuls cette date et le nombre d'événements plus récents en base le montrent.
- L'outil dit `linked`, jamais « chaîne vérifiée » : recalculer les hash demande la clé (`verify-chain`).

Trois jauges sur `/metrics` : `openbastion_audit_export_pending_events`, `openbastion_audit_export_lag_seconds` et `openbastion_audit_export_failing`.

## Points de contrôle signés, hors de l'hôte (ADR-0230)

**Désactivés par défaut** (le démarrage le dit). Sans eux, qui écrit à la fois dans la base et dans le fichier d'ancres peut couper la fin des deux sans être vu, et sans la clé. Activés, l'Audit Service fait signer la tête de la chaîne par Transit (Ed25519) et la dépose, numérotée et liée au point précédent, dans un bucket dont rien ne s'efface avant l'échéance. **Mettez ce bucket sur une autre machine** : sur le même hôte, il n'arrête pas qui tient cet hôte.

- **`AUDIT_POINT_KEYS_FILE`** — fichier absolu des clés publiques, une ligne par version : `<version> <base64>`. Il s'exporte de Transit (voir [`../security/key-management.md`](../security/key-management.md)) et se relit à chaque point.
- **`AUDIT_POINT_INTERVAL_SECONDS`** — **300** par défaut, de 60 à 3600. Un point n'est fait que si la tête a avancé.
- **`S3_ENDPOINT`, `S3_BUCKET`, `S3_ACCESS_KEY`, `S3_SECRET_KEY`, `S3_RETENTION_DAYS`** (sans défaut), et au besoin `S3_CA_FILE`, `S3_TLS_SERVICE`. Le bucket est dédié, versionné, sous Object Lock, avec exactement cette rétention par défaut en `COMPLIANCE` ; sinon rien n'est publié.
- **`TRANSIT_*`** — comme pour le Vault, avec une clé et un jeton propres à cet usage.
- **Tout ou rien** : une configuration partielle ou mal formée est un refus de démarrer. **Avec la rétention**, `S3_RETENTION_DAYS` vaut au moins 31 × (`AUDIT_RETENTION_MONTHS` + 1), sinon refus de démarrer : 403 jours pour 12 mois.

Les droits S3 de l'Audit Service, pour SeaweedFS : `Read`, `Write` et `List` sur ce seul bucket, plus `GetBucketObjectLockConfiguration`. Pas `PutBucketObjectLockConfiguration` : la rétention se pose avec une autre identité, par `recording-provisioner` et son `S3_BUCKET`.

| Ce qui arrive | Ce que vous voyez |
|---|---|
| Transit ou S3 ne répond pas | Les événements s'écrivent ; « no signed checkpoint published » une fois par épisode, puis « work again » ; nouvel essai dans la minute |
| La série n'a pas encore pu être relue depuis le démarrage | `verify-chain` : `503` |
| L'événement du dernier point n'est plus en base sans être dans une archive signée, ou n'a plus le même hash | `verify-chain` : `409` qui nomme le point ; plus aucun point publié |
| Deux points différents, signés tous deux, sous un même numéro | `409`, définitif : quelqu'un d'autre a fait signer. Après enquête, un nouveau bucket |
| Un objet qui n'est pas un point signé | Ignoré, compté et journalisé : qui l'a déposé tient les identifiants du bucket |

Deux jauges sur `/metrics`, avec une base : `openbastion_audit_signed_checkpoint_age_seconds` (absente sans point ; elle croît aussi quand rien ne s'écrit) et `openbastion_audit_signed_checkpoint_ignored_objects`.

**Vérifier depuis une autre machine, sans secret** — sur une copie du bucket, **toutes versions comprises** (un marqueur de suppression cache un point à une copie ordinaire). Chaque fichier garde le nom de l'objet, suivi au besoin de `.<version>` :

```sh
aws s3api list-object-versions --bucket audit-points --query 'Versions[].[Key,VersionId]' --output text |
  while read -r key version; do
    mkdir -p "/copie/$(dirname "$key")"
    aws s3api get-object --bucket audit-points --key "$key" --version-id "$version" "/copie/$key.$version" > /dev/null
  done
audit-service verify-checkpoints --dir /copie --keys /cles/audit-points.pub
DATABASE_URL=… audit-service verify-checkpoints --dir /copie --keys /cles/audit-points.pub   # et la base, en lecture seule
```

- L'outil dit `signed`, jamais « chaîne vérifiée » : recalculer les hash demande la clé. **Avec `DATABASE_URL`**, il contrôle que l'événement de chaque point est en base, ou dans une archive, avec le hash signé : c'est ce qui trahit une réécriture faite avec la vraie clé. Un rôle qui n'a que `SELECT` sur `audit_events` suffit.
- **Les archives signées sont vérifiées aussi** : pour chacune, une copie doit avoir les octets signés, et suivre la précédente. Une ligne `signed: archive …` par archive.
- **Lisez la date du dernier point** : une copie dont la fin manque ne se distingue pas d'une série qui s'arrête là. `WARNING` signale un début manquant (échu, ou retiré).
- Prenez les clés publiques dans Transit, pas sur l'hôte vérifié.

## Rétention : archiver les vieux mois hors de la base (ADR-0032)

**Désactivée par défaut** : sans les deux variables suivantes, rien ne quitte jamais `audit_events`. Activée, l'Audit Service archive, au démarrage puis toutes les heures, les **mois civils entiers** plus vieux que la rétention, le plus ancien d'abord, un à la fois. Pour chaque mois, il **vérifie toute la chaîne** (événements et ancres), revérifie le mois en le lisant, écrit l'archive, la **relit**, ajoute un **point de contrôle** sous la clé de chaîne au fichier d'ancres, écrit l'événement `audit.archived` dans la chaîne, puis seulement supprime le mois de la base. `verify-chain` repart ensuite du dernier point de contrôle.

**Avec les points signés (ADR-0230)**, l'archive relue est d'abord copiée dans le bucket verrouillé (`archives/v1/`), relue par sa version et signée. Si S3 ou Transit ne répond pas, **aucun mois ne quitte la base** ; réessai à l'heure suivante. Au premier passage après l'activation, les archives déjà faites sont vérifiées, puis copiées et signées dans l'ordre : gardez-les dans `AUDIT_ARCHIVE_DIR` jusque-là.

- **`AUDIT_ARCHIVE_DIR`** — répertoire **absolu**, existant, où sont écrites les archives `audit-AAAA-MM.jsonl` (un événement par ligne, tous les champs, droits 0600, jamais écrasées). Comme le fichier d'ancres, **hors de la portée de la base** : un autre volume, idéalement un stockage objet ou un montage en ajout seul (WORM) avec la durée de conservation légale.
- **`AUDIT_RETENTION_MONTHS`** — nombre de mois gardés en base, **de 1 à 120** (hors bornes : refus de démarrer). Avec 12 au 15 mars 2027, les mois jusqu'à février 2026 inclus sont archivés.
- Les deux vont ensemble (l'une sans l'autre : refus de démarrer), et demandent `AUDIT_ANCHOR_FILE` (les points de contrôle y sont gardés).
- **Un mois de plus de 256 Mio (environ 585 000 événements sans grand détail) ne se relit pas** : avec les points signés, il reste en base et l'archivage s'arrête là. Prévoyez aussi, au moment de l'archivage, plusieurs fois la taille de l'archive en mémoire.
- **Si la chaîne ne se vérifie pas, rien n'est archivé ni supprimé** : une ligne de journal par épisode (« archiving stopped, nothing more leaves the database »), réessai à l'heure suivante.
- **Détruire une archive** à la fin de la durée légale se fait par le stockage (cycle de vie, rétention WORM), jamais par le service. La chaîne en base reste vérifiable sans elle ; ce qu'elle contenait n'est plus consultable.
- **Vérifier une archive hors ligne** (ADR-0192) — sur une copie des archives et du fichier d'ancres, sans base ni réseau, avec la clé de chaîne dans l'environnement (jamais en argument) :

  ```sh
  AUDIT_CHAIN_KEY_HEX=… AUDIT_CHAIN_PREVIOUS_KEYS_HEX=… \
    audit-service verify-archive --anchors /copie/anchors.jsonl --dir /copie/archives [--archive audit-2025-01.jsonl]
  ```

  Une ligne `verified …` par archive vérifiée (nombre d'événements, premier et dernier identifiant, SHA-256), sortie 0 ; sinon le refus, sortie 1, et rien n'est dit vérifié. Une archive se vérifie sans les précédentes : celles détruites à la fin de leur durée légale ne manquent pas. L'outil n'écrit rien, pas même le fichier d'ancres s'il est absent.
- **Un retour à un binaire d'avant ADR-0032** sur un fichier d'ancres qui contient des points de contrôle fait répondre `verify-chain` en `409` (« not an anchor ») : ce binaire ne connaît pas ces lignes.

## Les connexions (ADR-0064)

Chaque jeton émis est un événement `auth.login` ou `auth.login_mfa` de la chaîne, écrit avant l'émission ; les gestes du second facteur (`auth.mfa_enrollment_code_issued`, `auth.mfa_enrolled`, `auth.mfa_reset`) avant d'être faits ; les refus (`auth.login_refused`) au mieux, dans un budget par nom de connexion. Chaque connexion et chaque refus disent dans leurs détails qui répond du compte : `identity_source` (`local`, `oidc`, `ldap`) et, pour un fournisseur ou un annuaire, `identity_provider` (son `id`, ou `(variables)` pour celui des variables `OIDC_*`/`LDAP_*` ; ADR-0076). Un refus dû à SCIM (ADR-0244) a pour `reason` `scim_inactive`, `scim_deleted`, `scim_not_announced`, `scim_no_identifier` ou `scim_roles_withheld` ; un secret SCIM créé, révoqué ou proche de sa fin donne `auth.scim_token_created`, `auth.scim_token_revoked`, `auth.scim_token_expiring`, jamais sa valeur ; des départs trop nombreux, retenus puis confirmés, `auth.scim_departures_held` et `auth.scim_departures_confirmed` ; un fournisseur qui n'appelle plus, puis de nouveau, `auth.scim_provider_silent` et `auth.scim_provider_heard` (ADR-0252). **Sans Audit Service, personne ne se connecte.** Les gestes sur un compte (`auth.user_created`, `auth.user_enabled`, `auth.user_roles_changed`, `auth.user_disabled`, `auth.user_activation_code_issued`, `auth.user_activated`, et `auth.user_directory_revoked` quand son annuaire ne donne plus aucun rôle à un compte, ADR-0229) sont décrits dans [`user-accounts.md`](user-accounts.md) : ceux qui retirent un accès n'attendent pas l'audit, qui reçoit leur événement ensuite. Le détail est dans [`../deployment/configuration.md`](../deployment/configuration.md).

## Chercher dans les commandes enregistrées (ADR-0080)

`GET /recordings/search?q=…&from=…&to=…` cherche `q` (3 à 256 caractères, sous-chaîne, sans casse) dans les commandes des sessions dont l'enregistrement a commencé dans la fenêtre. **Il n'y a pas d'index** : le Command Recorder déchiffre ces sessions à la volée, et jette le clair.

- **Bornes fixes** : 31 jours, 200 sessions (les plus récentes d'abord), 50 commandes par session, 1 000 au total. Au-delà, `truncated` est vrai : resserrez la fenêtre. Ces bornes ne se règlent pas.
- **Seulement ce que vous pouvez lire** : chaque session est autorisée (`recording:session:read`) avant d'être déchiffrée ; une session refusée n'apparaît pas.
- **Dans la chaîne** : un `recording.search` avant tout déchiffrement (la fenêtre, les nombres de sessions candidates, autorisées et refusées, et `q_hmac`, une empreinte HMAC-SHA-256 de `q`) ; puis un `recording.read` par session dont la réponse montre des commandes, avec le `search_id`. **Le texte cherché n'est jamais dans la chaîne ni dans les journaux.** Avec la clé, on peut vérifier après coup qu'un texte donné a été cherché : `printf '%s' "<q normalisé>" | openssl dgst -sha256 -mac HMAC -macopt hexkey:"$(tr -d '\n' < search-key)"`, la normalisation étant NFC puis le repli de casse Unicode.
- **Sans audit, rien** : l'Audit Service ou l'Authorization Service muet, `503`.
- **Activation** : `SEARCH_AUDIT_KEY_FILE` sur le Command Recorder (32 octets en hexadécimal, fichier `0600` : `openssl rand -hex 32 > search-key && chmod 600 search-key`). Sans elle, `404`. Gardez-la comme un secret, et sauvegardez-la : perdue, les empreintes passées ne se vérifient plus.
- **Durée mesurée** : 1,1 à 1,5 s pour 200 sessions de 50 commandes, chaque clé désenveloppée par un vrai Transit (OpenBao local).

## Chercher des sessions (ADR-0080)

`GET /sessions/search?q=…&from=…&to=…` cherche dans les métadonnées des sessions : le demandeur, le compte privilégié, la justification et le ticket. `q` est une sous-chaîne sans casse, sans joker (`%` et `_` sont eux-mêmes), facultative. Filtres : `status` (le statut effectif), `protocol`, `requestedBy`, `privilegedAccountId`, `breakGlass`.

- **Même fenêtre** : 31 jours au plus. **50 sessions par page**, les plus récentes d'abord ; `next` dit où commence la suivante. Une page regarde au plus 500 sessions : une recherche dans un compte que vous ne pouvez pas lire s'arrête là, et `next` permet de continuer.
- **Ce que vous pouvez lire, comme pour une lecture** (ADR-0021) : vos sessions, celles que vous avez décidées, et celles d'un compte où vous détenez `session:read` sur `session-read:account:{id}`.
- **Dans la chaîne** : chaque session servie au titre d'une politique est un `session.read` écrit **avant** la réponse ; une seule manque, rien n'est servi (`503`). Vos propres sessions et celles que vous avez décidées n'écrivent rien : vous n'y apprenez rien de nouveau.

*À venir* — les deux recherches dans l'Admin UI.


## Rapprocher les injections de secrets Vault (ADR-0112)

Le CLI d'administration peut rapprocher les événements `session.secret_injection_started`, `session.secret_injected` et `session.secret_injection_failed`, y compris ceux des archives historiques après vérification de chaque archive et de ses checkpoints. Cette lecture est strictement en lecture seule et reste réservée au certificat mTLS `admin-cli` ; elle n'est pas exposée à l'Admin UI tant que l'ADR-0113 proposé n'a pas été accepté.

```sh
openbastion-cli audit secret-injections \
  -audit unix:///run/openbastion/audit-service/internal.sock \
  -limit 100 \
  -output table
```

Le CLI utilise `INTERNAL_TLS=required` (défaut), `TLS_CERT_FILE`, `TLS_KEY_FILE` et `TLS_CA_FILE` avec le certificat `admin-cli`. La sortie JSON est disponible avec `-output json`. Pour la page suivante, reprendre la valeur `next_before` avec `-before` :

```sh
openbastion-cli audit secret-injections \
  -audit unix:///run/openbastion/audit-service/internal.sock \
  -limit 100 \
  -before 0123456789abcdef0123456789abcdef \
  -output json
```

`completed` signifie uniquement qu'un événement terminal positif cohérent a été journalisé ; cela ne prouve pas la réception intégrale du secret par la cible. `failed` peut correspondre à une frappe partielle et `outcome_unknown` signifie que les preuves ne permettent pas de conclure. **Ne jamais relancer automatiquement une injection** : vérifier manuellement l'état de la cible avant toute nouvelle action. Le CLI refuse les réponses sans `Cache-Control: no-store`, les couvertures d'archives incomplètes, les identifiants invalides et les réponses supérieures à 1 Mio.


### Rapprochement des injections Vault

Dans **Enregistrements**, le panneau « Rapprochement des injections Vault » présente les résultats corrélés de l’Audit Service, y compris les archives vérifiées. L’accès est réservé aux rôles auxquels une politique explicite attribue `audit:secret-injections:read` sur `audit:secret-injections:all`. Cette permission est transverse à tous les comptes et toutes les sessions ; elle n’est pas implicite pour `platform-admin` ni `session-auditor`. La consultation est en lecture seule et ne modifie pas la chaîne d’audit. `outcome_unknown` et `failed` exigent une vérification manuelle de la cible ; aucune réinjection automatique n’est proposée.


## Journal d'audit (ADR-0212)

`GET /audit/events` rend une page des événements de la chaîne d'audit, archives comprises, les plus récents d'abord. `GET /audit/events/{eventId}` rend un événement avec sa signature. Le rôle doit avoir une politique explicite sur l'action `audit:journal:read` et la ressource exacte `audit:journal:all`. Aucun rôle ne la reçoit implicitement, pas même `platform-admin`. Le compte `auditor` du sandbox la reçoit par le seed (`session-auditor-journal`).

```sh
curl -sS -X POST "$GATEWAY/policies" -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"auditors-journal","role":"auditor","resourcePattern":"audit:journal:all","actionPattern":"audit:journal:read","effect":"allow"}'
curl -sS "$GATEWAY/audit/events?action=session.create&dateFrom=2026-12-01T00:00:00Z&pageSize=100" \
  -H "Authorization: Bearer $AUDITOR_TOKEN"
```

- **Filtres** : `actor`, `action`, `dateFrom`, `dateTo`, exacts. `actor` est l'identifiant de l'utilisateur, pas son nom de connexion. La fenêtre fait 31 jours au plus ; sans dates, les 31 derniers jours.
- **Pages suivantes** : redonner `dateFrom` et `dateTo` tels que la première page les a rendus. Chaque lecture ajoute un événement au journal ; sans fenêtre fixe, les pages se décalent.
- **Ce qui n'est jamais servi** : les détails des événements (tickets, notes, adresses), et le nom saisi lors d'une connexion refusée, qui est parfois un mot de passe. L'événement paraît alors avec `resourceWithheld`.
- **Exception** : le détail d'un `session.terminate` de terminaison groupée donne son motif et son lot (`terminationReason`, `terminationBatchId`, ADR-0224). La liste ne les donne pas.
- **Seconde exception** : le détail d'un événement `session.*` ou `workflow.*` donne `requestedBy` et `onBehalfOf` quand un administrateur a ouvert la session pour une autre personne (ADR-0207). L'acteur reste celui qui agit : `session.connect` nomme la personne qui se connecte.
- **Chaque lecture servie est écrite dans la chaîne** au nom du lecteur (`audit.journal.served`, `audit.journal.event_served`). Un refus `403` ne l'est pas.
- `429` `journal_busy` : l'Audit Service sert déjà 2 lectures du journal ; attendre `Retry-After`.
- `503` : Authorization ou Audit Service indisponible, historique non vérifiable, ou lecture non écrite. Ce n'est pas un verdict de falsification : seul `verify-chain` en donne un.
- **Ce qui est vérifié** (ADR-0249) : les événements récents, puis tout ce que la période demandée fait lire, archives comprises. Une altération là fait refuser la lecture aussitôt. Ailleurs, la lecture est servie, juste, et la vérification de fond la voit en 5 minutes environ ; tout est alors refusé.
- **Coût** : il suit la période, pas l'âge de l'installation. Les durées mesurées sont dans ADR-0249. Une période qui touche un mois archivé lit tout ce mois. Un identifiant inconnu coûte une vérification complète : « introuvable » n'est jamais répondu pour un événement supprimé.
- **Après un redémarrage**, la première lecture attend la fin de la première vérification complète, environ 8 secondes par million d'événements. Au-delà de 30 secondes, la Gateway répond une erreur : réessayer.
- **Dans l'Admin UI** : Audit & conformité, onglet Journal d'audit. L'onglet lit une page à son ouverture ; sans la permission, il la nomme et ne lit rien.

## Relevé d'activité privilégiée (ADR-0160)

L'Audit Service calcule un relevé agrégé de l'activité privilégiée sur une période fermée d'au plus 92 jours : actions, sessions par protocole, approbations, break-glass, injections de secrets classées comme en ADR-0112, alertes par sévérité. Il le compte sur la chaîne d'audit et les archives, toutes vérifiées dans la même lecture. Si l'une ne se vérifie pas, aucun rapport n'est rendu (`503`), jamais un rapport partiel. Le relevé ne nomme personne : ni acteur, ni compte, ni cible.

**Par l'API publique** (ADR-0160, incrément 3) : `GET /reports/privileged-activity?from=…&to=…`, avec un jeton. Le rôle doit avoir une politique explicite sur l'action `audit:activity-report:read` et la ressource exacte `audit:activity-report:all`. Aucun rôle ne la reçoit implicitement, pas même `platform-admin`. Le compte `auditor` du sandbox la reçoit par le seed (`session-auditor-activity-report`). Pour la donner à un autre rôle :

```sh
curl -sS -X POST "$GATEWAY/policies" -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"auditors-activity-report","role":"auditor","resourcePattern":"audit:activity-report:all","actionPattern":"audit:activity-report:read","effect":"allow"}'
curl -sS "$GATEWAY/reports/privileged-activity?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00Z" \
  -H "Authorization: Bearer $AUDITOR_TOKEN"
```

- `from` et `to` sont les seuls paramètres acceptés : tout autre paramètre, dont un `actor_id`, donne `400`. Le lecteur écrit dans la chaîne est l'utilisateur du jeton.
- `403` sans la politique. Ce refus n'est pas écrit dans la chaîne d'audit (décision de l'incrément 3 d'ADR-0160).
- `429` `report_busy` quand l'Audit Service calcule déjà 2 rapports : attendre `Retry-After`.
- `503` : Authorization ou Audit Service indisponible, historique non vérifiable, ou lecture non écrite. La Gateway ne relaie aucun diagnostic interne ; la cause est dans le journal de l'Audit Service.

**Dans l'Admin UI** : **Audit & conformité**, onglet **Rapports** (ou le bouton « Générer un rapport »). Choisir deux jours, inclus, en UTC, puis « Générer le relevé ». La page affiche la couverture, l'heure du calcul et l'empreinte à côté des compteurs. Sans la permission, l'onglet dit laquelle manque et le bouton reste grisé.

Par la route interne, avec le certificat `admin-cli` :

```sh
curl --fail --silent --show-error \
  --cacert .pki/ca.pem --cert .pki/admin-cli/cert.pem --key .pki/admin-cli/key.pem \
  -H 'Content-Type: application/json' \
  -d '{"from":"2026-11-01T00:00:00Z","to":"2026-12-01T00:00:00Z"}' \
  --unix-socket /run/openbastion/audit-service/internal.sock \
  https://audit-service/audit/v1/reports/privileged-activity
```

Si l'Audit Service écoute sur un port (`PORT`), retirer `--unix-socket` et donner `https://audit-service:8082`.

- **Chaque lecture est écrite dans la chaîne** avant d'être servie (`audit.activity_report.served`, avec l'empreinte du rapport). Lire un relevé laisse donc une trace, au nom de `admin-cli` ou de l'utilisateur que la Gateway a vérifié.
- **Vérifier un relevé reçu** : la même période redonne la même empreinte (`report_digest`), même après archivage des mois qu'elle couvre. Une empreinte différente pour la même période signifie qu'un événement de la période a changé, été ajouté ou été retiré : vérifier alors la chaîne avec `verify-chain`.
- **Ce que le relevé ne fait pas** : pas de score de risque, pas de verdict de conformité ni d'intégrité. `503` n'est pas un verdict de falsification : seul `verify-chain` en donne un.
- **Ce qui est vérifié** (ADR-0249) : tout ce que la période fait lire, et toutes les preuves de ses injections, même après elle. Une altération là fait refuser le relevé aussitôt. Ailleurs, la vérification de fond la voit en 5 minutes environ ; tout est alors refusé.
- **Coût** : il suit la période, pas l'âge de l'installation. Les durées mesurées sont dans ADR-0249. Une période qui touche un mois archivé lit tout ce mois. Après un redémarrage, le premier relevé attend la vérification complète, environ 8 secondes par million d'événements.

## File de détection des alertes de session (ADR-0117/0122)

L’Audit Service transforme en arrière-plan les événements sources authentifiés du catalogue v4 en occurrences opérateur. La source reste dans la chaîne signée ; la projection `session_alerts` ne contient que l’identifiant de session, la règle/version, la sévérité et un résumé constant. La file de détection est distincte de la file webhook `alert_outbox`.

Le catalogue v3 ajoute les politiques de commande SSH (ADR-0228) : `session.command-alerted` (haute) et `session.command-refused` (moyenne), émises par le SSH Proxy seulement. Le catalogue v4 ajoute les mêmes pour un pod (ADR-0238), émises par le Kubernetes Proxy : `session.command-alerted.kubernetes` et `session.command-refused.kubernetes`.

Une ligne à approuver laisse `session.command_review_requested`, puis `_approved` ou `_rejected` (acteur : qui a décidé), `_granted` quand elle est utilisée, `_expired` ou `_cancelled` sinon, et `recording.command_reviewed` à chaque lecture. Si elle ne part pas, `session.command_refused` en donne la raison (`review_…`) et le `review_id`. Aucun de ces événements ne porte la ligne. Ils ne lèvent pas d'alerte, sauf `session.command_refused`.

Avant chaque alerte, le worker vérifie les événements récents et la signature de l'événement source ; la vérification de fond répond du reste (ADR-0249). Son coût ne grandit plus avec le journal. Tant que cette vérification échoue, aucune alerte n'est créée. En cas d’erreur, l’élément reste dans `session_alert_detection_outbox` et sa prochaine tentative est différée ; une saturation à 4 096 éléments refuse atomiquement un nouvel événement source candidat, conformément au fail-closed. Surveillez les erreurs `session alert detection worker unavailable` et la croissance de cette table.

Dans **Sessions > Alertes**, l’opérateur consulte uniquement les occurrences visibles par sa permission `session-alerts:read`. Le résumé est un instantané serveur ; la liste est limitée à 50 éléments par page et filtrable par statut et sévérité. Un acquittement nécessite `session-alerts:acknowledge`, une confirmation explicite et la révision affichée ; l'Audit Service inscrit l'événement signé et la projection dans la même transaction. Un `409` signifie que l'occurrence a changé entre-temps : la vue est rechargée, sans rejouer l'ancienne révision. Un `403` indique une permission manquante ; un `503` signifie que l'action ne peut pas être confirmée. Cette permission de file ne confère jamais `session.read` sur la session associée. En production, vérifier que `durable=true` et que l'Audit Service utilise PostgreSQL ; le mode mémoire est réservé au développement et aux tests.
