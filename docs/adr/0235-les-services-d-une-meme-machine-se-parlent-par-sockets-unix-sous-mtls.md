# ADR-0235 — Sur une même machine, les services se parlent par sockets Unix sous mTLS ; le port TCP se demande par son nom

**Statut** `Accepté` · 26 décembre 2026 · complète ADR-0010, ADR-0033, ADR-0050 et ADR-0190 sans les remplacer. Demandé par Bony Kiss le 26 décembre 2026 : « Mon but principal est de fermé les ports (limités au maximum) sur une même machine au profit des sockets sous mTLS obligatoirement, comme pour DOCKER_HOST multi-protocol ». Accepté par Bony Kiss le 26 décembre 2026 (choix « Accepter, socket par défaut »). Mis en œuvre en trois PR, toutes livrées : la socket est le défaut, Docker Compose compris.

**Contexte** — Chaque service interne écoute en TCP sur toutes les interfaces de son conteneur (`:PORT`). Dans `deploy/docker-compose/`, tout tourne sur un seul hôte, et le réseau `internal` porte :

| Écouteur | Port | Publié sur l'hôte | Après cet ADR |
|---|---|---|---|
| Password Vault | 8081 | non | socket |
| Audit Service | 8082 | non | socket |
| Authorization | 8083 | non | socket |
| Session Broker | 8084 | non | socket |
| SSH Proxy, API interne | 8085 | non | socket |
| Authentication | 8086 | non | socket |
| Command Recorder | 8087 | non | socket |
| Video Recorder, HTTP et gRPC | 8088, 8089 | non | deux sockets |
| RDP/VNC Proxy | 8090 | non | socket |
| Workflow Service | 8091 | non | socket |
| API Gateway, API publique | 8080 | oui, `127.0.0.1` | **reste** : les navigateurs et l'arête TLS s'y connectent |
| SSH Proxy, protocole SSH | 2222 | oui, `127.0.0.1` | **reste** : les clients SSH s'y connectent |
| PostgreSQL | 5432 | non | **reste** : pas de TLS sur sa socket |
| Redis | 6379 | non | **reste** : pas de TLS sur sa socket |
| SeaweedFS S3 (profil `recording`) | 8333 | non | **reste** : hors du code d'OpenBastion |

Onze ports internes peuvent donc se fermer. Ils exigent déjà le mTLS et une liste d'appelants par route (ADR-0010). Mais tout conteneur du réseau, et l'hôte lui-même, peut ouvrir une connexion vers chacun et atteindre sa pile TLS.

