# Surveiller qui entre sur un hôte

OpenBastion enregistre ce qui passe par lui. Le **Security Agent**, installé sur un hôte Linux, dit aussi ce qui s'y passe **sans lui** : les connexions SSH, les commandes `sudo`, et ce qui change dans les comptes, les clés SSH autorisées et les fichiers qui décident des accès (ADR-0251). Il ne fait que lire : il n'exécute rien, ne bloque rien, et n'ouvre aucun port.

**Aujourd'hui** : hôtes Linux avec systemd, en amd64 et arm64.

Tout se fait dans l'Admin UI, **Infrastructure › Hôtes surveillés** et **Activité des hôtes**, ou par l'API, comme ci-dessous.

**À savoir avant de l'installer**

- **Qui est root sur l'hôte peut mentir ou arrêter l'agent.** L'arrêt se voit en 5 minutes ; le mensonge, non. Une absence d'événement ne prouve rien.
- **Ce sont des données personnelles** : qui s'est connecté, d'où, à quelle heure. Informer les personnes concernées, et consulter qui doit l'être, vous revient. Elles sont effacées après 30 jours ([réglable](../deployment/configuration.md#host-telemetry-et-le-security-agent-adr-0251)).

Il faut d'abord Host Telemetry, [sur Kubernetes](../deployment/kubernetes.md#12-hôtes-surveillés), [avec Docker Compose](../../deploy/docker-compose/README.md#monitored-hosts-adr-0251) ou [à la main](../deployment/configuration.md#host-telemetry-et-le-security-agent-adr-0251), et une sortie de l'hôte vers son adresse et son port.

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
- `addresses` : l'hôte tel que vos comptes le nomment, sans port. **C'est ce qui relie une connexion à sa session** : un nom oublié, et la session de ce compte passera pour une connexion hors du bastion.
- `site` : seulement si ses comptes ont un [site isolé](remote-sites.md).

Un administrateur déclare 10 hôtes d'un coup, puis un toutes les 10 secondes ([réglable](../deployment/configuration.md) : `VAULT_ACCOUNT_ACTION_BURST`).

Par l'écran, collez à l'étape 3 le texte qu'il montre, au lieu de ce fichier.

`enrolement.json` contient un jeton : il sert **une fois**, pendant **10 minutes**. Trop tard ? `POST /hosts/web-1/enrollment` en donne un autre.

## 3. Installer l'agent sur l'hôte

Rien n'est encore publié : `make agent-packages` construit les archives et leurs empreintes dans `dist/agent`. Copiez celle de l'hôte, `SHA256SUMS` et `enrolement.json` sur l'hôte, puis :

```sh
grep openbastion-security-agent_linux_amd64 SHA256SUMS | sha256sum -c -
tar xzf openbastion-security-agent_linux_amd64.tar.gz && cd openbastion-security-agent_linux_amd64
sudo ./install.sh
sudo -u openbastion-security-agent openbastion-security-agent enroll < ../enrolement.json
rm ../enrolement.json
sudo systemctl start openbastion-security-agent
```

La clé de l'agent est créée sur l'hôte et n'en sort pas. Il a un compte à lui, sans aucune capacité ; son groupe, `systemd-journal`, lui donne le journal de tout l'hôte.

`GET /hosts` montre alors `reporting`. **Ne copiez jamais `/etc/openbastion-security-agent`** : clonez une machine, et les deux agents se contredisent (`host.agent_conflict`).

### Surveiller aussi les clés SSH autorisées

Ajouter une ligne à `authorized_keys` est le moyen le plus simple de contourner un bastion. L'agent ne peut pas lire ces fichiers. Un assistant séparé le peut, **éteint par défaut** :

```sh
sudo ./install.sh --watch-keys
```

**Ce que vous acceptez** : toutes les minutes, un programme lit les fichiers de clés de chaque compte avec le droit de lire tout l'hôte. Il n'a pas de réseau, ne prend aucune entrée, et n'écrit que l'empreinte des clés. `--no-watch-keys` l'arrête et le retire.

### Mettre à jour, retirer

Relancer `install.sh` met à jour, garde l'enrôlement, et garde l'assistant s'il était là. **Mettez à jour Host Telemetry avant les agents.** `--uninstall` retire l'agent et garde sa clé ; `--purge` efface tout.

## 4. Lire

```sh
curl -sS "$BASTION/host-events?host=web-1&kind=ssh.login" -H "Authorization: Bearer $TOKEN"
```

Filtres : `from`, `to` (24 heures par défaut), `host`, `kind`, `account`, `address`, `origin`, `limit`, `cursor`. À l'écran, les événements ne se relisent pas seuls : chaque lecture est écrite à l'audit, à votre nom.

