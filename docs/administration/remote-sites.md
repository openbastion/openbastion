# Sites isolés : installer un agent

Un site isolé est un réseau qu'OpenBastion ne peut pas joindre. Un agent installé dans ce site appelle OpenBastion et ouvre les connexions vers ses cibles : **aucun port entrant à ouvrir dans le site** (ADR-0250).

**Tous les protocoles passent par un agent** : SSH, RDP, VNC, bases de données et Kubernetes, ainsi que les rotations de mots de passe et les comptes de base créés pour une session. Tout se fait dans l'Admin UI, **Infrastructure › Sites isolés**, ou par l'API.

Avant de commencer, il faut [Agent Control](../deployment/configuration.md#agent-control-et-lagent-adr-0250), et une sortie du site vers son adresse et son port.

## 1. Donner le droit

Créez une politique `allow` sur la ressource `agent-site:*` (ou `agent-site:paris`), pour le rôle qui gérera les sites. Deux actions existent :

| Action | Permet |
|---|---|
| `agent:site:read` | Lire tous les sites. Demande `agent-site:*`. |
| `agent:site:manage` | Déclarer un site et ses agents, donner un jeton, révoquer |

## 2. Déclarer le site et l'agent

Dans l'écran : **Déclarer un site**, puis **Ajouter un agent**. Le texte d'enrôlement s'affiche **une seule fois** ; copiez-le, l'agent le demandera. Par l'API :

```sh
BASTION=https://bastion.example.com/api/v1   # et TOKEN, votre jeton
curl -sS -X POST "$BASTION/sites" -H "Authorization: Bearer $TOKEN" \
  -d '{"name":"paris","description":"Salle des machines"}'
( umask 077; curl -sS -X POST "$BASTION/sites/paris/agents" -H "Authorization: Bearer $TOKEN" \
  -d '{"name":"agent-1"}' > enrolement.json )
```

Un nom a 1 à 63 lettres minuscules, chiffres ou tirets. Le site ne se renomme pas.

`enrolement.json` contient un jeton : il sert **une fois**, pendant **10 minutes**. Trop tard ? `POST /sites/paris/agents/agent-1/enrollment` en donne un autre, et annule le premier.

## 3. Installer l'agent

Sous Linux, Windows ou macOS, en amd64 ou arm64. L'agent n'ouvre aucun port et tourne sous un compte à lui, sans privilège.

**1. Prenez l'archive.** Rien n'est encore publié : construisez les six archives et leurs empreintes avec `make agent-packages`, qui les met dans `dist/agent/`. Comparez avec `SHA256SUMS` sur l'hôte. Une archive construite par la CI du dépôt sur `main` se vérifie aussi avec `gh attestation verify <archive> --repo openbastion/openbastion`.

**2. Installez, enrôlez, permettez, démarrez**, en administrateur :

| | Linux (systemd) | Windows | macOS |
|---|---|---|---|
| Installer | `tar xzf openbastion-agent_linux_amd64.tar.gz`, puis `sudo ./install.sh` | Extraire le `.zip`, puis `powershell -ExecutionPolicy Bypass -File .\install.ps1` | `tar xzf openbastion-agent_macos_arm64.tar.gz`, puis `sudo ./install.sh` |
| Enrôler, puis coller le texte de l'écran | `sudo -u openbastion-agent openbastion-agent enroll` | `& "$env:ProgramFiles\OpenBastion Agent\openbastion-agent.exe" enroll` | `sudo -u _openbastion-agent /usr/local/bin/openbastion-agent enroll` |
| Permettre | `sudoedit /etc/openbastion-agent/allowed-targets` | `notepad "$env:ProgramData\OpenBastion Agent\allowed-targets"` | `sudo nano /etc/openbastion-agent/allowed-targets` |
| Démarrer | `sudo systemctl start openbastion-agent` | `Start-Service openbastion-agent` | `sudo launchctl bootstrap system /Library/LaunchDaemons/it.openbastion.agent.plist` |
| Journal | `journalctl -u openbastion-agent` | `…\ProgramData\OpenBastion Agent\log\agent.log` | `/var/log/openbastion-agent/agent.log` |
| Compte | `openbastion-agent` | `NT SERVICE\openbastion-agent` | `_openbastion-agent` |

Il redémarre ensuite avec l'hôte. Avec le fichier de l'API au lieu du texte : `enroll --file enrolement.json`, puis effacez-le. La clé est créée sur place et ne sort pas de l'hôte.

**Windows et macOS peuvent vous avertir** : le programme n'est ni signé pour Windows ni notarisé par Apple. Vérifiez son empreinte avant d'accepter.

**3. Écrivez ce qu'il a le droit de joindre**, dans `allowed-targets`. Vide, il refuse tout.

```text
10.20.0.0/16:22
10.30.4.12:22,2222
10.40.0.5:3389         # un poste Windows
10.40.0.2:88           # son contrôleur de domaine, pour Kerberos
10.50.0.0/24:5432,6443 # bases PostgreSQL et API Kubernetes
```

Un réseau par ligne, avec ses ports. OpenBastion ne peut ni lire ni changer cette liste. Elle est relue à chaque connexion ; une ligne illisible fait tout refuser.

**4. Vérifiez** : l'écran, ou `GET /sites`, montre l'agent connecté, et combien de liaisons attendent sur chaque instance d'Agent Control. Juste après l'enrôlement, il peut être refusé quelques secondes : il réessaie seul.

Pour qu'une panne d'hôte ne coupe pas le site, installez un second agent, avec son propre nom et son propre jeton. Huit agents au plus par site. **Ne copiez jamais le dossier d'un agent** : deux agents avec la même clé se remplacent l'un l'autre, et l'audit le dit (`agent.replaced`).

**Mettre à jour** : relancez l'installation de la nouvelle archive. L'agent reste enrôlé, et **redémarre tout de suite : ses sessions se coupent**. Avec deux agents, l'autre prend les suivantes. **Retirer** : `install.sh --uninstall` ou `install.ps1 -Uninstall` garde la clé et la liste ; `--purge` ou `-Purge` efface tout. Révoquez ensuite l'agent (§5).

**Réglages** : `TARGET_ALLOWED_CIDRS` et `TARGET_DENIED_CIDRS`, si le site en a besoin, dans `/etc/openbastion-agent/environment` sous Linux, `EnvironmentVariables` du `.plist` sous macOS, et la valeur `Environment` du service dans le registre sous Windows. Une mise à jour remplace le `.plist`.

### Dans un conteneur

L'image d'OpenBastion contient l'agent. Enrôlez-le dans un volume, puis lancez-le :

```sh
docker run --rm -i -v ob-agent:/var/lib/openbastion/agent IMAGE /usr/local/bin/openbastion-agent --dir /var/lib/openbastion/agent enroll < enrolement.json
docker run -d --name ob-agent --restart unless-stopped --read-only --cap-drop ALL --security-opt no-new-privileges \
  -v ob-agent:/var/lib/openbastion/agent -v "$PWD/allowed-targets":/var/lib/openbastion/agent/allowed-targets:ro \
  IMAGE /usr/local/bin/openbastion-agent --dir /var/lib/openbastion/agent run
```

## 4. Créer un compte du site

Comme tout compte, en choisissant le site dans le formulaire (`"site": "paris"` par l'API). L'adresse est celle vue **depuis le site** ; l'agent y résout le nom.

- Relevez la clé d'hôte ou l'empreinte du certificat **depuis le site**, sans passer par l'agent.
- Pour un compte RDP Kerberos, les contrôleurs de domaine sont aussi joints par le site : permettez leur port 88.
- Pour une rotation, le compte de réconciliation doit être du **même site** et de la même adresse.
- Le site d'un compte ne change pas. Pour en changer, créez un autre compte.
- Deux sites peuvent avoir la même adresse : ce sont deux cibles.
- Pas de redirection de port SSH vers un site, et une cible déclarée dans Kubernetes n'a pas de site.

L'opérateur ne voit aucune différence. Une session d'un site ne passe **jamais** par un autre chemin.

## 5. Révoquer un agent

Bouton **Révoquer** de l'agent, ou par l'API :

```sh
curl -sS -X POST "$BASTION/sites/paris/agents/agent-1/revocation" -H "Authorization: Bearer $TOKEN"
```

Ses sessions se coupent, et sa clé n'ouvre plus rien. C'est immédiat sur l'instance qui répond, et prend 5 secondes au plus sur les autres. Son nom peut resservir, sa clé jamais. **Révoquez dès qu'un hôte d'agent est perdu ou suspect.**

Une révocation ne passe pas sans l'Audit Service. S'il est arrêté, fermez le port d'Agent Control à l'adresse du site.

## Ce que l'audit écrit

| Action | Quand |
|---|---|
| `agent.site_created`, `agent.declared`, `agent.token_issued`, `agent.enrolled`, `agent.revoked` | **Avant** l'effet ; sans audit, rien n'est fait |
| `agent.tunnel_requested` | **Avant** de demander la connexion à l'agent : session, personne, compte, adresse, agent. Hors session, `purpose` dit pourquoi : `rotation` ou `database_account` |
| `agent.tunnel_failed`, `agent.tunnel_closed`, `agent.site_unreachable` | Après. `said_by: agent` marque ce que l'agent affirme et que rien ne prouve ; les octets sont comptés par Agent Control |
| `agent.site_down`, `agent.site_up` | Aucun agent du site depuis deux minutes, puis son retour. **Ces deux-là sont poussées** vers le [canal d'alerte](notifications.md#alertes-audit-service). |
| `agent.connected`, `agent.lost`, `agent.replaced` | L'agent apparaît, disparaît, ou un autre processus prend sa clé |

## Quand ça ne marche pas

Voir [Dépannage](../deployment/troubleshooting.md#sites-isolés-et-agents-adr-0250).
