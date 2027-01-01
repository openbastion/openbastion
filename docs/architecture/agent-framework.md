# Agents installés dans les sites isolés

**Décision** : [ADR-0250](../adr/0250-un-agent-installe-dans-un-site-isole-ouvre-les-connexions-vers-ses-cibles.md) · **Livré** : les quatre incréments · **Mode d'emploi** : [`../administration/remote-sites.md`](../administration/remote-sites.md) · **Menaces** : [`../security/threat-model-agents.md`](../security/threat-model-agents.md)

Un agent relaie des connexions depuis un réseau qu'OpenBastion ne joint pas. Il n'ouvre aucun port, n'exécute aucune commande, et ne reçoit ni secret ni contenu : le proxy central reste le seul à parler le protocole de la cible, à tenir le secret et à enregistrer.

## Qui parle à qui

~~~mermaid
flowchart LR
  GW[API Gateway] -->|sites et agents| AC[Agent Control]
  PX[Proxies SSH, RDP/VNC, bases, Kubernetes] -->|un tunnel pour une session| AC
  PV[Password Vault] -->|un tunnel pour une rotation ou un compte de base| AC
  AC --> AZ[Authorization]
  AC --> AU[Audit Service]
  AC --> DB[(Sites, agents, présence)]
  subgraph site[Site isolé]
    AG[openbastion-agent] --> T[Cible]
  end
  AG ==>|TLS 1.3, l'agent appelle| AC
~~~

| Composant | Rôle | Ne fait pas |
|---|---|---|
| **Agent Control** (`services/proxy/agent-control`) | Tient le registre des sites et des agents, reçoit leurs liaisons, en fait des tunnels à la demande d'un proxy | Aucun accès au Vault ; ne voit que du trafic chiffré |
| **`openbastion-agent`** (`agent/openbastion-agent`) | Garde des liaisons en attente ; joint la cible demandée si sa liste locale le permet | N'écoute sur aucun port, n'exécute rien |
| **`pkg/agentlink`** | Les messages, les deux identités, le relais, et le client qu'emploient les proxies et le Vault | |

Agent Control a deux ports qui ne partagent rien : l'un public, pour les agents ; l'autre interne, sous mTLS, pour la Gateway, les proxies et le Password Vault.

## Une session vers un site

~~~mermaid
sequenceDiagram
  participant B as Session Broker
  participant V as Password Vault
  participant P as Proxy du protocole
  participant C as Agent Control
  participant A as Agent
  participant T as Cible
  A->>C: 4 liaisons TLS, en attente
  B->>V: scope pour ce compte et ce site
  B->>P: session, avec le site
  P-->>B: confirme le site
  P->>C: tunnel vers site + adresse
  C->>C: agent encore permis ? puis audit
  C->>A: ouvrir adresse:port, sur une liaison en attente
  A->>A: liste locale, puis résolution et garde d'adresse
  A->>T: connexion
  A-->>C: ouvert
  C-->>P: la connexion devient le tunnel
  P->>T: protocole de bout en bout : clé d'hôte ou certificat vérifié, puis secret
~~~

- **Une connexion par tunnel.** La liaison qui attendait devient le tunnel ; l'agent en ouvre une autre. Rien n'est multiplexé : une session lente n'en bloque pas une autre.
- **Le site suit le compte.** Le Vault refuse un scope dont le site n'est pas celui du compte, le Broker refuse un proxy qui ne confirme pas, et le proxy refuse un secret d'un autre site. Un composant plus ancien fait donc échouer la connexion, jamais partir le secret ailleurs.
- **Pas de repli.** Sans agent, la session échoue au bout de 10 secondes (`site_unreachable`).

Deux connexions n'appartiennent à aucune session : une rotation, et la création ou le retrait d'un compte de base. Le Vault les demande lui-même, en disant laquelle ; l'audit l'écrit sous le compte. Un proxy ne peut pas le faire.

## Arrêter une instance d'Agent Control

Elle ne prend plus rien, ferme les liaisons qui attendent et quitte la liste des instances : les agents vont sur les autres. Elle laisse finir les tunnels ouverts pendant `PROXY_DRAIN_SECONDS`, puis coupe. Elle relit le registre pendant ce temps : une révocation coupe toujours en 5 secondes.

## L'agent sur chaque système

| | Linux | Windows | macOS |
|---|---|---|---|
| Lancé par | systemd | le gestionnaire de services | launchd |
| Compte | `openbastion-agent`, sans capacité | `NT SERVICE\openbastion-agent`, sans privilège ni mot de passe | `_openbastion-agent` |
| Sa clé | `0600`, refusée si d'autres la lisent | propriétaire : les administrateurs ; refusée si un autre compte que le système, les administrateurs et le service peut l'ouvrir | `0600`, refusée si d'autres la lisent |
| Sa mémoire | pas de copie mémoire ni de débogueur | hors des rapports d'erreur de Windows | pas de copie mémoire ni de débogueur |

Un administrateur de l'hôte lit toujours la clé, sur les trois.

## Identités

| Sens | Preuve |
|---|---|
| L'agent reconnaît Agent Control | Certificat de l'autorité de l'installation, identité `agent-control`, TLS 1.3. Un autre service de la même installation est refusé. |
| Agent Control reconnaît l'agent | L'empreinte SHA-256 de sa clé publique, enregistrée à l'enrôlement. Contrôlée à chaque liaison, sans reprise de session TLS, puis encore à chaque tunnel. |
| L'enrôlement | Un jeton de 256 bits, à usage unique, valable 10 minutes, dont seule l'empreinte est gardée |