### Qui n'est pas passé par OpenBastion ?

`origin` répond pour chaque connexion SSH réussie :

| `origin` | À l'écran | Ce que cela dit |
|---|---|---|
| `session` | Session | Un certificat éphémère porte ce numéro, et OpenBastion le confirme : même hôte, même compte, session ouverte à cette heure |
| `bastion` | Par OpenBastion | Pas de numéro, mais l'adresse est l'une de celles d'OpenBastion. **Une autre machine qui partage cette adresse passe pour lui** |
| `outside` | Hors d'OpenBastion | Tout le reste. Un numéro non reconnu y est aussi, avec la raison dans `claimRefused` |
| `pending` | En attente | Un numéro qu'OpenBastion n'a pas encore pu vérifier. L'état se règle seul |

**Indiquez d'abord d'où OpenBastion se connecte**, dans [`HOST_TELEMETRY_BASTION_ADDRESSES`](../deployment/configuration.md#host-telemetry-et-le-security-agent-adr-0251). Sans cela, une session à mot de passe ou à clé stockée est dite hors du bastion, à tort. Un compte à [certificat éphémère](privileged-accounts.md) n'en a pas besoin : c'est le lien le plus sûr.

Une connexion `outside` déclenche l'alerte `host.login_outside_bastion` : aussitôt, puis au plus toutes les 10 minutes par hôte, avec le nombre. Vous êtes prévenu après coup : seul le pare-feu de la cible l'empêche.

| `claimRefused` | Cause honnête possible |
|---|---|
| `unknown_session` | Aucune : quelqu'un a mis ce numéro dans un certificat, ou votre hôte sert deux installations |
| `not_open` | L'horloge de l'hôte a plus de 2 minutes d'écart |
| `account_gone` | Le compte a été supprimé depuis |
| `other_host` | Une adresse manque à l'hôte, ou son site n'est pas celui du compte |
| `other_account` | Aucune |

### Ce que dit chaque événement


| `kind` | Ce que cela dit |
|---|---|
| `ssh.login` | Une connexion réussie : compte, méthode, adresse, empreinte de la clé. `origin` dit d'où elle vient, ci-dessus |
| `ssh.login_failed` | Les échecs d'une minute, pour un compte et une adresse, avec leur nombre. Sans `account`, ce nom n'existe pas sur l'hôte : il n'est pas envoyé, parce que c'est parfois un mot de passe |
| `sudo.command` | Qui, avec les droits de qui, quel programme, accepté ou refusé. **Jamais les arguments** |
| `account.added`, `account.changed`, `account.removed` | Un compte local créé, renuméroté ou supprimé. `uid` est son numéro : **0 a tous les droits de root**, quel que soit son nom |
| `group.joined`, `group.left` | Un compte entre dans le groupe `target`, ou en sort. Surveillez `sudo`, `wheel`, `docker` |
| `ssh_key.added`, `ssh_key.removed` | Une clé ouvre désormais ce compte, ou ne l'ouvre plus. Avec `--watch-keys` seulement |
| `file.changed` | Un fichier qui décide des accès est créé, modifié ou retiré : propriétaire, droits, taille, dates, et une empreinte si l'agent peut le lire. **Jamais son contenu.** `at` est l'heure donnée par le système ; `modifiedAt` peut avoir été choisie |
| `watch.started`, `watch.stopped` | L'agent commence, ou cesse, de voir cette famille (`accounts`, `files`, `keys`). Avec `account` : un fichier de clés de ce seul compte ne se lit pas, et l'une de ses clés peut manquer |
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

**Fichiers surveillés** : `/etc/passwd`, `/etc/group`, `/etc/ssh/sshd_config`, `/etc/sudoers`, et les dossiers `/etc/ssh/sshd_config.d` et `/etc/sudoers.d`. La liste est dans le programme : le centre ne peut pas en demander un autre.

**Ce qui était là au premier regard n'est pas dit** : seuls les changements le sont. Comparez une fois les comptes, `sudoers` et les clés à ce que vous attendez, le jour de l'installation. Un changement fait pendant un arrêt de l'agent est dit à son retour.

Ces changements n'alertent pas : ils se lisent, avec le filtre `kind`.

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
| `host.login_outside_bastion`, `host.agent_silent`, `host.agent_back`, `host.agent_conflict`, `host.collection_lost` | Ce sont des [alertes](notifications.md#alertes-audit-service) |

Les événements eux-mêmes ne sont pas dans la chaîne d'audit : ils ne prouvent rien.

## Quand ça ne marche pas

Voir [Dépannage](../deployment/troubleshooting.md#hôtes-surveillés-adr-0251).