PostgreSQL et Redis ont été mesurés le 26 décembre 2026, TLS activé. PostgreSQL 16.16 répond `S` (TLS accepté) à une demande de TLS en TCP, et `N` (refusé) sur sa socket ; `libpq` y ignore `sslmode` ([documentation](https://www.postgresql.org/docs/16/libpq-connect.html)). Redis 7.0.15 répond en clair sur sa socket, et une poignée de main TLS n'y aboutit pas. Même résultat sur l'image de Compose, Redis 8.12.2 : `PONG` en clair, sans certificat, sur la socket ; la poignée de main TLS y reste sans réponse alors qu'elle aboutit sur le port. Les passer en socket retirerait le chiffrement et l'authentification exigés par ADR-0189 et ADR-0215.

**Décision**

1. **L'adresse choisit le transport par son schéma**, comme `DOCKER_HOST`. Les variables existantes (`VAULT_URL`, `AUDIT_URL`, `SSH_PROXY_URLS`, `VIDEO_RECORDER_GRPC_URL`…) acceptent :

   | Adresse | Sens |
   |---|---|
   | `unix:///run/openbastion/password-vault/internal.sock` | socket Unix, mTLS |
   | `tcp://password-vault:8081` | port TCP, mTLS |
   | `https://password-vault:8081` | synonyme de `tcp://`, gardé pour les installations existantes |

   Tout autre schéma arrête le service au démarrage : `ssh://`, `npipe://` et `fd://` de Docker ne sont pas repris. Un chemin relatif, non canonique ou de plus de 107 octets (limite de Linux) aussi.

2. **`INTERNAL_LISTEN` dit où un service écoute** : une ou plusieurs adresses séparées par des virgules, comme `dockerd` avec plusieurs `-H`. `unix://…,tcp://:8081` ouvre les deux, pour une bascule progressive. Le Video Recorder a en plus `GRPC_LISTEN`.

3. **La socket est le défaut, le port la seconde option.** Sous `INTERNAL_TLS=required` :
   - sans `INTERNAL_LISTEN` ni `PORT`, un service écoute sur `unix:///run/openbastion/<service>/internal.sock`, et les adresses par défaut de ses pairs suivent la même règle ;
   - `PORT` (et `GRPC_PORT`) sans `INTERNAL_LISTEN` garde le comportement actuel, un port TCP ;
   - les deux à la fois arrêtent le service ;
   - **aucun repli** : une socket inutilisable est une erreur, jamais un port ouvert à la place.

4. **mTLS obligatoire sur la socket.** Même TLS 1.3 mutuel, même identité SPIFFE épinglée, mêmes règles d'appelants. `unix://` avec `INTERNAL_TLS=disabled` arrête le service ; ce mode de développement garde ses ports actuels. L'identité ne vient jamais de l'utilisateur Unix de l'appelant (`SO_PEERCRED`) : dans l'image, tous les services Go ont le même, 65532.

5. **`pkg/mtls` porte tout.** Un pair en `unix://` reçoit l'origine interne `https://<service>`, reliée à son chemin de socket. Le certificat est vérifié pour ce nom, qu'il porte déjà, et pour l'identité SPIFFE. Aucune résolution DNS n'a lieu. Les clients HTTP, les WebSockets et leurs chemins de route ne changent pas ; le client gRPC reçoit la même connexion. HTTP/JSON reste le transport (ADR-0050).

6. **Le fichier de la socket.**
   - Un répertoire par service, `/run/openbastion/<service>/`, créé par le déploiement. Le service refuse de démarrer si d'autres que son propriétaire et son groupe peuvent y écrire.
   - Socket en mode `0660`.
   - Un verrou (`flock`) sur un fichier voisin est pris avant tout. Le service ne supprime une socket laissée par un arrêt brutal qu'en tenant ce verrou, et seulement si c'est bien une socket. Un second exemplaire ne peut donc pas voler l'adresse du premier.

7. **Compose passe aux sockets.**
   - Un volume `sockets`, avec un sous-répertoire par service, préparé par le job `pki`. Le service monte le sien en écriture.
   - Un appelant monte, **en lecture seule**, les seuls répertoires des services que `callers.go` l'autorise à appeler. C'est le répertoire qui est monté, pas la socket : elle est recréée à chaque démarrage.
   - Un test compare les montages de Compose aux `callers.go`, dans les deux sens, et refuse un `PORT` ou un `tcp://` interne.
   - Les ports 8080 et 2222 restent publiés comme aujourd'hui.

8. **Le Broker transmet l'adresse du proxy à la Gateway** (terminal, SFTP, écran, observation, prise de contrôle). Ce champ, `hôte:port` aujourd'hui, accepte aussi `unix://`. La Gateway n'accepte qu'un chemin canonique sous `/run/openbastion/` (ou sous `INTERNAL_SOCKET_DIR`, pour une installation qui place ses sockets ailleurs), et épingle toujours l'identité du proxy attendu.

9. **La sonde suit l'adresse d'écoute** : `<service> probe --path /healthz` lit `INTERNAL_LISTEN`. `--port` reste accepté (ADR-0190).

10. **Le port reste nécessaire, et se demande**, dans trois cas : services sur plusieurs machines ; Kubernetes, où chaque pod a son système de fichiers ; outil qui ne sait lire `/metrics` que par TCP. Prometheus sait lire une socket depuis la [3.15.0](https://github.com/prometheus/prometheus/releases/tag/v3.15.0) ; cela n'a pas été essayé ici.

**Mise en œuvre prévue, en trois PR**

| PR | Contenu | Effet sur une installation existante |
|---|---|---|
| 1 | `pkg/mtls` (adresses, écoute, clients, sonde) et les `main` des services | aucun : la socket n'est utilisée que si on la demande |
| 2 | adresse du proxy du Broker à la Gateway, gRPC du Video Recorder, parcours complet sur processus réels sans port interne | aucun |
| 3 | socket par défaut, Compose, test des montages, guides de configuration et de mise à jour | Compose passe aux sockets au prochain `up` |

**Conséquences**

- (+) Onze ports internes de moins sur une installation à un seul hôte. Un conteneur n'atteint plus que les services qu'il a le droit d'appeler : le noyau refuse les autres avant même TLS, qui reste la seconde barrière.
- (+) **Éprouvé hors du dépôt** le 26 décembre 2026, avec le vrai `pkg/mtls`, sur Linux :
  - une requête vers `https://password-vault/x` et une WebSocket passent par la socket, sans changer l'URL du client ;
  - le même serveur répond en même temps sur la socket et sur un port ;
  - sont refusés : un appelant hors liste (`403`), un appelant sans certificat, du HTTP en clair, et un autre service qui a pris la place de la socket (certificat valide pour `ssh-proxy`, pas `password-vault`) ;
  - répertoire monté en lecture seule, appelant et propriétaire de la socket sous le même utilisateur 65532 : la connexion passe ; supprimer, renommer ou créer une socket est refusé ;
  - après un arrêt brutal, le fichier reste et bloque le redémarrage (« address already in use ») : d'où le point 6.
- (+) Petit appel HTTP sous mTLS : 0,084 ms par socket, 0,089 ms par TCP. Ce n'est pas un gain à vendre ; ce n'est pas un coût non plus.
- (−) **PostgreSQL, Redis et SeaweedFS gardent leur port** sur le réseau interne, sous TLS et non publié. Ce réseau ne disparaît donc pas.
- (−) **Les ports 8080 et 2222 restent.** La Gateway derrière un proxy inverse local pourrait écouter sur une socket, mais son écouteur public est en HTTP sans mTLS, et ses limites par adresse lisent l'adresse IP du pair (ADR-0015). Ce serait une autre décision.
- (−) Rien ne change pour Kubernetes ni pour plusieurs machines.
- (−) Le fichier Compose grossit : une ligne de montage par liaison. Un montage oublié rend un service injoignable, d'où le test du point 7.
- (−) Une installation hors Compose qui comptait sur les ports par défaut, sans `PORT`, passe aux sockets. Elle doit créer `/run/openbastion/<service>` ou fixer `PORT` ([mise à jour](../deployment/upgrades.md)).
- (−) Avec plusieurs proxys (`SSH_PROXY_URLS`), l'adresse choisit le proxy de chaque session (ADR-0046) : changer d'adresse pendant une session ouverte peut l'attribuer à un autre. Terminer les sessions avant la bascule.
- (−) Une Gateway ancienne refuse une adresse `unix://` donnée par un Broker nouveau. Les deux se mettent à jour ensemble, ce que fait Compose.
- (−) Diagnostic : `curl` demande `--unix-socket`, et une capture réseau ne voit plus ces échanges.
- (−) Base44 garde ses ports : c'est un bac à sable, dont les sondes passent par `/dev/tcp`.
- (+) **Éprouvé sur de vrais conteneurs** (Docker 29.10) : la pile Compose démarre, le parcours complet passe, et depuis un conteneur du même réseau seuls 8080 et 2222 répondent (`TestCompose_TheMVPJourneyOnARealDockerComposeStack`).
- (−) **Non éprouvé** : SELinux et AppArmor ; un hôte autre que Linux ; Prometheus sur une socket.

**Alternatives envisagées**

- **La socket comme simple option, le port restant le défaut** : moins de changement, mais les ports restent ouverts chez qui ne lit pas la documentation. Les défauts du projet sont les plus stricts. Écarté.
- **Passer à gRPC pour obtenir la socket** : les deux sujets sont indépendants. gRPC demanderait de réécrire 123 règles de routes sans fermer un port de plus. Écarté ; ADR-0050 reste valable.
- **Socket sans TLS, avec l'utilisateur Unix comme identité** : tous les services Go ont le même utilisateur, et la demande exclut une socket sans mTLS. Écarté.
- **Sockets abstraites de Linux (`@nom`)** : pas de droits de fichier, et liées à l'espace réseau, que les conteneurs ne partagent pas. Écarté.
- **Un seul répertoire partagé par tous** : plus simple, mais tout service pourrait joindre tous les autres et supprimer leurs sockets. Écarté.
- **Écouter sur `127.0.0.1`** : chaque conteneur a sa propre boucle locale ; les services ne se joindraient plus. Écarté.
- **PostgreSQL et Redis par socket** : perte du TLS, mesurée plus haut. Un relais TLS devant chacun ajouterait un composant par base pour un port déjà non publié. Écarté.
- **Un réseau par dépendance** (base, Redis, S3) : réduirait encore qui atteint les trois ports restants. Compatible avec cet ADR, à décider à part.
