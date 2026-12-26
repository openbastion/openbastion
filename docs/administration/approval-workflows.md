# Workflows d'approbation

## Approbation d'une session ordinaire (ADR-0067)

Un compte peut exiger une approbation indépendante avant qu'une session ordinaire s'ouvre. Le réglage appartient au compte : il se pose à sa création ou par `PUT /vault/accounts/{id}/approval` avec `{"approvalRequired":true|false}`. Seul un appelant autorisé à administrer le compte peut le modifier ; le Vault audite le changement avant de l'appliquer. Un changement ne modifie pas les demandes déjà en attente.

Quand le réglage est actif, `POST /sessions` exige un `ticket` qui respecte `APPROVAL_TICKET_PATTERN`. Sans cette variable, le format par défaut autorise de 1 à 64 lettres, chiffres et caractères `-`, `_`, `.`, `:`, `/`. Le motif configuré est une expression RE2, ancrée automatiquement au début et à la fin ; par exemple `(INC|CHG)[0-9]{7}`. La valeur est toujours limitée à 128 octets. Un ticket est une référence, non un secret ; OpenBastion ne vérifie pas son existence dans un ITSM.

La demande reste `pending_approval` jusqu'à décision ou expiration. L'approbateur doit détenir `session-approve:account:<id>` et être une autre personne que le demandeur. Il décide dans le User Portal, rubrique **Approbations** ([guide de l'approbateur](../user-guide/approving-requests.md)) : il n'a pas besoin d'accès à l'Admin UI, où la même liste existe pour un administrateur approbateur. Le droit `breakglass-approve` ne suffit pas. Le ticket est affiché avec la demande et inclus dans les événements d'audit de demande et de décision, dans les détails protégés par le hash v4 (ADR-0068). Un ticket invalide est refusé et sa valeur n'est ni conservée ni recopiée dans l'audit. Sans écriture d'audit, aucune demande ni décision n'est acceptée.

La fenêtre de décision et le plafond des demandes en attente partagent les réglages du break-glass (`BREAKGLASS_APPROVAL_WINDOW_MINUTES` et `BREAKGLASS_MAX_PENDING_PER_REQUESTER`). Voir [la configuration du déploiement](../deployment/configuration.md) pour le motif de ticket et les limites associées.

Quand un administrateur a ouvert la session pour une autre personne (ADR-0207), c'est le supérieur de **cette personne** qui décide. Ni elle ni l'administrateur ne le peuvent, même avec la politique d'approbation. Si l'administrateur est ce supérieur, ou si la personne n'en a pas, la demande est refusée aussitôt (`409`).

## Accès d'urgence (break-glass)

Quand le recorder est en panne et qu'un incident ne peut pas attendre, une session peut s'exécuter **sans enregistrement acquitté**. C'est une dérogation à l'enregistrement et rien d'autre (ADR-0009) : l'authentification, les droits `session:create`, le Vault et l'audit restent en vigueur. **Désactivé par défaut**, il se règle à deux endroits qui doivent tous deux être d'accord — et, une fois activé, **une demande attend l'approbation d'une seconde personne** (ADR-0011, voir plus bas) :

| Où | Variable | Effet |
|---|---|---|
| Session Broker | `BREAKGLASS_MAX_MINUTES` | Durée maximale d'une session break-glass, en minutes. Absente ou `0` : désactivé. Un texte ou un négatif est une erreur fatale au démarrage. Revenir à `0` coupe la possibilité **immédiatement**, y compris pour les sessions déjà accordées mais pas encore ouvertes. |
| SSH Proxy | `BREAKGLASS_ENABLED=true` | Autorise ce proxy à honorer une dérogation. Ignoré (avec un avertissement) hors `RECORDING_POLICY=required`. |
| Session Broker | `BREAKGLASS_APPROVAL` | `required` (**défaut**) : une demande break-glass attend l'approbation d'une autre personne. `disabled` : l'ancien comportement à une seule personne (ADR-0009), à demander **par son nom** — le Broker l'annonce au démarrage (« WITHOUT APPROVAL »). Toute autre valeur est une erreur fatale. |
| Session Broker | `BREAKGLASS_APPROVAL_WINDOW_MINUTES` | Délai laissé pour décider, de 1 à 1440 (défaut **15**). Passé ce délai la demande est `expired` et ne peut plus être décidée. Tout autre texte ou nombre est une erreur fatale. |
| Session Broker | `BREAKGLASS_REVIEW_DUE_HOURS` | Délai laissé pour faire la revue d'un break-glass terminé (ADR-0193), de 1 à 720 heures (défaut **72**). Passé ce délai, le balayage du Broker écrit `session.breakglass_review_overdue` à l'audit, une fois par session, puis prévient le webhook (`breakglass.review_overdue`). Il n'existe pas de valeur « désactivé » ; un texte, `0`, un négatif ou plus de 720 est une erreur fatale au démarrage. Le Broker annonce le délai au démarrage. |
| Session Broker | `BREAKGLASS_NOTIFY_URL` | URL d'un webhook (récepteur générique, Slack, Teams, selon `BREAKGLASS_NOTIFY_FORMAT`) prévenu quand une demande break-glass est déposée, approuvée ou rejetée (ADR-0012). Absente : aucune notification, les approbateurs consultent la liste. **https exigé** (http seulement vers une adresse de boucle locale) ; une URL avec identifiants, sans hôte, d'un autre schéma ou illisible est une erreur fatale au démarrage, dont le message ne la répète pas. **L'URL est un secret** (celles de Slack et de Teams en contiennent un) : traitez-la comme tel dans vos manifestes — Secret Kubernetes, pas ConfigMap. Le Broker ne journalise que son schéma et son hôte. |
| Session Broker | `BREAKGLASS_NOTIFY_FORMAT` | Forme des envois : `generic` (défaut), `slack` ou `teams` (ADR-0074, [`notifications.md`](notifications.md)). Teams exige `teams` et un flux Workflows. Sans URL, ou une autre valeur : le Broker refuse de démarrer. |
| Session Broker | `BREAKGLASS_MAX_PENDING_PER_REQUESTER` | Nombre maximal de demandes break-glass qu'**un même demandeur** peut avoir en attente, de 1 à 100 (défaut **3**) ; au-delà, `429`. Il n'existe pas de valeur « illimité » ; un texte, `0`, un négatif ou plus de 100 est une erreur fatale au démarrage. Ne s'applique qu'avec `BREAKGLASS_APPROVAL=required` (sans approbation, rien n'attend). Une place se libère quand une demande est décidée ou échue (ADR-0013). |
| Session Broker | `BREAKGLASS_NOTIFY_SECRET` | Secret qui signe le webhook : 32 octets au moins, utilisé tel quel, sans suppression d'espaces (`openssl rand -hex 32`). Fixé, chaque envoi porte `X-OpenBastion-Timestamp` et `X-OpenBastion-Signature`. Fixé sans `BREAKGLASS_NOTIFY_URL`, ou trop court : erreur fatale au démarrage. Jamais journalisé, jamais répété dans une erreur (ADR-0013). |
| Session Broker | `SESSION_READ_AUDIT_BURST` | Combien de **refus de lecture** d'une session (`GET /sessions/{id}` refusé à un tiers) **d'une même identité** s'écrivent à l'audit d'un coup, de 1 à 1000 (défaut **10**) ; voir « Qui peut lire une session » dans `docs/administration/audit-and-compliance.md` (ADR-0020). Ce n'est **pas** une limite de débit : le refus reste le même, seule son écriture à l'audit est bornée. Il n'existe pas de valeur « illimité » ni « désactivé » ; un texte, `0`, un négatif ou plus de 1000 est une erreur fatale au démarrage. **Par processus** : avec *N* répliques du Broker, *N* fois le budget. |
| Session Broker | `SESSION_READ_AUDIT_RATE_PER_MINUTE` | Combien de refus de lecture s'écrivent ensuite **par minute** pour une même identité, de 1 à 600 (défaut **6**). Mêmes règles que ci-dessus. |
| Session Broker | `SESSION_EXPIRY_SWEEP_SECONDS` | Période du balayage des expirations (ADR-0034), de 1 à 3600 secondes (défaut **30**) : chaque session ou demande break-glass passée son échéance est marquée `expired` en base, une fois quel que soit le nombre de répliques, et `session.expire` est écrit à l'audit (sans acteur). Il n'existe pas de valeur « désactivé » ; un texte, `0`, un négatif ou plus de 3600 est une erreur fatale au démarrage. |
| Session Broker | `SESSION_REEVALUATION_SECONDS` | Intervalle entre deux réévaluations d'une session ouverte (ADR-0223), de 10 à 3600 secondes (défaut **60**). Il n'existe pas de valeur « désactivé » ; hors bornes : erreur fatale au démarrage. Voir [`../deployment/configuration.md`](../deployment/configuration.md#réévaluation-des-sessions-ouvertes-adr-0223). |
| Session Broker | `SESSION_REEVALUATION_GRACE_SECONDS` | Combien de temps une session ordinaire reste ouverte quand personne ne peut dire si elle est encore permise, de 60 à 3600 secondes (défaut **300**). Hors bornes : erreur fatale au démarrage. |
| Password Vault | `ROTATION_SWEEP_SECONDS` | Période du balayage des rotations planifiées (ADR-0040), de 1 à 86 400 secondes (défaut **300**) : chaque compte `scheduled` échu est pris par un seul Vault et tourné sur sa cible (au plus 20 par passage ; un échec attend une heure). Il n'existe pas de valeur « désactivé » ; un texte, `0`, un négatif ou plus de 86 400 est une erreur fatale au démarrage. |
| Password Vault | `ROTATION_WINDOW_UTC` | Fenêtre horaire des rotations planifiées (ADR-0041), `HH:MM-HH:MM` en **UTC**, qui peut passer minuit (`22:30-03:00`). Hors de la fenêtre, aucun compte n'est pris ; un compte échu attend la fenêtre suivante. Absente : à toute heure. Mal formée ou de durée nulle : erreur fatale au démarrage. Une rotation demandée par un administrateur n'est pas tenue par la fenêtre. |
| Password Vault | `ROTATION_ALERT_AFTER_FAILURES` | Après combien d'échecs consécutifs de la rotation planifiée d'un compte le Vault écrit `vault.rotation_overdue` à l'audit, puis de nouveau tous les autant d'échecs (ADR-0041) ; de 1 à 100, défaut **3**. Hors bornes : erreur fatale au démarrage. |

**Plafond et signature (ADR-0013).** Un demandeur ne peut pas avoir plus de `BREAKGLASS_MAX_PENDING_PER_REQUESTER` demandes en attente (3 par défaut). Le plafond est **par demandeur** : celui d'une personne n'ôte rien à une autre. Une demande refusée pour cette raison est un `429`, laisse un événement `session.breakglass_requested` avec `success=false`, ne prévient pas le canal et n'apparaît pas dans la liste. Un demandeur au plafond ne peut plus rien demander tant qu'une de ses demandes n'est pas décidée ou échue (15 minutes par défaut) : c'est le prix de la protection, et c'est pourquoi on ne le règle pas à 1 sans y penser.

Quand `BREAKGLASS_NOTIFY_SECRET` est fixé, le récepteur du webhook peut **vérifier** ce qu'il reçoit. La signature est `HMAC-SHA256(secret, timestamp + "." + corps exact)`, écrite `v1=<hex>` ; il faut la calculer sur les octets reçus, pas sur du JSON ré-encodé :

```python
import hashlib, hmac, time

def verify(secret: bytes, ts: str, sig: str, body: bytes, tolerance: int = 300) -> bool:
    try:
        if abs(time.time() - int(ts)) > tolerance:   # horodatage (X-OpenBastion-Timestamp) hors tolérance
            return False
    except ValueError:
        return False
    want = "v1=" + hmac.new(secret, ts.encode() + b"." + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(want, sig)            # sig = X-OpenBastion-Signature
```

Cela prouve l'origine, l'intégrité et la fraîcheur du message. Cela **ne** protège **pas** contre un rejeu à l'intérieur de la tolérance, ne chiffre rien, et Slack, Teams ou Mattermost ignorent ces en-têtes : avec eux, l'URL reste le seul secret.

Aucun rôle n'en dispose par défaut — pas même un administrateur. Pour l'accorder, créez une politique sur la ressource **`breakglass:account:<id du compte>`**, distincte de `vault:account:…` :

```sh
curl -X POST https://bastion.example.com/api/v1/policies \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "oncall-breakglass-prod-db-01",
    "role": "oncall-sre",
    "resourcePattern": "breakglass:account:<id-de-prod-db-01>",
    "actionPattern": "session:breakglass",
    "effect": "allow"
  }'
```

Évitez les motifs génériques (`breakglass:account:*`) : ils accorderaient l'urgence sur **tous** les comptes.

**Qui approuve.** L'approbation a **sa propre ressource**, `breakglass-approve:account:<id du compte>` — le préfixe diffère exprès de `breakglass:` : la politique des demandeurs ne couvre pas l'approbation, et réciproquement. Accordez-la à un rôle différent (chef d'incident, astreinte N+1) :

```sh
curl -X POST https://bastion.example.com/api/v1/policies \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"name": "incident-lead-approves-prod-db-01", "role": "incident-lead",
       "resourcePattern": "breakglass-approve:account:<id-de-prod-db-01>",
       "actionPattern": "session:approve", "effect": "allow"}'
```

Un `allow` n'accorde le break-glass que s'il le **nomme** (ADR-0191) : son motif de ressource commence par `breakglass:` ou `breakglass-approve:`. Un motif qui couvrirait la demande ou l'approbation sans les nommer (`*`, `b*`, `breakglass*`, `breakglass-*`) est refusé à la création (`400`). Si une telle politique est déjà en base (écrite avant cette règle), elle n'accorde ni la demande ni l'approbation, et continue d'accorder tout le reste. Au démarrage, Authorization nomme chacune d'elles dans son journal (`WARNING policy … grants no break-glass`) : après une mise à jour, cherchez cette ligne et remplacez la politique par une politique `breakglass:…` nommée si l'urgence en dépendait. Un `deny` sur `*` refuse toujours le break-glass. Le moteur compare des rôles et des motifs, pas des personnes : veillez à ce que personne ne détienne les deux rôles sur un même compte — et, de toute façon, **personne n'approuve sa propre demande** (la comparaison porte sur l'identifiant d'utilisateur, pas sur le rôle).

Demande par l'opérateur (justification d'au moins 10 caractères, durée de 1 à `BREAKGLASS_MAX_MINUTES`) :

```sh
curl -X POST https://bastion.example.com/api/v1/sessions \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"targetAccountId": "<id>", "justification": "INC-4821 : base de production saturée, recorder HS", "durationMinutes": 20, "breakGlass": true}'
```

La réponse est `201` avec `"status": "pending_approval"` : **ce n'est pas encore une session**, `connect` répond `409`. L'approbateur n'a pas besoin qu'on lui transmette l'identifiant : il liste ce qu'il peut décider (ADR-0012) et, si `BREAKGLASS_NOTIFY_URL` est fixée, le canal l'a prévenu :

```sh
curl "https://bastion.example.com/api/v1/sessions?status=pending_approval" -H "Authorization: Bearer $APPROVER_TOKEN"
# {"items":[{"id":"…","status":"pending_approval","requestedBy":"…","privilegedAccountId":"…","justification":"…","breakGlass":true,"expiresAt":"…"}],"page":1,"pageSize":20,"totalItems":1}
```

La liste ne montre **que ce que l'appelant peut approuver maintenant** : pas ses propres demandes, pas les comptes que sa politique `breakglass-approve:` ne couvre pas. Elle est **vide**, jamais en erreur, pour qui n'a aucune autorité : un utilisateur ne peut pas s'en servir pour apprendre quels comptes sont sensibles. Les demandes les plus proches de leur échéance viennent d'abord ; au-delà de 100 demandes en attente la réponse porte `"truncated": true`. `status=pending_approval` sert cette liste, `status=breakglass_review` la file des revues (ci-dessous) ; autre chose : `400`. Une dépendance qui ne répond pas donne `503`, jamais une liste partielle : si vous obtenez `503`, ne concluez pas qu'il n'y a rien à décider. L'approbateur relit alors la demande puis décide :

```sh
curl https://bastion.example.com/api/v1/sessions/<id> -H "Authorization: Bearer $APPROVER_TOKEN"   # qui, quel compte, pourquoi, échéance
curl -X POST https://bastion.example.com/api/v1/sessions/<id>/approve -H "Authorization: Bearer $APPROVER_TOKEN"
curl -X POST https://bastion.example.com/api/v1/sessions/<id>/reject  -H "Authorization: Bearer $APPROVER_TOKEN"
```

Après `approve`, la session est `active` et la durée demandée court **à partir de l'approbation**. **Seul le demandeur** peut ouvrir la session (`connect`) : l'approbateur reçoit `403`.

À relire après chaque usage : `session.breakglass_requested` (demande mise en attente, accordée ou refusée), `session.breakglass_approved` / `session.breakglass_rejected` (**qui** a décidé ; un `success=false` est un refus — auto-approbation, politique absente — à relire aussi), `session.breakglass` (la dérogation a **réellement** servi : le recorder n'était pas prêt) et `session.expire` (fin de session à l'échéance). Une session demandée en break-glass alors que le recorder était prêt reste enregistrée normalement et ne laisse pas de `session.breakglass`.

**La notification est une courtoisie, pas un contrôle.** Elle part après coup, en arrière-plan, sans nouvelle tentative (5 s, 16 envois simultanés au plus) : un canal en panne, lent ou hostile ne retarde ni ne bloque aucune demande ni aucune décision, il laisse une ligne dans le journal du Broker (`notification … not delivered`). La liste est le filet. Le message nomme la session, le compte, le demandeur, la durée et l'échéance ; il **ne contient ni la justification ni rien de la cible** — le détail s'obtient en s'authentifiant, par la liste. Au démarrage le Broker dit où il notifie, ou qu'il n'a « no notification channel ». Le message n'est pas signé ; l'URL est le seul secret que le destinataire ait pour croire qu'il vient du Broker.

Ce que la double validation ne fait **pas** : elle ne détecte pas deux comptes tenus par la même personne, ne remplace pas la revue après l'incident (section suivante), n'a qu'un approbateur (pas de quorum), et n'audite pas l'expiration d'une demande non décidée (le statut se lit `expired`).

Le même webhook annonce une ligne de commande SSH à approuver (`command_review.requested`, ADR-0228) : la session, le compte, l'opérateur, l'échéance et `program`, le programme que la règle nomme. Jamais la ligne : elle se lit et se décide dans le User Portal, page « Approbations », ou dans l'Admin UI, onglet « Commandes à approuver » des sessions. Voir [la politique de commande](privileged-accounts.md#politique-de-commande-ssh-adr-0228).

### La revue après l'incident (ADR-0193)

Tout break-glass **accordé** doit une revue : celui qu'un approbateur a approuvé, et celui créé sous `BREAKGLASS_APPROVAL=disabled`. La dette est écrite par l'octroi même, sous le MAC de la ligne (ADR-0116) : personne ne l'efface en base sans rendre la ligne invérifiable. Une demande rejetée ou périmée sans décision ne doit rien. La réponse d'une session porte `breakGlassReview` : `{"owed": true}` tant que la revue est due, puis `reviewedBy`, `reviewedAt` et `outcome`.

**Qui revoit.** Une troisième personne : ni le demandeur ni l'approbateur (comparaison des identifiants), avec sa propre politique, qui doit nommer son préfixe (ADR-0191) :

```sh
curl -X POST https://bastion.example.com/api/v1/policies -H "Authorization: Bearer $ADMIN_TOKEN" \
  -d '{"name": "bg-review-prod-db-01", "role": "security-reviewer",
       "resourcePattern": "breakglass-review:account:<id-de-prod-db-01>",
       "actionPattern": "session:review", "effect": "allow"}'
```

Ni `breakglass:*` ni `breakglass-approve:*` ne l'accordent, et un `allow` sur `*` non plus.

**Quand.** Une fois la session terminée ou expirée ; avant : `409`. La file du relecteur ne montre que ce qu'il peut revoir, la fin la plus ancienne d'abord, et chaque session servie est un événement `session.listed` :

```sh
curl "https://bastion.example.com/api/v1/sessions?status=breakglass_review" -H "Authorization: Bearer $REVIEWER_TOKEN"
curl -X POST https://bastion.example.com/api/v1/sessions/<id>/review -H "Authorization: Bearer $REVIEWER_TOKEN" \
  -d '{"outcome": "justified", "note": "panne du recorder confirmée ; commandes conformes à INC-4521"}'
```

`outcome` vaut `justified` ou `unjustified` ; `note` fait de 1 à 256 octets, sans saut de ligne. `session.breakglass_reviewed` (conclusion et note) est écrit **avant** que la revue soit enregistrée ; une seule revue par session (`409` ensuite). Relisez l'enregistrement de la session avant de conclure : la revue est une déclaration, l'audit dit qui l'a faite, pas avec quel soin.

**Une revue en retard se voit (incrément 2).** `BREAKGLASS_REVIEW_DUE_HOURS` après la fin d'un break-glass (72 heures par défaut), s'il n'a toujours pas de revue, le balayage du Broker (`SESSION_EXPIRY_SWEEP_SECONDS`) écrit `session.breakglass_review_overdue` à l'audit : action du système, sans acteur, avec `requested_by`, `approved_by` (absent si le break-glass a été accordé sans approbation) et `due_hours`. Il le fait **une fois par session**, quel que soit le nombre de répliques. **Ensuite seulement**, il prévient le webhook des approbateurs (`BREAKGLASS_NOTIFY_URL`) sous l'événement `breakglass.review_overdue`, dont le texte nomme la session, le demandeur, le compte et l'approbateur. Si l'audit est indisponible, l'alerte attend le balayage suivant et personne n'est prévenu avant qu'elle soit écrite. Une alerte ne se répète pas : la file reste la liste à jour. Une revue en retard ne bloque aucune demande de break-glass, et la revue reste possible après l'alerte.

**Dans l'Admin UI (incrément 3).** Sessions, onglet `Revues d'urgence` (adresse `/sessions/reviews`) : la file `GET /sessions?status=breakglass_review`, avec le demandeur, l'approbateur (« personne » pour un break-glass accordé sans approbation), le compte, la justification, le ticket et la fin prévue. L'onglet n'existe que pour qui détient une politique `breakglass-review:` (capacité `sessions.reviewBreakGlass`, ADR-0131) ; à l'adresse directe, qui n'en a pas reçoit le même `403` que pour une page. `Revoir` ouvre le formulaire : une conclusion à choisir (aucune n'est présélectionnée) et une note d'une ligne, 256 octets au plus, contrôlées avant l'envoi comme le Broker les contrôle. Le corps envoyé ne porte que `outcome` et `note`. Un `409` (revue faite entre-temps, session plus revoyable) ferme le formulaire, le dit et relit la file ; un `403` reste affiché dans le formulaire. Une ligne qui serait la sienne (demandeur ou approbateur) ne propose pas `Revoir`, même si le Broker ne la liste jamais. L'écran montre ce que le Broker dit ; il ne décide rien.