## Bornes et délais

| | Valeur |
|---|---|
| Liaisons en attente, par agent et par instance | 4 |
| Tunnels par agent | 256 |
| Agents par site | 8 |
| Message de contrôle | 4 Kio |
| Signe de vie | toutes les 20 s au plus, réponse en 10 s |
| Ouverture d'un tunnel | 10 s |
| Registre relu | toutes les 5 s |
| Registre illisible | aucun nouveau tunnel ; les ouverts sont coupés après 60 s |
| Connexions pas encore reconnues sur le port public | 256, dont 64 par adresse, 10 s chacune par étape |

## Plusieurs instances d'Agent Control

Elles partagent une base. Chaque agent garde des liaisons sur **chacune** : Agent Control lui dit combien d'instances tournent, et il se reconnecte jusqu'à les avoir toutes. Un proxy s'adresse donc à n'importe laquelle. Une instance perdue coupe les sessions qu'elle portait, et elles seules.

Cela suppose un répartiteur qui distribue les connexions. S'il envoie toujours le même agent à la même instance, les autres ne verront jamais le site.

## Mesuré

Le 31 décembre 2026, sur une machine de 4 cœurs, 14 processus réels sous mTLS et PostgreSQL 16, sans délai réseau :

- 200 tunnels demandés d'un coup : la moitié ouverts en 396 ms, tous en 610 ms ;
- une session coupée 5 ms après la demande de révocation.

Un lien lointain avec pertes, des coupures et un répartiteur de charge sont mesurés dans l'ADR, chaque panne sur Kubernetes dans [le guide](../deployment/kubernetes.md#11-sites-isolés). **Non mesuré** : un vrai lien entre deux lieux, un site de centaines de sessions ouvertes.

## Ce qui n'existe pas

- Une mise à jour automatique de l'agent, et la signature de ses programmes pour Windows et macOS.
- Le **Security Agent** (collecte sur les hôtes, ADR-0106, ADR-0107, ADR-0110) n'est pas décrit ici : c'est un autre programme, avec un autre service, [plus bas](#le-security-agent-et-host-telemetry-adr-0251).

## Le Security Agent et Host Telemetry (ADR-0251)

**Livré** : les incréments (a) à (e), sous Linux, Windows et macOS. **Mode d'emploi** : [`../administration/host-monitoring.md`](../administration/host-monitoring.md) · **Menaces** : [`../security/threat-model-security-agent.md`](../security/threat-model-security-agent.md)

```mermaid
flowchart LR
  J[Linux : journald] -->|journalctl| SA[openbastion-security-agent]
  W[Windows : Security, OpenSSH] -->|ses interfaces| SA
  M[macOS : journal unifié] -->|assistant sous root| SA
  F[comptes, groupes, sshd_config, sudoers] -->|toutes les 10 s| SA
  K[assistant des clés, éteint par défaut] -->|empreintes, chaque minute| SA
  SA -->|lots HTTPS, TLS 1.3| HT[Host Telemetry]
  GW[API Gateway] -->|hôtes et événements| HT
  HT --> DB[(sa base)]
  HT -->|droits| AZ[Authorization]
  HT -->|host.* seulement| AU[Audit Service]
  HT -->|cette connexion est-elle une session ?| SB[Session Broker]
```

Rien n'est partagé avec l'autre agent, sauf des bibliothèques. Aucun service du chemin d'une session n'appelle Host Telemetry : arrêté, les sessions continuent.

| Question | Réponse |
|---|---|
| Qui croit-on ? | Une ligne vaut ce que journald dit de son émetteur, pas ce qu'elle raconte. `sshd` : sous le compte 0. `sudo` : par son programme, et le nom qu'il écrit doit être celui du compte qui l'a lancé |
| Et sous Windows ? | Le journal de sécurité n'est écrit que par Windows. Celui d'OpenSSH l'est par qui veut : une entrée n'y vaut que si le système l'a écrite |
| Et sous macOS ? | Le journal dit le compte et le programme de l'émetteur. macOS ne le montre qu'à un administrateur : un assistant sous root lance donc le programme d'Apple qui le lit, et en passe la sortie, sans la lire, à un programme du compte de l'agent |
| Et si `sudo` est déjà parti ? | Il se termine aussitôt qu'il a refusé : journald n'a plus son chemin, mais encore son nom et ses capacités, qui suffisent. Sur un hôte très chargé, même cela peut manquer : la ligne est comptée, pas crue |
| Est-ce passé par OpenBastion ? | Le numéro qu'écrit `sshd` est celui du certificat éphémère : le Session Broker confirme l'hôte, le compte et l'heure. Sans numéro, seule l'adresse parle. Le reste est hors du bastion, et alerte |
| Où est la file d'attente ? | C'est le journal du système (sous macOS, 64 Mio de ce que l'assistant y a lu). L'agent ne garde que sa place, avancée après l'accusé. Arrêté n'importe où, il ne perd ni ne répète rien |
| Et si le journal a effacé la suite ? | La première entrée relue n'est pas celle attendue : `collection.lost` |
| Comment un changement de compte ou de fichier est-il dit une fois ? | L'agent garde ce qu'il a vu, et ce que ce sera après le lot qu'il envoie. Au redémarrage, le numéro que tient le centre dit lequel des deux est vrai |
| Comment le centre voit-il un clone ? | Les événements sont numérotés, et le dernier lot est connu par son empreinte |
| Combien de temps ? | Une partition par jour de réception, retirée entière à son terme |
