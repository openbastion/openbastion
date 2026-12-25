# Prise en main d'une session (ADR-0206)

Un administrateur saisit dans la session RDP ou VNC d'un autre, 15 minutes au plus, avec l'accord du titulaire. Deux modes : **partagé** (les deux saisissent) et **exclusif** (les saisies du titulaire sont suspendues). **Désactivée par défaut.**

**Activez-la** pour assister un opérateur sans perdre son écran. **Laissez-la éteinte** si terminer la session et ouvrir la vôtre suffit : sur la cible, rien ne distingue l'administrateur du titulaire, les deux agissent sous le même compte. Seule la trace d'OpenBastion dit qui a tapé quoi.

## Activer sur Docker Compose

Il faut les profils `recording` et `rdp-vnc` : sans enregistrement, pas de prise en main.

1. **Les secrets**, si l'installation date d'avant cette fonction (sans effet sinon ; rien n'est remplacé) :

   ```sh
   deploy/docker-compose/init-redis.sh
   ```

2. **Les réglages**, dans `deploy/docker-compose/.env` :

   ```sh
   SESSION_TAKEOVER_ENABLED=true
   WEB_TAKEOVER_ATTACH_STORE=redis
   MFA_REQUIRED_ROLES=takeover-admin
   MFA_SECRET_KEY_HEX=<openssl rand -hex 32>
   ```

   Les deux dernières lignes sont le [second facteur](second-factor.md) ; ne les ajoutez pas s'il est déjà réglé, mais vérifiez que le rôle des administrateurs concernés y figure. Sans second facteur enrôlé, toute demande est refusée. Sauvegardez `MFA_SECRET_KEY_HEX` comme les autres clés.

3. **Reconstruire et redémarrer** : les boutons sont inclus dans l'image à sa construction.

   ```sh
   docker compose -f deploy/docker-compose/docker-compose.yml \
     --profile recording --profile rdp-vnc up -d --build --wait
   ```

Le journal du Session Broker dit alors `ADR-0206 takeover service ENABLED`, celui du proxy RDP/VNC `session takeover proxy channel ENABLED`.

Hors Compose, ce sont quatre réglages, à poser ensemble :

| Où | Réglage |
|---|---|
| Session Broker | `SESSION_TAKEOVER_ENABLED=true` |
| Proxy RDP/VNC | `RDPVNC_TAKEOVER_ENABLED=true` |
| API Gateway | `WEB_TAKEOVER_ATTACH_STORE=redis` et `TAKEOVER_ATTACH_REDIS_*`, avec une identité, un mot de passe, un espace de clés et une clé AES que ni le terminal SSH ni l'observation n'utilisent : sinon la Gateway refuse de démarrer |
| Construction de l'Admin UI et du User Portal | `VITE_SESSION_TAKEOVER_ENABLED=true` |

## Autoriser

Rien n'est encore permis. Il faut **les deux** :

1. **Le droit**, par compte. C'est un droit à part : observer une session ne le donne pas.

   ```sh
   curl -X POST http://127.0.0.1:8080/policies \
     -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
     -d '{"name": "takeover-win-prod", "role": "takeover-admin",
          "resourcePattern": "session-takeover:account:acc_win1",
          "actionPattern": "session:takeover", "effect": "allow"}'
   ```

   La prise en main suppose un second facteur : cette création en demande un aussi. La réponse est `428` ; renvoyez la même politique avec `proof` ([`access-policies.md`](access-policies.md), ADR-0232).

2. **La politique du compte**, réglée par l'API seulement :

   ```sh
   curl -X PUT http://127.0.0.1:8080/vault/accounts/acc_win1/shadow-policy \
     -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
     -d '{"enabled": true, "consentRequired": true,
          "defaultDurationMinutes": 30, "takeoverMaxMinutes": 10}'
   ```

   - `enabled` ouvre aussi l'**observation** de ce compte, à qui en a le droit : la politique est commune.
   - `consentRequired: false` remplace l'accord du titulaire par une simple notification. Gardez `true`, sauf nécessité.
   - `takeoverMaxMinutes`, de 1 à 15, ne concerne que la prise en main.

## Utiliser

1. L'administrateur ouvre la session active dans l'Admin UI (`Sessions`), puis `Demander une prise en main` : mode, durée, justification, référence de ticket, second facteur.
2. Le titulaire voit la demande au-dessus de son écran, **dans le User Portal**, et accepte ou refuse.
3. L'administrateur choisit `Se connecter à la session`. Le titulaire garde une bannière qu'il ne peut pas masquer.
4. L'un ou l'autre rend le contrôle. Il revient aussi seul au titulaire à l'échéance, ou si l'administrateur perd sa connexion.

On ne prend pas en main sa propre session. L'administrateur n'a ni presse-papiers, ni saisie de secret, ni redimensionnement.

## Surveiller

Dans le journal d'audit :

| Événement | Ce qu'il dit |
|---|---|
| `session.takeover_requested`, `session.takeover_decided` | Qui demande, qui accepte ou refuse. Une seule réponse compte, une seule est écrite |
| `session.takeover_notification_acknowledged` | Le titulaire a été prévenu, sans que son accord soit demandé |
| `session.takeover_started`, `session.takeover_ended` | Début, puis fin et sa cause. `proxy_confirmed: false` : le proxy n'a pas confirmé la fin. La fin arrive au journal 2 secondes au plus après elle, ou quand l'Audit répond de nouveau (jusqu'à 5 minutes après). Deux lignes au même `outbox_event_id` sont un seul événement ; la réponse du titulaire suit la même règle |
| `session.takeover_refused`, `session.takeover_start_failed` | Une demande sans droit ; une ouverture qui a échoué |
| `session.takeover_input_refused` | Une saisie que le mode ou le canal interdit |

Quand l'Audit ne répond pas, le titulaire peut répondre, mais rien ne s'ouvre : l'ouverture rend `503`
tant que sa réponse n'est pas au journal. Réessayez quand l'Audit est revenu.

La relecture vidéo dit [qui a saisi](session-recording.md#qui-a-saisi-adr-0206), et l'exporte en CSV.

## Désactiver

Retirez les deux premiers réglages du `.env`, puis reconstruisez comme à l'étape 3. **Une prise en main en cours est coupée**, car le proxy redémarre ; les sessions ouvertes le sont aussi. Pour l'interdire sur un compte sans redémarrer, mettez `enabled` à `false` dans sa politique : ni prise en main ni observation n'y sont plus ouvertes. L'historique reste.

## Quand elle ne s'ouvre pas

| Ce que vous voyez | Cause probable |
|---|---|
| Pas de bouton dans l'Admin UI | Image construite sans le réglage (`--build`), session SSH ou inactive, ou session à vous |
| `403 forbidden` | Le rôle n'a pas `session:takeover` sur ce compte |
| `403 takeover is disabled` | `enabled` est faux dans la politique du compte |
| `403 an eligible second factor is required` | L'administrateur n'a pas enrôlé de second facteur |
| `403 the second factor was refused` | Code faux, déjà utilisé, ou demande commencée il y a plus de 2 minutes |
| `503` dès la demande | `SESSION_TAKEOVER_ENABLED` manque au Broker, ou un service ne répond pas : son journal dit lequel |
| `503` à la connexion, après l'accord | `WEB_TAKEOVER_ATTACH_STORE` ou `RDPVNC_TAKEOVER_ENABLED` manque |
| La Gateway ne démarre plus : `takeover Redis configuration is incomplete or invalid` | `init-redis.sh` n'a pas été lancé |
| Rien ne s'affiche chez le titulaire | Il n'a pas la session ouverte dans le User Portal |

## Limites

- RDP et VNC seulement.
- Perdre l'Audit ou l'enregistrement pendant une prise en main termine **toute la session**.
- Si le proxy tombe, la prise en main reste affichée active jusqu'à son échéance, plus 30 secondes, alors que personne ne la tient.
- Abaisser `takeoverMaxMinutes` n'écourte pas une prise en main déjà ouverte.
- Le Redis de Compose est unique : s'il redémarre, un ticket non utilisé est perdu et l'administrateur refait sa demande. En haute disponibilité, il faut un Redis partagé par toutes les Gateways, avec le même TLS et les mêmes identités.
