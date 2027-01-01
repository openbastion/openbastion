# Surveiller qui entre sur un hôte

OpenBastion enregistre ce qui passe par lui. Le **Security Agent**, installé sur un hôte Linux, dit aussi ce qui s'y passe **sans lui** : les connexions SSH et les commandes `sudo` (ADR-0251). Il ne fait que lire : il n'exécute rien, ne bloque rien, et n'ouvre aucun port.

**Aujourd'hui** : hôtes Linux avec systemd, et tout par l'API. Le rapprochement avec les sessions, l'alerte « hors du bastion », les écrans, le chart Helm, Docker Compose et le paquet viendront ensuite.

**À savoir avant de l'installer**

- **Qui est root sur l'hôte peut mentir ou arrêter l'agent.** L'arrêt se voit en 5 minutes ; le mensonge, non. Une absence d'événement ne prouve rien.
- **Ce sont des données personnelles** : qui s'est connecté, d'où, à quelle heure. Informer les personnes concernées, et consulter qui doit l'être, vous revient. Elles sont effacées après 30 jours ([réglable](../deployment/configuration.md#host-telemetry-et-le-security-agent-adr-0251)).

Il faut d'abord [Host Telemetry](../deployment/configuration.md#host-telemetry-et-le-security-agent-adr-0251), et une sortie de l'hôte vers son adresse et son port.

## 1. Donner les droits

Aucun rôle ne les a d'office. Créez une politique `allow` par besoin, et donnez-les à des personnes différentes si vous le pouvez :

| Action | Ressource | Permet |
|---|---|---|
| `host:agent:read` | `host-agent:*` | Voir les hôtes et leur état |
| `host:agent:manage` | `host-agent:*` ou `host-agent:web-1` | Déclarer un hôte, donner un jeton, révoquer |
| `host:telemetry:read` | `host-telemetry:*` ou `host-telemetry:web-1` | Lire ce que les agents ont vu. **Chaque lecture est auditée** |

## 2. Déclarer l'hôte

```sh
BASTION=https://bastion.example.com/api/v1   # et TOKEN, votre jeton
( umask 077; curl -sS -X POST "$BASTION/hosts" -H "Authorization: Bearer $TOKEN" \
  -d '{"name":"web-1","addresses":["web-1.example.com","10.0.4.12"]}' > enrolement.json )
```

- `name` : 1 à 63 lettres minuscules, chiffres ou tirets.
- `addresses` : l'hôte tel que vos comptes le nomment, sans port. Elles serviront à le relier à ses sessions.
- `site` : seulement si ses comptes ont un [site isolé](remote-sites.md).

`enrolement.json` contient un jeton : il sert **une fois**, pendant **10 minutes**. Trop tard ? `POST /hosts/web-1/enrollment` en donne un autre.

## 3. Installer l'agent sur l'hôte

Il n'y a pas encore de paquet. Depuis le dépôt :

```sh
cp -r agent/openbastion-security-agent/packaging/linux security-agent
CGO_ENABLED=0 go build -o security-agent/ ./agent/openbastion-security-agent/cmd/openbastion-security-agent
```

Copiez `security-agent/` et `enrolement.json` sur l'hôte, puis :

```sh
sudo security-agent/install.sh
sudo -u openbastion-security-agent openbastion-security-agent enroll < enrolement.json
rm enrolement.json
sudo systemctl start openbastion-security-agent
```

La clé de l'agent est créée sur l'hôte et n'en sort pas. Il a un compte à lui, sans aucune capacité ; son groupe, `systemd-journal`, lui donne le journal de tout l'hôte.

`GET /hosts` montre alors `reporting`. **Ne copiez jamais `/etc/openbastion-security-agent`** : clonez une machine, et les deux agents se contredisent (`host.agent_conflict`).

Relancer `install.sh` met à jour et garde l'enrôlement. `--uninstall` retire l'agent et garde sa clé ; `--purge` efface tout.

## 4. Lire

```sh
curl -sS "$BASTION/host-events?host=web-1&kind=ssh.login" -H "Authorization: Bearer $TOKEN"
```

Filtres : `from`, `to` (24 heures par défaut), `host`, `kind`, `account`, `address`, `limit`, `cursor`.

| `kind` | Ce que cela dit |
|---|---|
| `ssh.login` | Une connexion réussie : compte, méthode, adresse, empreinte de la clé. `claimedSession` est le numéro que porte un certificat éphémère ; **rien ne le vérifie encore** |
| `ssh.login_failed` | Les échecs d'une minute, pour un compte et une adresse, avec leur nombre. Sans `account`, ce nom n'existe pas sur l'hôte : il n'est pas envoyé, parce que c'est parfois un mot de passe |
| `sudo.command` | Qui, avec les droits de qui, quel programme, accepté ou refusé. **Jamais les arguments** |
| `collection.started` | L'agent démarre |
| `collection.lost` | Une période n'a pas été lue ; `reason` dit pourquoi (ci-dessous) |
| `collection.unverified` | Des lignes se disent de `sshd` ou de `sudo`, et rien ne le prouve. Un utilisateur qui en fabrique laisse cette trace |
| `collection.unparsed` | Des lignes de `sshd` ou de `sudo` que l'agent ne comprend pas |

| `reason` | Cause |
|---|---|
| `journal_erased` | Le journal de l'hôte a effacé des entrées avant qu'elles soient lues : il est trop petit, ou quelqu'un l'a rempli |
| `journal_rate_limit` | journald a lui-même écarté des lignes, trop nombreuses ; `count` dit combien |
| `position_lost` | L'agent ne sait plus où il en était |
| `centre_went_back` | La base de Host Telemetry a été remise à un état antérieur |

## 5. Retirer un hôte

```sh
curl -sS -X POST "$BASTION/hosts/web-1/revocation" -H "Authorization: Bearer $TOKEN"
```

L'agent est refusé à son prochain envoi. **Ce qu'il a déjà dit reste jusqu'à son terme** : révoquer n'efface aucune trace. Puis, sur l'hôte, `install.sh --purge`.

## Ce que l'audit écrit

| Action | Quand |
|---|---|
| `host.declared`, `host.token_issued`, `host.enrolled`, `host.revoked` | **Avant** l'effet ; sans audit, rien n'est fait |
| `host.telemetry_read` | **Avant** la réponse : qui a lu, et avec quels filtres |
| `host.agent_silent`, `host.agent_back`, `host.agent_conflict`, `host.collection_lost` | Ce sont des [alertes](notifications.md#alertes-audit-service) |

Les événements eux-mêmes ne sont pas dans la chaîne d'audit : ils ne prouvent rien.

## Quand ça ne marche pas

Voir [Dépannage](../deployment/troubleshooting.md#hôtes-surveillés-adr-0251).
